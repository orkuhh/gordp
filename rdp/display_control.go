package rdp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"

	"github.com/orkuhh/gordp/protocol/drdynvc"
	"github.com/orkuhh/gordp/protocol/mcs"
	"github.com/orkuhh/gordp/protocol/pdu"
	"github.com/orkuhh/gordp/protocol/rdpedisp"
)

// DynamicChannelHandler handles lifecycle and message callbacks for a custom
// MS-RDPEDYC dynamic virtual channel registered via AddDynamicChannel or
// WithDynamicChannel. Callbacks run on the goroutine calling GetUpdate /
// ReadUpdate.
type DynamicChannelHandler struct {
	Opened func(channelID uint32)
	Data   func(data []byte)
	Closed func()
}

// AddDynamicChannel registers a custom DRDYNVC dynamic virtual channel and
// automatically ensures DRDYNVC is initialized. Must be called before
// Connect / ConnectContext.
func (c *Client) AddDynamicChannel(name string, handler DynamicChannelHandler) error {
	if name == "" {
		return errors.New("dynamic channel name must not be empty")
	}
	if name == rdpedisp.ChannelName || name == GraphicsChannelName {
		return fmt.Errorf("dynamic channel %q is reserved", name)
	}
	c.mu.Lock()
	if c.dynChannels == nil {
		c.dynChannels = make(map[string]DynamicChannelHandler)
	}
	c.dynChannels[name] = handler
	c.mu.Unlock()
	c.ensureDisplayControl()
	return nil
}

// SendDynamicChannel sends a message on an open custom DRDYNVC dynamic virtual
// channel, fragmenting into DYNVC_DATA_FIRST / DYNVC_DATA PDUs when larger
// than the negotiated static virtual channel chunk size.
func (c *Client) SendDynamicChannel(name string, data []byte) error {
	c.mu.RLock()
	dc := c.displayControl
	c.mu.RUnlock()
	if dc == nil {
		return fmt.Errorf("dynamic channel %q is not enabled", name)
	}
	dc.mu.Lock()
	chID := dc.customByName[name]
	dc.mu.Unlock()
	if chID == 0 {
		return fmt.Errorf("dynamic channel %q is not open", name)
	}
	return dc.sendDynamic(chID, data)
}

// DisplayControlHandler manages the display control dynamic channel
type DisplayControlHandler struct {
	client           *Client
	drdynvcChannelID uint16 // Static channel ID for drdynvc
	dispChannelID    uint32 // Dynamic channel ID for display control
	caps             *rdpedisp.CapsPDU
	ready            bool
	mu               sync.Mutex
	dataMu           sync.Mutex // serializes HandleDRDYNVC create/data/close mutations (lock order: dataMu -> mu)
	sendMu           sync.Mutex // serializes multi-chunk sends on DRDYNVC (lock order: sendMu -> mu)

	// Pending resize request
	pendingWidth  uint32
	pendingHeight uint32
	hasPending    bool

	// gfxChannelID is the graphics pipeline's channel, when open.
	gfxChannelID  uint32
	gfxOpenedOnce bool
	// Reusable reassembly buffer for the high-frequency graphics pipeline
	// channel (reader goroutine only; zero steady-state allocs per frame).
	gfxReasm  []byte
	gfxTotal  int
	gfxActive bool
	// customByID and customByName map open custom dynamic virtual channels.
	customByID   map[uint32]string
	customByName map[string]uint32
	// partial holds the messages arriving in pieces for non-gfx channels.
	partial map[uint32]*partialMessage
}

type partialMessage struct {
	data  []byte
	total int
}

func (h *DisplayControlHandler) graphicsChannel() uint32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gfxChannelID
}

// NewDisplayControlHandler creates a new display control handler
func NewDisplayControlHandler(client *Client) *DisplayControlHandler {
	return &DisplayControlHandler{
		client: client,
	}
}

// Initialize sets up the display control handler
func (h *DisplayControlHandler) Initialize(drdynvcChannelID uint16) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drdynvcChannelID = drdynvcChannelID
	h.ready = false
}

// HandleDRDYNVC processes DRDYNVC channel data
func (h *DisplayControlHandler) HandleDRDYNVC(data []byte) error {
	if len(data) < 1 {
		return fmt.Errorf("empty DRDYNVC data")
	}

	cmd, cbChID, remaining, err := drdynvc.ParsePDU(data)
	if err != nil {
		return err
	}

	switch cmd {
	case drdynvc.CmdCapability:
		return h.handleCaps(data)
	case drdynvc.CmdCreate:
		return h.handleCreateRequest(cbChID, remaining)
	case drdynvc.CmdData, drdynvc.CmdDataFirst:
		return h.handleData(cbChID, remaining, cmd == drdynvc.CmdDataFirst, data[0]>>2&0x3)
	case drdynvc.CmdClose:
		return h.handleClose(cbChID, remaining)
	default:
		// Ignore unknown commands
		return nil
	}
}

// handleCaps processes DYNVC_CAPS from server
func (h *DisplayControlHandler) handleCaps(data []byte) error {
	caps := &drdynvc.CapsPDU{}
	if err := caps.Deserialize(bytes.NewReader(data)); err != nil {
		return fmt.Errorf("parse DRDYNVC caps: %w", err)
	}

	// xrdp only accepts version 2 or 3 - validate
	if caps.Version < drdynvc.CapsVersion2 {
		return fmt.Errorf("unsupported DRDYNVC version %d (need >= 2)", caps.Version)
	}

	// The client speaks version 2, with neither compression nor soft
	// sync; the response has only the version (MS-RDPEDYC 2.2.1.2).
	version := caps.Version
	if version > drdynvc.CapsVersion2 {
		version = drdynvc.CapsVersion2
	}

	response := &drdynvc.CapsPDU{Version: version}
	return h.sendDRDYNVC(response.Serialize())
}

// evictChannelIDLocked clears any prior owner of channelID across display
// control, graphics pipeline, and custom dynamic channel slots. It reports
// whether the graphics channel was evicted.
// Caller must hold h.mu.
func (h *DisplayControlHandler) evictChannelIDLocked(channelID uint32) (evictedGfx bool) {
	if h.dispChannelID == channelID {
		h.dispChannelID = 0
		h.ready = false
		h.caps = nil
		h.hasPending = false
	}
	if h.gfxChannelID == channelID {
		h.gfxChannelID = 0
		h.gfxActive = false
		h.gfxTotal = 0
		h.gfxReasm = nil
		evictedGfx = true
	}
	if prevName, ok := h.customByID[channelID]; ok {
		delete(h.customByID, channelID)
		if h.customByName[prevName] == channelID {
			delete(h.customByName, prevName)
		}
	}
	delete(h.partial, channelID)
	return evictedGfx
}

// releaseBuffers drops retained EGFX reassembly and decompression output
// buffers when no handler is actively receiving. It never blocks on dataMu:
// Close can be called from inside a GraphicsHandler callback that holds
// dataMu, in which case that callback's finishing path drops the buffers.
// Lock order: dataMu -> mu, then client.mu via getGraphics.
func (h *DisplayControlHandler) releaseBuffers() {
	if h == nil || !h.dataMu.TryLock() {
		return
	}
	defer h.dataMu.Unlock()
	h.mu.Lock()
	h.gfxActive = false
	h.gfxTotal = 0
	h.gfxReasm = nil
	h.mu.Unlock()
	if h.client != nil {
		if gfx := h.client.getGraphics(); gfx != nil {
			gfx.releaseBuffers()
		}
	}
}

// handleCreateRequest answers the server opening a dynamic channel
// (DYNVC_CREATE_REQ, MS-RDPEDYC 2.2.2.1): the client takes the display
// control channel, graphics pipeline channel, and registered custom channels,
// refusing channel ID 0 and unregistered channels.
func (h *DisplayControlHandler) handleCreateRequest(cbChID uint8, data []byte) error {
	h.dataMu.Lock()
	defer h.dataMu.Unlock()

	channelID, rest, err := drdynvc.ReadChannelID(data, cbChID)
	if err != nil {
		return err
	}
	name := string(rest)
	if i := bytes.IndexByte(rest, 0); i >= 0 {
		name = string(rest[:i])
	}
	status := drdynvc.CreateResultNoListener
	gfx := h.client.getGraphics()
	var (
		needReset    bool
		evictedGfx   bool
		gfxOpened    func()
		customOpened func(uint32)
	)
	if channelID != 0 {
		switch {
		case name == rdpedisp.ChannelName:
			status = drdynvc.CreateResultOK
			h.mu.Lock()
			evictedGfx = h.evictChannelIDLocked(channelID)
			h.dispChannelID = channelID
			h.mu.Unlock()
		case name == GraphicsChannelName && gfx != nil:
			status = drdynvc.CreateResultOK
			gfxOpened = gfx.h.Opened
			h.mu.Lock()
			evictedGfx = h.evictChannelIDLocked(channelID)
			h.gfxChannelID = channelID
			needReset = h.gfxOpenedOnce
			h.gfxOpenedOnce = true
			h.gfxActive = false
			h.gfxTotal = 0
			h.gfxReasm = nil
			h.mu.Unlock()
			if needReset {
				gfx.reset()
			}
		default:
			if custom, ok := h.client.getDynamicChannel(name); ok {
				status = drdynvc.CreateResultOK
				customOpened = custom.Opened
				h.mu.Lock()
				evictedGfx = h.evictChannelIDLocked(channelID)
				if h.customByID == nil {
					h.customByID = make(map[uint32]string)
				}
				if h.customByName == nil {
					h.customByName = make(map[string]uint32)
				}
				if oldID, exists := h.customByName[name]; exists && oldID != channelID {
					delete(h.customByID, oldID)
					delete(h.partial, oldID)
				}
				h.customByID[channelID] = name
				h.customByName[name] = channelID
				h.mu.Unlock()
			}
		}
	}
	if evictedGfx && gfx != nil {
		gfx.releaseBuffers()
	}
	resp := &drdynvc.CreateResponsePDU{ChannelID: channelID, CreationCode: status}
	if err := h.sendDRDYNVC(resp.Serialize(cbChID)); err != nil {
		return err
	}
	if gfxOpened != nil {
		gfxOpened()
	}
	if customOpened != nil {
		customOpened(channelID)
	}
	return nil
}

// handleData takes a DYNVC_DATA or DYNVC_DATA_FIRST (MS-RDPEDYC 2.2.3):
// a whole message, or a piece of one, whose first gives its length in
// lenSize (Sp) bytes.
func (h *DisplayControlHandler) handleData(cbChID uint8, data []byte, first bool, lenSize uint8) error {
	h.dataMu.Lock()
	defer h.dataMu.Unlock()

	channelID, remaining, err := drdynvc.ReadChannelID(data, cbChID)
	if err != nil {
		return err
	}

	gfx := h.client.getGraphics()
	h.mu.Lock()
	gfxCh := h.gfxChannelID
	dispCh := h.dispChannelID
	customName := h.customByID[channelID]

	if channelID != 0 && channelID == gfxCh && gfx != nil {
		if first {
			n := 1 << lenSize // 1, 2 or 4 bytes
			if lenSize > 2 || len(remaining) < n {
				h.mu.Unlock()
				return fmt.Errorf("short DYNVC_DATA_FIRST")
			}
			var total uint64
			for i := n - 1; i >= 0; i-- {
				total = total<<8 | uint64(remaining[i])
			}
			remaining = remaining[n:]
			if total > uint64(len(remaining)) {
				if total > maxDynamicMessage {
					h.gfxActive = false
					h.gfxTotal = 0
					h.mu.Unlock()
					return fmt.Errorf("dynamic channel message of %d bytes", total)
				}
				// Bound the initial allocation: a tiny hostile DYNVC_DATA_FIRST
				// claiming 64 MiB only reserves min(total, 2 MiB) up front.
				initCap := min(int(total), 2<<20)
				if initCap < len(remaining) {
					initCap = len(remaining)
				}
				if cap(h.gfxReasm) < initCap {
					h.gfxReasm = make([]byte, 0, initCap)
				}
				h.gfxReasm = append(h.gfxReasm[:0], remaining...)
				h.gfxTotal = int(total)
				h.gfxActive = true
				h.mu.Unlock()
				return nil
			}
			h.gfxActive = false
			h.gfxTotal = 0
			remaining = remaining[:int(total)]
			h.mu.Unlock()
			return gfx.receive(remaining)
		}
		if h.gfxActive {
			need64 := uint64(len(h.gfxReasm)) + uint64(len(remaining))
			if need64 > maxDynamicMessage {
				h.gfxActive = false
				h.gfxTotal = 0
				h.gfxReasm = nil
				h.mu.Unlock()
				return fmt.Errorf("dynamic channel message exceeds %d bytes", maxDynamicMessage)
			}
			need := int(need64)
			// Once real wire bytes have crossed the 256 KiB threshold, jump
			// directly toward the declared total instead of letting append
			// grow geometrically. Bounded by 16x actually-received bytes and
			// clamped to total and maxDynamicMessage. If the peer sends more
			// bytes than its declared total, fall back to append so existing
			// completion/truncation semantics hold.
			if need > cap(h.gfxReasm) && need <= h.gfxTotal && len(h.gfxReasm) >= 256<<10 {
				target := int64(cap(h.gfxReasm)) * 2
				if grow := int64(len(h.gfxReasm)) * 16; grow > target {
					target = grow
				}
				if target > int64(h.gfxTotal) {
					target = int64(h.gfxTotal)
				}
				if target > maxDynamicMessage {
					target = maxDynamicMessage
				}
				if target < int64(need) {
					target = int64(need)
				}
				grown := make([]byte, len(h.gfxReasm), int(target))
				copy(grown, h.gfxReasm)
				h.gfxReasm = grown
			}
			h.gfxReasm = append(h.gfxReasm, remaining...)
			if len(h.gfxReasm) < h.gfxTotal {
				h.mu.Unlock()
				return nil
			}
			h.gfxActive = false
			remaining = h.gfxReasm[:h.gfxTotal]
			h.mu.Unlock()
			err := gfx.receive(remaining)
			closed := h.client.isClosed()
			h.mu.Lock()
			if closed || cap(h.gfxReasm) > maxGraphicsBufRetain {
				h.gfxReasm = nil
			} else {
				h.gfxReasm = h.gfxReasm[:0]
			}
			h.gfxTotal = 0
			h.mu.Unlock()
			return err
		}
		h.mu.Unlock()
		return gfx.receive(remaining)
	}
	h.mu.Unlock()

	if channelID == 0 || (channelID != dispCh && customName == "") {
		return nil // Not an open channel we handle
	}

	remaining, complete, err := h.reassemblePartial(channelID, remaining, first, lenSize)
	if err != nil || !complete {
		return err
	}

	if customName != "" {
		if custom, ok := h.client.getDynamicChannel(customName); ok && custom.Data != nil {
			custom.Data(remaining)
		}
		return nil
	}

	// Parse display control PDU
	if len(remaining) < 4 {
		return fmt.Errorf("display control data too short")
	}

	pduType, err := rdpedisp.ParsePDUType(remaining)
	if err != nil {
		return err
	}

	if pduType == rdpedisp.PDUTypeCaps {
		caps := &rdpedisp.CapsPDU{}
		if err := caps.Deserialize(bytes.NewReader(remaining)); err != nil {
			return fmt.Errorf("parse display caps: %w", err)
		}

		h.mu.Lock()
		h.caps = caps
		h.ready = true

		// If we have a pending resize, send it now
		if h.hasPending {
			width := h.pendingWidth
			height := h.pendingHeight
			h.hasPending = false
			h.mu.Unlock()
			return h.RequestResize(width, height)
		}
		h.mu.Unlock()
	}

	return nil
}

// reassemblePartial reassembles DYNVC_DATA_FIRST / DYNVC_DATA chunks for
// non-graphics dynamic channels with maxDynamicMessage enforcement.
func (h *DisplayControlHandler) reassemblePartial(channelID uint32, remaining []byte, first bool, lenSize uint8) ([]byte, bool, error) {
	if first {
		n := 1 << lenSize // 1, 2 or 4 bytes
		if lenSize > 2 || len(remaining) < n {
			return nil, false, fmt.Errorf("short DYNVC_DATA_FIRST")
		}
		var total uint64
		for i := n - 1; i >= 0; i-- {
			total = total<<8 | uint64(remaining[i])
		}
		remaining = remaining[n:]
		if total > uint64(len(remaining)) {
			if total > maxDynamicMessage {
				h.mu.Lock()
				delete(h.partial, channelID)
				h.mu.Unlock()
				return nil, false, fmt.Errorf("dynamic channel message of %d bytes", total)
			}
			h.mu.Lock()
			if h.partial == nil {
				h.partial = map[uint32]*partialMessage{}
			}
			initCap := min(int(total), 64<<10)
			if initCap < len(remaining) {
				initCap = len(remaining)
			}
			h.partial[channelID] = &partialMessage{data: append(make([]byte, 0, initCap), remaining...), total: int(total)}
			h.mu.Unlock()
			return nil, false, nil
		}
		h.mu.Lock()
		delete(h.partial, channelID)
		h.mu.Unlock()
		return remaining[:int(total)], true, nil
	}

	h.mu.Lock()
	p := h.partial[channelID]
	if p != nil {
		if len(p.data)+len(remaining) > maxDynamicMessage {
			delete(h.partial, channelID)
			h.mu.Unlock()
			return nil, false, fmt.Errorf("dynamic channel message exceeds %d bytes", maxDynamicMessage)
		}
		p.data = append(p.data, remaining...)
		if len(p.data) < p.total {
			h.mu.Unlock()
			return nil, false, nil
		}
		delete(h.partial, channelID)
		remaining = p.data[:p.total]
	}
	h.mu.Unlock()
	return remaining, true, nil
}

// handleClose processes channel close
func (h *DisplayControlHandler) handleClose(cbChID uint8, data []byte) error {
	h.dataMu.Lock()
	defer h.dataMu.Unlock()

	channelID, _, err := drdynvc.ReadChannelID(data, cbChID)
	if err != nil {
		return err
	}

	h.mu.Lock()
	if channelID == h.dispChannelID {
		h.ready = false
		h.dispChannelID = 0
		h.caps = nil
		h.hasPending = false
	}
	gfxClosed := channelID != 0 && channelID == h.gfxChannelID
	if gfxClosed {
		h.gfxChannelID = 0
		h.gfxActive = false
		h.gfxTotal = 0
		h.gfxReasm = nil
	}
	customName := h.customByID[channelID]
	if customName != "" {
		delete(h.customByID, channelID)
		if h.customByName[customName] == channelID {
			delete(h.customByName, customName)
		}
	}
	delete(h.partial, channelID)
	h.mu.Unlock()

	if gfxClosed {
		if gfx := h.client.getGraphics(); gfx != nil {
			gfx.releaseBuffers()
		}
	}

	if customName != "" {
		if custom, ok := h.client.getDynamicChannel(customName); ok && custom.Closed != nil {
			custom.Closed()
		}
	}

	return nil
}

// RequestResize sends a display resize request to the server
func (h *DisplayControlHandler) RequestResize(width, height uint32) error {
	h.sendMu.Lock()
	defer h.sendMu.Unlock()

	h.mu.Lock()
	if !h.ready {
		// Queue the request for when the channel is ready
		h.pendingWidth = width
		h.pendingHeight = height
		h.hasPending = true
		h.mu.Unlock()
		return nil
	}

	// Validate against server capabilities
	if h.caps != nil {
		maxArea := h.caps.MaxMonitorAreaSize
		if maxArea > 0 && uint64(width)*uint64(height) > uint64(maxArea) {
			h.mu.Unlock()
			return fmt.Errorf("requested resolution %dx%d exceeds server max area %d", width, height, maxArea)
		}
	}

	dispChannelID := h.dispChannelID
	client := h.client
	h.mu.Unlock()

	// Build monitor layout PDU
	layoutPDU := rdpedisp.NewSingleMonitorLayout(width, height)
	layoutPDU.Monitors[0].DesktopScaleFactor, layoutPDU.Monitors[0].DeviceScaleFactor = client.opts.scale()
	layoutData := layoutPDU.Serialize()

	// Wrap in DRDYNVC data PDU
	dataPDU := &drdynvc.DataPDU{
		ChannelID: dispChannelID,
		Data:      layoutData,
	}

	return h.sendDRDYNVCLocked(dataPDU.Serialize())
}

// sendDRDYNVC sends data on the DRDYNVC static channel
func (h *DisplayControlHandler) sendDRDYNVC(data []byte) error {
	h.sendMu.Lock()
	defer h.sendMu.Unlock()
	return h.sendDRDYNVCLocked(data)
}

func (h *DisplayControlHandler) sendDRDYNVCLocked(data []byte) error {
	h.mu.Lock()
	channelID := h.drdynvcChannelID
	client := h.client
	h.mu.Unlock()

	if channelID == 0 {
		return fmt.Errorf("DRDYNVC channel not initialized")
	}

	client.mu.RLock()
	chunkLen := client.serverVCChunkSize
	userID := client.userID
	client.mu.RUnlock()
	if chunkLen < channelChunkLength {
		chunkLen = channelChunkLength
	} else if chunkLen > pdu.MaxVCChunkSize {
		chunkLen = pdu.MaxVCChunkSize
	}
	if mp, ok := client.mcsLayer.(*mcs.Protocol); ok {
		return mp.SendSVCChunks(client.tpktLayer, userID, channelID, 0, chunkLen, data)
	}

	for off := 0; off == 0 || off < len(data); off += chunkLen {
		end := min(off+chunkLen, len(data))
		var flags ChannelFlag
		if off == 0 {
			flags |= ChannelFlagFirst
		}
		if end == len(data) {
			flags |= ChannelFlagLast
		}
		totalLen := 8 + (end - off)
		pkt := make([]byte, totalLen)
		// Total length first (4 bytes), then flags (4 bytes)
		binary.LittleEndian.PutUint32(pkt[0:4], uint32(len(data))) // #nosec G115
		binary.LittleEndian.PutUint32(pkt[4:8], uint32(flags))
		copy(pkt[8:], data[off:end])
		if err := client.sendChannelData(channelID, pkt); err != nil {
			return err
		}
		if len(data) == 0 {
			break
		}
	}
	return nil
}

// sendChannelData sends data on a specific channel
func (c *Client) sendChannelData(channelID uint16, data []byte) error {
	c.mu.RLock()
	userID := c.userID
	c.mu.RUnlock()
	return c.mcsLayer.Send(userID, channelID, data)
}
