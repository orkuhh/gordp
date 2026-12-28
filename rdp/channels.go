package rdp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/orkuhh/gordp/protocol/audio"
	"github.com/orkuhh/gordp/protocol/mcs"
	"github.com/orkuhh/gordp/protocol/pdu"
)

// The chunk size of static virtual channel data (MS-RDPBCGR 3.1.5.2.1),
// as the client's virtual channel capability set leaves it.
const channelChunkLength = 1600

const maxChannelBufRetain = 256 << 10

// vcChunkSize returns the negotiated client->server static virtual channel
// chunk length, falling back to the 1600-byte spec default before capabilities
// exchange or for servers that don't advertise a larger size.
func (c *Client) vcChunkSize() int {
	c.mu.RLock()
	n := c.serverVCChunkSize
	c.mu.RUnlock()
	if n < channelChunkLength {
		return channelChunkLength
	}
	if n > pdu.MaxVCChunkSize {
		return pdu.MaxVCChunkSize
	}
	return n
}

// staticChannel is a static virtual channel the client opened, and the
// chunks of the PDU it is reassembling.
type staticChannel struct {
	name   string
	handle func(data []byte)
	buf    []byte
	total  int
	active bool
}

// AddChannel opens a static virtual channel, as cliprdr, when the client
// connects; handle gets each whole PDU the server sends on it, on the
// goroutine reading updates. It must come before Connect.
func (c *Client) AddChannel(name string, handle func(data []byte)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.addChannelLocked(name, handle)
}

func (c *Client) addChannelLocked(name string, handle func(data []byte)) {
	if c.staticChannels == nil {
		c.staticChannels = map[string]*staticChannel{}
	}
	for _, ch := range c.channels {
		if ch == name {
			c.staticChannels[name] = &staticChannel{name: name, handle: handle}
			return
		}
	}
	c.channels = append(c.channels, name)
	c.staticChannels[name] = &staticChannel{name: name, handle: handle}
}

func (c *Client) rebuildStaticByID() {
	if c.staticByID == nil {
		c.staticByID = make(map[uint16]*staticChannel, len(c.staticChannels))
	} else {
		clear(c.staticByID)
	}
	c.rdpsndCh.Store(uint32(c.channelIDMap[audio.ChannelRDPSND]))
	for name, id := range c.channelIDMap {
		if name == "global" || name == "user" {
			continue
		}
		if ch := c.staticChannels[name]; ch != nil {
			if ch.name == "" {
				ch.name = name
			}
			c.staticByID[id] = ch
		}
	}
}

func (c *Client) lookupStaticChannel(channelID uint16) *staticChannel {
	c.mu.RLock()
	ch := c.staticByID[channelID]
	needRebuild := ch == nil && len(c.staticChannels) > 0 && len(c.staticByID) == 0
	c.mu.RUnlock()
	if needRebuild {
		c.mu.Lock()
		if len(c.staticChannels) > 0 && len(c.staticByID) == 0 {
			c.rebuildStaticByID()
		}
		ch = c.staticByID[channelID]
		c.mu.Unlock()
	}
	return ch
}

// SendChannel sends a PDU on a static virtual channel, in chunks.
func (c *Client) SendChannel(name string, data []byte) error {
	c.mu.RLock()
	id, ok := c.channelIDMap[name]
	userID := c.userID
	chunkLen := c.serverVCChunkSize
	c.mu.RUnlock()
	if !ok || id == 0 {
		return fmt.Errorf("channel %s is not open", name)
	}
	if chunkLen < channelChunkLength {
		chunkLen = channelChunkLength
	} else if chunkLen > pdu.MaxVCChunkSize {
		chunkLen = pdu.MaxVCChunkSize
	}
	// A channel opened to show its protocol, as cliprdr, wants the flag
	// on every PDU: Windows drops those without it.
	var show ChannelFlag
	if pdu.ShowsProtocol(pdu.ChannelOptions(name)) {
		show = ChannelFlagShowProtocol
	}

	c.chanWriteMu.Lock()
	defer c.chanWriteMu.Unlock()

	if mp, ok := c.mcsLayer.(*mcs.Protocol); ok {
		return mp.SendSVCChunks(c.tpktLayer, userID, id, uint32(show), chunkLen, data)
	}

	for off := 0; off == 0 || off < len(data); off += chunkLen {
		end := min(off+chunkLen, len(data))
		flags := show
		if off == 0 {
			flags |= ChannelFlagFirst
		}
		if end == len(data) {
			flags |= ChannelFlagLast
		}
		n := 8 + (end - off)
		buf := make([]byte, n)
		binary.LittleEndian.PutUint32(buf[0:], uint32(len(data))) // #nosec G115
		binary.LittleEndian.PutUint32(buf[4:], uint32(flags))
		copy(buf[8:], data[off:end])
		if err := c.mcsLayer.Send(userID, id, buf); err != nil {
			return err
		}
		if len(data) == 0 {
			break
		}
	}
	return nil
}

// channelData takes the data the server sent on a channel other than the
// I/O one, reporting whether the channel was a virtual channel the client
// handles.
func (c *Client) channelData(channelID uint16, wire io.Reader) (bool, error) {
	ch := c.lookupStaticChannel(channelID)
	if ch == nil {
		return false, nil
	}
	var (
		data []byte
		err  error
	)
	if b, ok := wire.(*bytes.Buffer); ok {
		data = b.Bytes()
		b.Reset()
	} else {
		data, err = io.ReadAll(wire)
		if err != nil {
			return true, err
		}
	}
	return c.channelDataFor(ch, data)
}

func (c *Client) channelDataBytes(channelID uint16, data []byte) (bool, error) {
	ch := c.lookupStaticChannel(channelID)
	if ch == nil {
		return false, nil
	}
	return c.channelDataFor(ch, data)
}

func (c *Client) channelDataFor(ch *staticChannel, data []byte) (bool, error) {
	if len(data) < 8 {
		return true, errors.New("short virtual channel PDU")
	}
	rawTotal := binary.LittleEndian.Uint32(data[0:])
	if rawTotal > maxDynamicMessage {
		ch.buf, ch.total, ch.active = nil, 0, false
		return true, fmt.Errorf("channel %s: PDU length %d exceeds limit", ch.name, rawTotal)
	}
	total := int(rawTotal)
	flags := ChannelFlag(binary.LittleEndian.Uint32(data[4:]))
	chunk := data[8:]
	var err error
	// The channels aren't opened for compression; should one be
	// compressed all the same, its history is the channels' own.
	if cf := byte(flags >> 16); cf != 0 {
		if chunk, err = c.channelBulk.Decompress(chunk, cf); err != nil {
			return true, fmt.Errorf("channel %s: %w", ch.name, err)
		}
	}
	if flags&ChannelFlagFirst != 0 && flags&ChannelFlagLast != 0 {
		ch.buf, ch.total, ch.active = ch.buf[:0], 0, false
		if len(chunk) < total {
			return true, fmt.Errorf("channel %s: truncated PDU (got %d, want %d)", ch.name, len(chunk), total)
		}
		pdu := chunk[:total]
		if c.debugEnabled() {
			c.logDebug("channel %s: % x", ch.name, pdu[:min(len(pdu), 48)])
		}
		if ch.handle != nil {
			ch.handle(pdu)
		}
		return true, nil
	}
	if flags&ChannelFlagFirst != 0 {
		ch.total = total
		ch.active = true
		initCap := min(total, maxChannelBufRetain)
		if cap(ch.buf) < initCap {
			ch.buf = make([]byte, 0, initCap)
		} else {
			ch.buf = ch.buf[:0]
		}
	} else if !ch.active {
		c.logDebug("Virtual channel %s: ignoring orphan chunk (flags=%#x)", ch.name, flags)
		return true, nil
	}
	const maxChannelChunkPadding = 4096
	bufLimit := maxDynamicMessage
	if ch.total > 0 {
		bufLimit = min(ch.total+maxChannelChunkPadding, maxDynamicMessage)
	}
	need64 := uint64(len(ch.buf)) + uint64(len(chunk))
	if need64 > uint64(bufLimit) {
		ch.buf, ch.total, ch.active = nil, 0, false
		return true, fmt.Errorf("channel %s: reassembled PDU exceeds limit %d bytes", ch.name, bufLimit)
	}
	need := int(need64) // bounded by bufLimit <= maxDynamicMessage
	// Once at least maxChannelBufRetain bytes have actually arrived on the
	// wire, jump straight to the declared total (bounded by 32x received
	// bytes, total, and maxDynamicMessage) instead of geometric append
	// growth. A tiny hostile first chunk claiming 64 MiB still only gets the
	// 256 KiB initial allocation above. If total is smaller than the bytes
	// actually sent (padding/malformed input), fall back to append so the
	// existing bufLimit checks and truncation semantics are preserved.
	if need > cap(ch.buf) && ch.total > cap(ch.buf) && need <= ch.total && need >= maxChannelBufRetain {
		target := int64(need) * 32
		if target > int64(ch.total) {
			target = int64(ch.total)
		}
		if target > int64(maxDynamicMessage) {
			target = int64(maxDynamicMessage)
		}
		if int(target) > cap(ch.buf) {
			grown := make([]byte, len(ch.buf), int(target))
			copy(grown, ch.buf)
			ch.buf = grown
		}
	}
	ch.buf = append(ch.buf, chunk...)
	if flags&ChannelFlagLast != 0 {
		if len(ch.buf) < ch.total {
			got, want := len(ch.buf), ch.total
			if cap(ch.buf) > maxChannelBufRetain {
				ch.buf = nil
			} else {
				ch.buf = ch.buf[:0]
			}
			ch.total = 0
			ch.active = false
			return true, fmt.Errorf("channel %s: truncated reassembled PDU (got %d, want %d)", ch.name, got, want)
		}
		pdu := ch.buf[:ch.total]
		if c.debugEnabled() {
			c.logDebug("channel %s: % x", ch.name, pdu[:min(len(pdu), 48)])
		}
		if ch.handle != nil {
			ch.handle(pdu)
		}
		if cap(ch.buf) > maxChannelBufRetain {
			ch.buf = nil
		} else {
			ch.buf = ch.buf[:0]
		}
		ch.total = 0
		ch.active = false
	}
	return true, nil
}

// SendInputEvents sends n fast-path input events at once, as one PDU, with
// zero steady-state heap allocations.
func (c *Client) SendInputEvents(n int, data []byte) error {
	if n <= 0 {
		return nil
	}
	if n > 255 {
		return fmt.Errorf("fast-path input: too many events (%d)", n)
	}
	// Up to 15 events fit the header; more go in numEvents after length.
	extra := 0
	header := byte(n) << 2
	if n >= 16 {
		header = 0
		extra = 1
	}
	length := 1 + extra + len(data)
	lenBytes := 1
	if length+1 > 0x7f {
		lenBytes = 2
	}
	total := 1 + lenBytes + extra + len(data)
	if total > 0x7fff {
		return fmt.Errorf("fast-path input PDU too large: %d bytes", total)
	}

	c.writeMu.Lock()
	var frame []byte
	if total <= len(c.inputTxBuf) {
		frame = c.inputTxBuf[:total]
	} else {
		if cap(c.channelTxBuf) < total {
			c.channelTxBuf = make([]byte, total)
		}
		frame = c.channelTxBuf[:total]
	}
	frame[0] = header
	pos := 1
	if lenBytes == 2 {
		binary.BigEndian.PutUint16(frame[1:3], uint16(length+2)|0x8000) // #nosec G115
		pos = 3
	} else {
		frame[1] = byte(length + 1)
		pos = 2
	}
	if extra == 1 {
		frame[pos] = byte(n)
		pos++
	}
	copy(frame[pos:], data)

	c.connMu.RLock()
	conn := c.conn
	closed := c.closed
	c.connMu.RUnlock()
	if closed || conn == nil {
		c.writeMu.Unlock()
		return net.ErrClosed
	}
	_, err := conn.Write(frame)
	c.writeMu.Unlock()
	return err
}

// receiveIO reads the next PDU of the I/O channel, during the connection
// sequence, giving virtual channel data that comes first to its channel and
// skipping fast-path updates.
func (c *Client) receiveIO() (io.Reader, error) {
	for {
		c.connMu.RLock()
		br := c.buffReader
		c.connMu.RUnlock()
		if br == nil {
			_, wire, err := c.mcsLayer.Receive()
			return wire, err
		}
		protocol, err := receiveProtocol(br)
		if err != nil {
			return nil, err
		}
		if !protocol.IsX224() {
			// Skipped, but decompressed: the history goes on from it.
			u, err := c.fastPath.Receive()
			if err != nil {
				return nil, err
			}
			if _, err := c.decompressFastPath(u.Data); err != nil {
				return nil, err
			}
			continue
		}
		channelID, wire, err := c.mcsLayer.Receive()
		if err != nil {
			return nil, err
		}
		if handled, err := c.channelData(channelID, wire); handled {
			if err != nil {
				return nil, err
			}
			continue
		}
		// Connect-time auto-detection comes between licensing and the
		// capabilities exchange.
		wire, handled, err := c.autodetectOr(wire)
		if err != nil {
			return nil, err
		}
		if handled {
			continue
		}
		return wire, nil
	}
}

// reactivate runs the capabilities exchange and connection finalization
// again, after the server deactivated the session (MS-RDPBCGR 1.3.1.3).
func (c *Client) reactivate() error {
	if err := c.capabilitiesExchange(); err != nil {
		return err
	}
	if err := c.connectionFinalization(); err != nil {
		return err
	}
	if c.debugEnabled() {
		c.mu.RLock()
		w, h, shareID := c.desktopWidth, c.desktopHeight, c.shareID
		c.mu.RUnlock()
		c.logDebug("reactivated at %dx%d, share %#x", w, h, shareID)
	}
	return c.sendRefreshRect()
}
