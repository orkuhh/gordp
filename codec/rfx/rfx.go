// Package rfx decodes RemoteFX (MS-RDPRFX) message streams into 64×64
// RGBA tiles. It follows the spec and FreeRDP's decoder (rfx.c,
// rfx_rlgr.c, rfx_quantization.c, rfx_dwt.c, prim_colors.c), which is
// what Windows servers are tested against.
package rfx

import "errors"

// Tile dimensions (fixed by MS-RDPRFX).
const (
	TileSize     = 64
	TilePixels   = TileSize * TileSize // 4096
	TileRGBASize = TilePixels * 4      // 16384 bytes
)

// Entropy modes, as Context.EntropyMode holds them.
const (
	RLGR1 = 1
	RLGR3 = 3
)

// Block types (MS-RDPRFX 2.2.2.1.1, 2.2.2.3.4, 2.2.2.3.4.1).
const (
	WBT_SYNC           uint16 = 0xCCC0
	WBT_CODEC_VERSIONS uint16 = 0xCCC1
	WBT_CHANNELS       uint16 = 0xCCC2
	WBT_CONTEXT        uint16 = 0xCCC3
	WBT_FRAME_BEGIN    uint16 = 0xCCC4
	WBT_FRAME_END      uint16 = 0xCCC5
	WBT_REGION         uint16 = 0xCCC6
	WBT_EXTENSION      uint16 = 0xCCC7 // carries the TS_RFX_TILESET
	CBT_REGION         uint16 = 0xCAC1
	CBT_TILESET        uint16 = 0xCAC2 // subtype of a WBT_EXTENSION block
	CBT_TILE           uint16 = 0xCAC3
)

// Protocol constants.
const (
	WF_MAGIC          uint32 = 0xCACCACCA
	WF_VERSION_1_0    uint16 = 0x0100
	CLW_ENTROPY_RLGR1 uint16 = 0x01
	CLW_ENTROPY_RLGR3 uint16 = 0x04
)

// Errors.
var (
	ErrInvalidBlockType   = errors.New("rfx: invalid block type")
	ErrInvalidBlockLength = errors.New("rfx: invalid block length")
	ErrInvalidHeader      = errors.New("rfx: invalid header message")
	ErrInvalidTileData    = errors.New("rfx: invalid tile data")
	ErrRLGRDecodeError    = errors.New("rfx: RLGR decode error")
	ErrInvalidQuantValues = errors.New("rfx: invalid quantization values")
	ErrNoEntropyMode      = errors.New("rfx: no entropy mode known")
)

// Tile is a decoded 64×64 tile.
type Tile struct {
	X    uint16 // tile column; the tile's pixel x is X*TileSize
	Y    uint16 // tile row; the tile's pixel y is Y*TileSize
	RGBA []byte // 64×64 pixels, top-down, R,G,B,A with A=255
}

// Frame is what one ParseRFXMessage call decoded.
//
// Rects is the region of the frame (TS_RFX_REGION), relative to the same
// origin as the tiles: only the parts of the tiles inside the union of
// the rects are to be drawn (FreeRDP rfx_process_message). A region with
// no rects means the whole channel, and is returned as one rect of the
// channel's size when a TS_RFX_CHANNELS message gave it; Rects is empty
// when the stream had no region or no size is known.
type Frame struct {
	FrameIdx uint32
	Tiles    []*Tile
	Rects    []Rect
}

// Rect is a TS_RFX_RECT.
type Rect struct {
	X, Y          uint16
	Width, Height uint16
}

// Context is the decoder state that header messages set and later
// messages use. One Context must not be used by two ParseRFXMessage
// calls at once.
type Context struct {
	Width, Height uint16 // of the first channel (TS_RFX_CHANNELS)
	EntropyMode   uint8  // RLGR1 or RLGR3 from TS_RFX_CONTEXT; 0 until one is seen

	// pix, tiles and tilePtrs are the decoded tiles' buffers, which the next
	// message's tiles reuse: 8 MB a 1080p frame isn't garbage each time.
	pix      []byte
	tiles    []Tile
	tilePtrs []*Tile
	// Reused per-message parse buffers (valid until next ParseRFXMessage on ctx).
	frame   Frame
	rects   []Rect
	jobs    []tileJob
	scratch *scratch
}

// NewContext returns a Context with no header messages seen.
func NewContext() *Context {
	return &Context{}
}
