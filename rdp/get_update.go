package rdp

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"time"

	"github.com/orkuhh/gordp/protocol/audio"
	"github.com/orkuhh/gordp/protocol/mcs"
	"github.com/orkuhh/gordp/protocol/pdu"
)

// updateCounter tracks total updates processed (for debugging/metrics)
var updateCounter atomic.Int64

// readCtxWatcher state machine.
//
// The hot path is:
//
//	idle --(ReadUpdate arms)--> reading --(ReadUpdate finishes)--> idle
//	                                |
//	                    (AfterFunc callback)
//	                                v
//	                           cancelling --(past deadline set)--> cancelled
//	                                ^
//	 (idle --(AfterFunc callback)--> firedIdle (no deadline touched))
//
// A cancellation callback racing a read either wins the reading->cancelling
// CAS (and ReadUpdate waits for done before clearing the past deadline) or
// ReadUpdate wins reading->idle (and the callback skips touching the deadline).
// A callback that fires while no read is active moves idle->firedIdle without
// touching the connection, so it cannot poison a later read with a stale past
// deadline. Detaching a watcher from c.readWatch moves idle->stopped BEFORE
// calling stop(), so a racing ReadUpdate that loaded the old watcher can never
// arm a dead AfterFunc registration.
const (
	readWatchIdle int32 = iota
	readWatchReading
	readWatchCancelling
	readWatchCancelled
	readWatchFiredIdle
	readWatchStopped
)

// readCtxWatcher is an immutable per-context registration for ReadUpdate
// cancellation. It is created once per distinct ctx.Done() channel and reused
// by every ReadUpdate call using that cancellation signal.
type readCtxWatcher struct {
	c           *Client
	doneCh      <-chan struct{}
	stop        func() bool
	done        chan struct{} // closed once the AfterFunc callback has returned
	state       atomic.Int32
	deadlineGen atomic.Uint64 // generation installed by this watcher's callback
	pooled      bool          // true when this is the reusable one-shot scratch watcher
}

// cancel runs on the context.AfterFunc callback goroutine.
func (w *readCtxWatcher) cancel() {
	defer close(w.done)
	for {
		switch w.state.Load() {
		case readWatchReading:
			if w.state.CompareAndSwap(readWatchReading, readWatchCancelling) {
				gen := w.c.setReadDeadlinePast()
				w.deadlineGen.Store(gen)
				w.state.Store(readWatchCancelled)
				return
			}
		case readWatchIdle:
			if w.state.CompareAndSwap(readWatchIdle, readWatchFiredIdle) {
				return
			}
		default:
			// Already cancelling/cancelled/firedIdle: nothing to do.
			return
		}
	}
}

func newReadCtxWatcher(c *Client, ctx context.Context, doneCh <-chan struct{}) *readCtxWatcher {
	w := &readCtxWatcher{
		c:      c,
		doneCh: doneCh,
		done:   make(chan struct{}),
	}
	w.stop = context.AfterFunc(ctx, w.cancel)
	return w
}

// acquireReadWatch handles a cache miss for doneCh. The first consecutive call
// with a cancellation channel runs with a one-shot watcher that is stopped
// before ReadUpdate returns; the second consecutive call promotes that channel
// to the cached lock-free fast path used by session loops.
func (c *Client) acquireReadWatch(ctx context.Context, doneCh <-chan struct{}) (*readCtxWatcher, bool, error) {
	c.readWatchMu.Lock()
	defer c.readWatchMu.Unlock()

	if w := c.readWatch.Load(); w != nil && w.doneCh == doneCh {
		return w, true, nil
	}
	c.clearReadWatchLocked()

	c.connMu.RLock()
	closed := c.closed
	c.connMu.RUnlock()
	if closed {
		return nil, false, net.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}

	promote := c.lastReadDoneCh == doneCh
	c.lastReadDoneCh = doneCh
	if promote {
		w := newReadCtxWatcher(c, ctx, doneCh)
		c.readWatch.Store(w)
		return w, true, nil
	}
	if c.uncachedBusy.CompareAndSwap(false, true) {
		w := &c.uncachedWatch
		w.c = c
		w.doneCh = doneCh
		w.done = make(chan struct{})
		w.state.Store(readWatchIdle)
		w.deadlineGen.Store(0)
		w.pooled = true
		w.stop = nil
		w.stop = context.AfterFunc(ctx, w.cancel)
		return w, false, nil
	}
	return newReadCtxWatcher(c, ctx, doneCh), false, nil
}

// retireDetachedReadWatch disarms a watcher that has already been removed from
// c.readWatch. An idle watcher is marked stopped BEFORE stop() so a racing
// ReadUpdate that loaded it fails CAS(idle, reading) and never arms a dead
// AfterFunc registration. A live reading watcher is left alone; its reader's
// finish path notices it is detached and stops it.
func (c *Client) retireDetachedReadWatch(w *readCtxWatcher) {
	for {
		switch w.state.Load() {
		case readWatchIdle:
			if w.state.CompareAndSwap(readWatchIdle, readWatchStopped) {
				if !w.stop() {
					<-w.done
				}
				return
			}
		case readWatchFiredIdle:
			<-w.done
			w.state.CompareAndSwap(readWatchFiredIdle, readWatchStopped)
			return
		case readWatchStopped:
			return
		case readWatchReading:
			// A racing ReadUpdate armed this watcher before it was detached.
			// Do not prevent its cancellation callback from firing; the read's
			// finish path will stop it once it completes.
			return
		case readWatchCancelling:
			<-w.done
		case readWatchCancelled:
			// A callback that fired while a read was active may have installed
			// a past read deadline; clear only our generation. A callback that
			// fired while idle touched nothing.
			c.clearReadDeadlineGen(w.deadlineGen.Load())
			if w.state.CompareAndSwap(readWatchCancelled, readWatchStopped) {
				return
			}
		}
	}
}

// stopFinishedReadWatch stops a one-shot or detached watcher after a normal
// reading->idle transition. State is already idle, so a racing callback can
// only observe idle/stopped and never touches the connection.
func (c *Client) stopFinishedReadWatch(w *readCtxWatcher) {
	for {
		switch w.state.Load() {
		case readWatchIdle:
			if w.state.CompareAndSwap(readWatchIdle, readWatchStopped) {
				if !w.stop() {
					<-w.done
				}
				return
			}
		case readWatchFiredIdle:
			<-w.done
			w.state.CompareAndSwap(readWatchFiredIdle, readWatchStopped)
			return
		case readWatchStopped:
			return
		default:
			return
		}
	}
}

// clearReadWatchLocked detaches and disarms the cached registration. Caller
// must hold readWatchMu.
func (c *Client) clearReadWatchLocked() {
	w := c.readWatch.Swap(nil)
	if w == nil {
		return
	}
	c.retireDetachedReadWatch(w)
}

// dropReadWatch unregisters w if it is still the cached watcher and no read is
// active on it.
func (c *Client) dropReadWatch(w *readCtxWatcher) {
	c.readWatchMu.Lock()
	defer c.readWatchMu.Unlock()
	if c.readWatch.Load() != w {
		return
	}
	if st := w.state.Load(); st == readWatchReading || st == readWatchCancelling {
		return
	}
	c.readWatch.Store(nil)
	c.retireDetachedReadWatch(w)
}

// dropCancelledReadWatch releases a cached registration whose context is
// already done, avoiding retaining a long-lived context (and its callback).
func (c *Client) dropCancelledReadWatch(ctx context.Context) {
	doneCh := ctx.Done()
	if doneCh == nil {
		return
	}
	w := c.readWatch.Load()
	if w == nil || w.doneCh != doneCh {
		return
	}
	c.dropReadWatch(w)
}

// settleCancelledReadWatch waits out an in-flight cancellation callback and
// clears any past read deadline it installed. A cancelled watcher is terminal:
// it transitions cancelled->stopped and is never made armable again.
func (c *Client) settleCancelledReadWatch(w *readCtxWatcher) {
	st := w.state.Load()
	if st == readWatchCancelling {
		<-w.done
		st = w.state.Load()
	}
	if st == readWatchCancelled {
		c.clearReadDeadlineGen(w.deadlineGen.Load())
		w.state.CompareAndSwap(readWatchCancelled, readWatchStopped)
	}
}

// setReadDeadlinePast causes blocked reads on the current connection to fail
// immediately and returns the monotonic generation of the installed deadline
// (0 if the client is closed or has no connection). Callers rely solely on
// context.AfterFunc (never conn.SetReadDeadline(ctxDeadline)) so ctx.Err() is
// guaranteed non-nil before blocked reads unblock.
func (c *Client) setReadDeadlinePast() uint64 {
	c.connMu.Lock()
	conn := c.conn
	closed := c.closed
	if closed || conn == nil {
		c.connMu.Unlock()
		return 0
	}
	c.readDeadlineGen++
	gen := c.readDeadlineGen
	_ = conn.SetReadDeadline(time.Unix(1, 0))
	c.connMu.Unlock()
	return gen
}

// clearReadDeadlineGen clears the read deadline only if gen is still the
// newest installed generation, so a delayed clear from an older cancelled
// watcher cannot wipe a past deadline installed by a newer watcher.
func (c *Client) clearReadDeadlineGen(gen uint64) {
	if gen == 0 {
		return
	}
	c.connMu.Lock()
	conn := c.conn
	if !c.closed && conn != nil && c.readDeadlineGen == gen {
		_ = conn.SetReadDeadline(time.Time{})
		c.readDeadlineGen++
	}
	c.connMu.Unlock()
}

// ReadUpdate reads the next screen update from the RDP server, honoring ctx
// cancellation and deadline via SetReadDeadline without affecting concurrent
// writers. If ctx is canceled or expires after partial bytes of a PDU have been
// read, the stream framing is desynchronized and the caller should close the
// client. The returned *Update (and, for fast-path updates, its Data slice)
// may be reused by the next call; callers retaining it must copy it.
func (c *Client) ReadUpdate(ctx context.Context) (*Update, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		c.dropCancelledReadWatch(ctx)
		return nil, err
	}
	doneCh := ctx.Done()
	if doneCh == nil {
		return c.GetUpdate()
	}

	w := c.readWatch.Load()
	cached := w != nil && w.doneCh == doneCh
	if !cached {
		var err error
		w, cached, err = c.acquireReadWatch(ctx, doneCh)
		if err != nil {
			return nil, err
		}
	}
	if !w.state.CompareAndSwap(readWatchIdle, readWatchReading) {
		if err := ctx.Err(); err != nil {
			if cached {
				c.settleCancelledReadWatch(w)
				c.dropReadWatch(w)
			} else {
				// A one-shot watcher whose callback fired while idle; wait for
				// it to finish before the reusable scratch watcher is recycled.
				<-w.done
				w.state.CompareAndSwap(readWatchFiredIdle, readWatchStopped)
				if w.pooled {
					c.uncachedBusy.Store(false)
				}
			}
			return nil, err
		}
		// The cached watcher is busy (concurrent ReadUpdate) or stopped. Use a
		// private watcher for this call rather than contending.
		w = newReadCtxWatcher(c, ctx, doneCh)
		cached = false
		for !w.state.CompareAndSwap(readWatchIdle, readWatchReading) {
			if err := ctx.Err(); err != nil {
				<-w.done
				return nil, err
			}
		}
	}

	c.readCtxDepth.Add(1)
	u, err := c.GetUpdate()
	c.readCtxDepth.Add(-1)

	if w.state.CompareAndSwap(readWatchReading, readWatchIdle) {
		if !cached || c.readWatch.Load() != w {
			// One-shot watcher, or cached watcher detached while this read was
			// active: stop its AfterFunc before returning. State is already
			// idle, so a racing callback never touches the connection.
			c.stopFinishedReadWatch(w)
			if w.pooled {
				c.uncachedBusy.Store(false)
			}
		}
		if err != nil && ctx.Err() != nil {
			c.dropReadWatch(w)
			return nil, ctx.Err()
		}
		return u, err
	}

	// The cancellation callback won the race with our arm/disarm CAS. Wait
	// for it to finish setting the past read deadline before clearing it, so
	// the callback's deadline cannot land after our clear and poison the next
	// read.
	<-w.done
	st := w.state.Load()
	if st == readWatchCancelled {
		c.clearReadDeadlineGen(w.deadlineGen.Load())
		// A cancelled watcher is terminal; never return it to idle. Racing
		// ReadUpdate callers will see stopped/detached and cannot arm it.
		w.state.CompareAndSwap(readWatchCancelled, readWatchStopped)
	}
	ctxErr := ctx.Err()
	if cached {
		if st == readWatchCancelled || ctxErr != nil {
			c.dropReadWatch(w)
		}
		if c.readWatch.Load() != w {
			w.state.CompareAndSwap(readWatchIdle, readWatchStopped)
		}
	} else {
		// Callback already ran (so stop is a no-op cleanup); mark stopped
		// before recycling a pooled one-shot watcher.
		w.stop()
		w.state.Store(readWatchStopped)
		if w.pooled {
			c.uncachedBusy.Store(false)
		}
	}
	if err != nil && ctxErr != nil {
		return nil, ctxErr
	}
	return u, err
}

// GetUpdate reads the next screen update from the RDP server.
// The returned *Update and its Data slice may be reused by the next call to
// GetUpdate; callers retaining either must copy them.
func (c *Client) GetUpdate() (*Update, error) {
	for {
		c.connMu.RLock()
		br := c.buffReader
		closed := c.closed
		c.connMu.RUnlock()
		if closed || br == nil {
			return nil, net.ErrClosed
		}

		protocol, err := receiveProtocol(br)
		if err != nil {
			return nil, err
		}

		updateCounter.Add(1)

		if protocol.IsX224() {
			update, err := c.getX224Update()
			switch {
			case err == nil:
				if update != nil {
					// Got a converted slow-path bitmap update
					return update, nil
				}
				// Non-bitmap X224 update, continue reading iteratively.
				continue
			case errors.Is(err, pdu.ErrDeactivateAll):
				// The server reactivates the session, as after a resize
				// (MS-RDPBCGR 1.3.1.3).
				if err := c.reactivate(); err != nil {
					return nil, fmt.Errorf("reactivation: %w", err)
				}
				return &Update{Reactivated: true}, nil

			default:
				return nil, fmt.Errorf("get X.224 update: %w", err)
			}
		}

		fpUpdate, err := c.fastPath.Receive()
		if err != nil {
			return nil, err
		}

		// FastPath bitmap updates already contain bitmapUpdateData with:
		// [updateType:2] [numberRectangles:2] [rectangles...]
		// The JS parser expects: [updateHeader:1] [size:2] [updateType:2] [numberRectangles:2] [...]
		// which is exactly what fpUpdate.Data contains, so no modification needed.

		data, err := c.decompressFastPath(fpUpdate.Data)
		if err != nil {
			return nil, err
		}
		c.rxUpdate = Update{Data: data}
		return &c.rxUpdate, nil
	}
}

// decompressFastPath returns the fast-path updates of a PDU
// (TS_FP_UPDATE), those compressed decompressed, in order: they share the
// history.
func (c *Client) decompressFastPath(data []byte) ([]byte, error) {
	var out []byte
	for rest := data; len(rest) > 0; {
		hdr := rest[0]
		if hdr>>6&0x2 == 0 { // FASTPATH_OUTPUT_COMPRESSION_USED
			if len(rest) < 3 {
				return nil, errors.New("short fast-path update")
			}
			n := 3 + int(binary.LittleEndian.Uint16(rest[1:]))
			if len(rest) < n {
				return nil, errors.New("short fast-path update")
			}
			if out != nil {
				out = append(out, rest[:n]...)
			}
			rest = rest[n:]
			continue
		}
		if len(rest) < 4 {
			return nil, errors.New("short fast-path update")
		}
		flags := rest[1]
		n := 4 + int(binary.LittleEndian.Uint16(rest[2:]))
		if len(rest) < n {
			return nil, errors.New("short fast-path update")
		}
		body, err := c.bulk.Decompress(rest[4:n], flags)
		if err != nil {
			return nil, fmt.Errorf("fast-path update (flags %#x, %d bytes): %w", flags, n-4, err)
		}
		if len(body) > 0xffff {
			return nil, errors.New("fast-path update too large")
		}
		if out == nil {
			need := len(data) * 2
			if cap(c.fpOutBuf) >= need {
				out = c.fpOutBuf[:0]
			} else {
				out = make([]byte, 0, need)
			}
			out = append(out, data[:len(data)-len(rest)]...)
		}
		out = append(out, hdr&^0xc0)
		out = binary.LittleEndian.AppendUint16(out, uint16(len(body))) // #nosec G115 -- checked
		out = append(out, body...)
		rest = rest[n:]
	}
	if out == nil {
		return data, nil
	}
	if cap(out) <= maxDecompressBufRetain {
		c.fpOutBuf = out
	} else {
		c.fpOutBuf = nil
	}
	return out, nil
}

// Slow-path update types
const (
	SlowPathUpdateTypeOrders      uint16 = 0x0000
	SlowPathUpdateTypeBitmap      uint16 = 0x0001
	SlowPathUpdateTypePalette     uint16 = 0x0002
	SlowPathUpdateTypeSynchronize uint16 = 0x0003
)

// Fastpath update codes (for conversion)
const (
	FastPathUpdateCodeBitmap      uint8 = 0x01
	FastPathUpdateCodePalette     uint8 = 0x02
	FastPathUpdateCodeSynchronize uint8 = 0x03
)

func (c *Client) getX224Update() (*Update, error) {
	var (
		channelID  uint16
		payload    []byte
		hasPayload bool
		wire       io.Reader
		err        error
	)
	if mp, ok := c.mcsLayer.(*mcs.Protocol); ok {
		channelID, payload, err = mp.ReceiveBytes()
		if err != nil {
			return nil, err
		}
		hasPayload = true
	} else {
		channelID, wire, err = c.mcsLayer.Receive()
		if err != nil {
			return nil, err
		}
	}
	if c.debugEnabled() {
		c.logDebug("x224 on channel %d", channelID)
	}

	audioHandler := c.AudioHandler()
	rdpsndCh := uint16(c.rdpsndCh.Load()) // #nosec G115 -- MCS channel IDs are uint16
	if rdpsndCh == 0 && audioHandler != nil {
		c.mu.RLock()
		rdpsndCh = c.channelIDMap[audio.ChannelRDPSND]
		c.mu.RUnlock()
		if rdpsndCh != 0 {
			c.rdpsndCh.Store(uint32(rdpsndCh))
		}
	}

	// Handle rdpsnd audio channel
	if rdpsndCh != 0 && channelID == rdpsndCh {
		if audioHandler != nil {
			data := payload
			if !hasPayload && wire != nil {
				if b, ok := wire.(*bytes.Buffer); ok {
					data = b.Bytes()
					b.Reset()
				} else {
					data, err = io.ReadAll(wire)
					if err != nil {
						c.logDebug("Audio: Error reading channel data: %v", err)
						return nil, nil
					}
				}
			}
			if err := audioHandler.HandleChannelData(data); err != nil {
				c.logDebug("Audio: Error handling channel data: %v", err)
			}
		}
		return nil, nil
	}

	// Static virtual channels: cliprdr, and drdynvc for display control / EGFX
	var handled bool
	if hasPayload {
		handled, err = c.channelDataBytes(channelID, payload)
	} else {
		handled, err = c.channelData(channelID, wire)
	}
	if handled {
		if err != nil {
			c.logDebug("Virtual channel %d: %v", channelID, err)
		}
		return nil, nil
	}

	// Continuous auto-detection: answered, not an update.
	if hasPayload {
		if isAutodetect(payload) {
			return nil, c.handleAutodetect(payload[4:])
		}
		data, err := c.decompressData(payload)
		if err != nil {
			return nil, err
		}
		return c.handleSlowPathDataBytes(channelID, data)
	}
	wire, handled, err = c.autodetectOr(wire)
	if err != nil {
		return nil, err
	}
	if handled {
		return nil, nil
	}

	// Read ShareControlHeader first to check PDU type
	var shareControlHeader pdu.ShareControlHeader
	if err = shareControlHeader.Deserialize(wire); err != nil {
		return nil, err
	}

	if c.debugEnabled() {
		c.logDebug("x224 channel=%d pduType=%v", channelID, shareControlHeader.PDUType)
	}
	if shareControlHeader.PDUType.IsDeactivateAll() {
		return nil, pdu.ErrDeactivateAll
	}

	// Read ShareDataHeader fields
	var hdr [12]byte
	if _, err := io.ReadFull(wire, hdr[:]); err != nil {
		return nil, fmt.Errorf("read share data header: %w", err)
	}
	uncompressedLength := binary.LittleEndian.Uint16(hdr[6:8])
	pduType2 := pdu.Type2(hdr[8])
	compressedType := hdr[9]

	if c.debugEnabled() {
		c.logDebug("x224 data pduType2=%d len=%d compressed=%#x", pduType2, uncompressedLength, compressedType)
	}
	// Handle bitmap updates (PDUTYPE2_UPDATE = 0x02)
	if pduType2.IsUpdate() {
		return c.handleSlowPathGraphicsUpdate(wire)
	}

	// Handle error info
	if pduType2.IsErrorInfo() {
		var errorInfo pdu.ErrorInfoPDUData
		if err := errorInfo.Deserialize(wire); err != nil {
			c.logWarn("Error deserializing error info PDU: %v", err)
		} else {
			c.logWarn("Received error info: %s", errorInfo.String())
			c.lastErrorInfo.Store(errorInfo.ErrorInfo)
		}
	}

	return nil, nil
}

func (c *Client) handleSlowPathDataBytes(channelID uint16, data []byte) (*Update, error) {
	if len(data) < 6 {
		return nil, io.ErrUnexpectedEOF
	}
	pduType := pdu.Type(binary.LittleEndian.Uint16(data[2:4]))
	if c.debugEnabled() {
		c.logDebug("x224 channel=%d pduType=%v", channelID, pduType)
	}
	if pduType.IsDeactivateAll() {
		return nil, pdu.ErrDeactivateAll
	}
	if len(data) < shareDataHeaderLen {
		return nil, fmt.Errorf("read share data header: %w", io.ErrUnexpectedEOF)
	}
	uncompressedLength := binary.LittleEndian.Uint16(data[12:14])
	pduType2 := pdu.Type2(data[14])
	compressedType := data[15]
	if c.debugEnabled() {
		c.logDebug("x224 data pduType2=%d len=%d compressed=%#x", pduType2, uncompressedLength, compressedType)
	}
	body := data[shareDataHeaderLen:]
	if pduType2.IsUpdate() {
		if len(body) < 2 {
			return nil, io.ErrUnexpectedEOF
		}
		updateType := binary.LittleEndian.Uint16(body[0:2])
		return c.buildSlowPathUpdate(updateType, body[2:])
	}
	if pduType2.IsErrorInfo() {
		var errorInfo pdu.ErrorInfoPDUData
		if err := errorInfo.Deserialize(bytes.NewReader(body)); err != nil {
			c.logWarn("Error deserializing error info PDU: %v", err)
		} else {
			c.logWarn("Received error info: %s", errorInfo.String())
			c.lastErrorInfo.Store(errorInfo.ErrorInfo)
		}
	}
	return nil, nil
}

func (c *Client) handleSlowPathGraphicsUpdate(wire io.Reader) (*Update, error) {
	// Read updateType (2 bytes) - [MS-RDPBCGR] 2.2.9.1.1.3 Slow-Path Graphics Update
	var typeBuf [2]byte
	if _, err := io.ReadFull(wire, typeBuf[:]); err != nil {
		return nil, err
	}
	updateType := binary.LittleEndian.Uint16(typeBuf[:])

	// Read the rest of the data (bitmap data including numberRectangles)
	var (
		updateData []byte
		err        error
	)
	if b, ok := wire.(*bytes.Buffer); ok {
		updateData = b.Bytes()
		b.Reset()
	} else {
		updateData, err = io.ReadAll(wire)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
	}
	return c.buildSlowPathUpdate(updateType, updateData)
}

func (c *Client) buildSlowPathUpdate(updateType uint16, updateData []byte) (*Update, error) {
	if c.debugEnabled() {
		c.logDebug("slow-path update type=%d len=%d", updateType, len(updateData))
	}

	var fastpathCode uint8
	switch updateType {
	case SlowPathUpdateTypeBitmap:
		fastpathCode = FastPathUpdateCodeBitmap
	case SlowPathUpdateTypePalette:
		fastpathCode = FastPathUpdateCodePalette
	case SlowPathUpdateTypeSynchronize:
		fastpathCode = FastPathUpdateCodeSynchronize
	default:
		// Unknown update type, skip
		return nil, nil
	}

	// Build fastpath-style data for the browser
	// Format: [updateHeader (1 byte)] [size (2 bytes LE)] [updateType (2 bytes LE)] [bitmap data...]
	if len(updateData) > 0xfffd {
		return nil, fmt.Errorf("slow-path graphics update too large: %d bytes", len(updateData))
	}
	totalDataSize := uint16(2 + len(updateData)) // #nosec G115 -- checked above
	need := 5 + len(updateData)

	var fpData []byte
	if cap(c.slowFPBuf) >= need {
		fpData = c.slowFPBuf[:need]
	} else {
		fpData = make([]byte, need)
		if need <= maxDecompressBufRetain {
			c.slowFPBuf = fpData
		}
	}
	fpData[0] = fastpathCode
	binary.LittleEndian.PutUint16(fpData[1:3], totalDataSize)
	binary.LittleEndian.PutUint16(fpData[3:5], updateType)
	copy(fpData[5:], updateData)

	c.rxUpdate = Update{Data: fpData}
	return &c.rxUpdate, nil
}

// PDUsRead is how many PDUs GetUpdate has read, fast-path and X.224, for
// debugging.
func PDUsRead() int64 { return updateCounter.Load() }
