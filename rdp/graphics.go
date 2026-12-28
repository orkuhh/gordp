package rdp

import (
	"errors"
	"sync"

	"github.com/orkuhh/gordp/codec/zgfx"
	"github.com/orkuhh/gordp/protocol/drdynvc"
	"github.com/orkuhh/gordp/protocol/mcs"
	"github.com/orkuhh/gordp/protocol/pdu"
)

// GraphicsChannelName is the graphics pipeline's dynamic channel
// (MS-RDPEGFX 2.1).
const GraphicsChannelName = "Microsoft::Windows::RDS::Graphics"

// GraphicsHandler takes the graphics pipeline (MS-RDPEGFX): with it the
// server draws the desktop on surfaces, with codecs, in frames, rather
// than in bitmap updates.
type GraphicsHandler struct {
	// Opened is called as the server opens the channel: the client
	// advertises its capabilities then (SendGraphics).
	Opened func()
	// Data takes the PDUs the server sent, decompressed: one or more
	// RDPGFX PDUs, each with its header. When PoolData and PoolDataPtr are
	// nil, the slice backing array may be reused on the next receive call.
	Data func(pdus []byte)
	// PoolData, when set, receives a pooled decompressed slice owned by the
	// handler until returned via PutGraphicsBuf (zero steady-state allocs
	// across async decode goroutines).
	PoolData func(pdus []byte)
	// PoolDataPtr, when set, receives a pooled *[]byte owned by the handler
	// until returned via PutGraphicsBufPtr (0 B/op, 0 allocs/op handoff).
	// Takes precedence over PoolData when both are set.
	PoolDataPtr func(pdus *[]byte)
}

var (
	zgfxBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 64<<10)
			return &b
		},
	}
	// zgfxHdrPool recycles the *[]byte slice-header wrappers used by the
	// PoolData path so PutGraphicsBuf can return a slice by value without
	// allocating a header on every frame.
	zgfxHdrPool = sync.Pool{
		New: func() any {
			return new([]byte)
		},
	}
)

// PutGraphicsBuf returns a slice received from GraphicsHandler.PoolData back
// to the decompression buffer pool. Buffers over maxGraphicsBufRetain are
// dropped so transient bursts do not pin memory.
func PutGraphicsBuf(b []byte) {
	bp := zgfxHdrPool.Get().(*[]byte)
	if cap(b) == 0 || cap(b) > maxGraphicsBufRetain {
		// The receive-side counterpart parked its now-empty wrapper in
		// zgfxHdrPool; discard this one so the pool does not grow on drops.
		return
	}
	*bp = b[:0]
	zgfxBufPool.Put(bp)
}

// PutGraphicsBufPtr returns a *[]byte received from
// GraphicsHandler.PoolDataPtr back to the decompression buffer pool with zero
// heap allocations. Buffers over maxGraphicsBufRetain are dropped so
// transient bursts do not pin memory.
func PutGraphicsBufPtr(bp *[]byte) {
	if bp == nil || cap(*bp) == 0 || cap(*bp) > maxGraphicsBufRetain {
		return
	}
	*bp = (*bp)[:0]
	zgfxBufPool.Put(bp)
}

func (c *Client) getGraphics() *graphics {
	c.mu.RLock()
	g := c.graphics
	c.mu.RUnlock()
	return g
}

// EnableGraphics has the client ask for the graphics pipeline, which a
// server that has it uses in place of bitmap updates. h's functions are
// called on the goroutine reading the server's updates. DRDYNVC is enabled
// automatically when not already configured.
func (c *Client) EnableGraphics(h GraphicsHandler) {
	c.mu.Lock()
	c.graphics = &graphics{client: c, h: h, zgfx: zgfx.NewDecompressor()}
	c.mu.Unlock()
	c.ensureDisplayControl()
}

// SendGraphics sends RDPGFX PDUs to the server, uncompressed, as clients
// send them.
func (c *Client) SendGraphics(pdus []byte) error {
	c.mu.RLock()
	dc := c.displayControl
	g := c.graphics
	c.mu.RUnlock()
	if dc == nil || g == nil {
		return errors.New("no graphics pipeline")
	}
	return dc.sendGraphics(pdus)
}

// maxDynamicMessage is the most a dynamic channel's message may be: a
// graphics pipeline's frame of a large desktop, uncompressed, fits.
const maxDynamicMessage = 64 << 20

// maxGraphicsBufRetain is the largest reassembly/decompression buffer kept
// for reuse between frames. It covers a full 4K RGBA frame (~33 MiB) with
// protocol headroom while bounding steady-state RSS per client.
const maxGraphicsBufRetain = 36 << 20

// graphics is the graphics pipeline's state: its decompression history.
type graphics struct {
	client *Client
	h      GraphicsHandler
	zgfx   *zgfx.Decompressor
	outBuf []byte // reused when h.Data is used synchronously
}

// releaseBuffers drops retained decompression output so a closed graphics
// channel does not pin a multi-megabyte 4K frame buffer.
func (g *graphics) releaseBuffers() {
	g.outBuf = nil
}

// reset clears ZGFX history when the server reopens the EGFX dynamic channel
// (e.g. after session reactivation or desktop switch).
func (g *graphics) reset() {
	if g.zgfx == nil {
		g.zgfx = zgfx.NewDecompressor()
	} else {
		g.zgfx.Reset()
	}
	g.releaseBuffers()
}

// receive takes a whole message of the channel: RDP_SEGMENTED_DATA.
func (g *graphics) receive(data []byte) error {
	if g.h.PoolDataPtr != nil || g.h.PoolData != nil {
		bp := zgfxBufPool.Get().(*[]byte)
		pdus, err := g.zgfx.DecompressAppend((*bp)[:0], data)
		if err != nil {
			if cap(pdus) > 0 && cap(pdus) <= maxGraphicsBufRetain {
				*bp = pdus
			}
			PutGraphicsBufPtr(bp)
			// What follows refers to a history this message didn't fill: the
			// pictures go wrong from here, which is for the log to say.
			g.client.logWarn("Graphics pipeline: %d bytes: %v", len(data), err)
			return err
		}
		if len(pdus) == 0 {
			if cap(pdus) > 0 && cap(pdus) <= maxGraphicsBufRetain {
				*bp = pdus
			}
			PutGraphicsBufPtr(bp)
			return nil
		}
		if g.h.PoolDataPtr != nil {
			*bp = pdus
			g.h.PoolDataPtr(bp)
			return nil
		}
		// PoolData receives the slice by value; recycle the wrapper header so
		// its matching PutGraphicsBuf does not allocate.
		*bp = nil
		zgfxHdrPool.Put(bp)
		g.h.PoolData(pdus)
		return nil
	}

	pdus, err := g.zgfx.DecompressAppend(g.outBuf[:0], data)
	if err != nil {
		// What follows refers to a history this message didn't fill: the
		// pictures go wrong from here, which is for the log to say.
		g.client.logWarn("Graphics pipeline: %d bytes: %v", len(data), err)
		return err
	}
	if cap(pdus) <= maxGraphicsBufRetain {
		g.outBuf = pdus
	} else {
		g.outBuf = nil
	}
	if g.h.Data != nil && len(pdus) > 0 {
		g.h.Data(pdus)
	}
	return nil
}

// earlyGraphicsFlag is the client core data's flag that it takes the
// graphics pipeline.
func (c *Client) earlyGraphicsFlag() uint16 {
	if c.getGraphics() == nil {
		return 0
	}
	return pdu.ECFSupportDynvcGFXProtocol
}

func (h *DisplayControlHandler) sendGraphics(data []byte) error {
	h.sendMu.Lock()
	defer h.sendMu.Unlock()

	h.mu.Lock()
	channelID := h.gfxChannelID
	drdynvcCh := h.drdynvcChannelID
	client := h.client
	h.mu.Unlock()
	if channelID == 0 {
		return errors.New("the channel isn't open")
	}
	if drdynvcCh == 0 {
		return errors.New("DRDYNVC channel not initialized")
	}
	return h.sendDynamicLocked(channelID, drdynvcCh, client, data)
}

// sendDynamic sends data on a dynamic channel, in DYNVC_DATA PDUs that
// fit a static channel's chunk, the first a DYNVC_DATA_FIRST giving the
// whole length when it takes more than one.
func (h *DisplayControlHandler) sendDynamic(channelID uint32, data []byte) error {
	if channelID == 0 {
		return errors.New("the channel isn't open")
	}
	h.sendMu.Lock()
	defer h.sendMu.Unlock()

	h.mu.Lock()
	drdynvcCh := h.drdynvcChannelID
	client := h.client
	h.mu.Unlock()
	if drdynvcCh == 0 {
		return errors.New("DRDYNVC channel not initialized")
	}
	return h.sendDynamicLocked(channelID, drdynvcCh, client, data)
}

func (h *DisplayControlHandler) sendDynamicLocked(channelID uint32, drdynvcCh uint16, client *Client, data []byte) error {
	client.mu.RLock()
	vcChunk := client.serverVCChunkSize
	userID := client.userID
	client.mu.RUnlock()
	if vcChunk < channelChunkLength {
		vcChunk = channelChunkLength
	} else if vcChunk > pdu.MaxVCChunkSize {
		vcChunk = pdu.MaxVCChunkSize
	}
	room := vcChunk - 8
	if mp, ok := client.mcsLayer.(*mcs.Protocol); ok {
		var dynHdr [10]byte
		if len(data) <= room {
			hn := drdynvc.EncodeDataHeader(&dynHdr, channelID)
			return mp.SendSVCChunk(userID, drdynvcCh, uint32(hn+len(data)), uint32(ChannelFlagFirst|ChannelFlagLast), dynHdr, hn, data) // #nosec G115
		}
		batch, err := mp.BeginSVCBatch(client.tpktLayer, userID, drdynvcCh)
		if err != nil {
			return err
		}
		defer batch.Discard()
		first := true
		for len(data) > 0 {
			var hn int
			if first {
				hn = encodeDataFirstHeader(&dynHdr, channelID, len(data))
			} else {
				hn = drdynvc.EncodeDataHeader(&dynHdr, channelID)
			}
			n := min(len(data), room-hn)
			if err := batch.Append(uint32(hn+n), uint32(ChannelFlagFirst|ChannelFlagLast), dynHdr, hn, data[:n]); err != nil { // #nosec G115
				_ = batch.Flush()
				return err
			}
			data, first = data[n:], false
		}
		return batch.Flush()
	}

	if len(data) <= room {
		p := &drdynvc.DataPDU{ChannelID: channelID, Data: data}
		return h.sendDRDYNVCLocked(p.Serialize())
	}
	first := true
	for len(data) > 0 {
		var head []byte
		if first {
			head = dataFirstHeader(channelID, len(data))
		} else {
			p := &drdynvc.DataPDU{ChannelID: channelID}
			head = p.Serialize()
		}
		n := min(len(data), room-len(head))
		if err := h.sendDRDYNVCLocked(append(head, data[:n]...)); err != nil {
			return err
		}
		data, first = data[n:], false
	}
	return nil
}

func encodeDataFirstHeader(dst *[10]byte, channelID uint32, length int) int {
	hdr := drdynvc.Header{CbChID: 2, Sp: 2, Cmd: drdynvc.CmdDataFirst}
	dst[0] = hdr.Serialize()
	dst[1] = byte(channelID)
	dst[2] = byte(channelID >> 8)
	dst[3] = byte(channelID >> 16)
	dst[4] = byte(channelID >> 24)
	dst[5] = byte(length)       // #nosec G115 -- a PDU's length
	dst[6] = byte(length >> 8)  // #nosec G115
	dst[7] = byte(length >> 16) // #nosec G115
	dst[8] = byte(length >> 24) // #nosec G115
	return 9
}

// dataFirstHeader is a DYNVC_DATA_FIRST's header, channel ID and 32-bit
// length (MS-RDPEDYC 2.2.3.1).
func dataFirstHeader(channelID uint32, length int) []byte {
	var dst [10]byte
	n := encodeDataFirstHeader(&dst, channelID, length)
	out := make([]byte, n)
	copy(out, dst[:n])
	return out
}
