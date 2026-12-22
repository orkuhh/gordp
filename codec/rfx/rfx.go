// Package rfx decodes RemoteFX (MS-RDPRFX) message streams into 64×64
// RGBA tiles. It follows the spec and FreeRDP's decoder (rfx.c,
// rfx_rlgr.c, rfx_quantization.c, rfx_dwt.c, prim_colors.c), which is
// what Windows servers are tested against.
package rfx

import "errors"

// Tile dimensions (fixed by MS-RDPRFX).
const (
	// TileSize is the width and height of a RemoteFX tile in pixels.
	TileSize = 64
	// TilePixels is the number of pixels in a single RemoteFX tile.
	TilePixels = TileSize * TileSize // 4096
	// TileRGBASize is the byte size of a decoded RGBA RemoteFX tile.
	TileRGBASize = TilePixels * 4 // 16384 bytes
)

// Entropy modes, as Context.EntropyMode holds them.
const (
	// RLGR1 selects Run-Length Golomb-Rice mode 1 entropy coding.
	RLGR1 = 1
	// RLGR3 selects Run-Length Golomb-Rice mode 3 entropy coding.
	RLGR3 = 3
)

// Block types (MS-RDPRFX 2.2.2.1.1, 2.2.2.3.4, 2.2.2.3.4.1).
const (
	// BlockSync identifies a TS_RFX_SYNC block.
	BlockSync uint16 = 0xCCC0
	// BlockCodecVersions identifies a TS_RFX_CODEC_VERSIONS block.
	BlockCodecVersions uint16 = 0xCCC1
	// BlockChannels identifies a TS_RFX_CHANNELS block.
	BlockChannels uint16 = 0xCCC2
	// BlockContext identifies a TS_RFX_CONTEXT block.
	BlockContext uint16 = 0xCCC3
	// BlockFrameBegin identifies a TS_RFX_FRAME_BEGIN block.
	BlockFrameBegin uint16 = 0xCCC4
	// BlockFrameEnd identifies a TS_RFX_FRAME_END block.
	BlockFrameEnd uint16 = 0xCCC5
	// BlockRegion identifies a TS_RFX_REGION block.
	BlockRegion uint16 = 0xCCC6
	// BlockExtension identifies a WBT_EXTENSION block carrying TS_RFX_TILESET.
	BlockExtension uint16 = 0xCCC7
	// BlockRegionType identifies the regionType field in TS_RFX_REGION.
	BlockRegionType uint16 = 0xCAC1
	// BlockTileset identifies the TS_RFX_TILESET subtype of a BlockExtension block.
	BlockTileset uint16 = 0xCAC2
	// BlockTile identifies a TS_RFX_TILE entry within a tileset.
	BlockTile uint16 = 0xCAC3
)

// Legacy block type aliases.
const (
	// Deprecated: Use BlockSync.
	WBT_SYNC = BlockSync
	// Deprecated: Use BlockCodecVersions.
	WBT_CODEC_VERSIONS = BlockCodecVersions
	// Deprecated: Use BlockChannels.
	WBT_CHANNELS = BlockChannels
	// Deprecated: Use BlockContext.
	WBT_CONTEXT = BlockContext
	// Deprecated: Use BlockFrameBegin.
	WBT_FRAME_BEGIN = BlockFrameBegin
	// Deprecated: Use BlockFrameEnd.
	WBT_FRAME_END = BlockFrameEnd
	// Deprecated: Use BlockRegion.
	WBT_REGION = BlockRegion
	// Deprecated: Use BlockExtension.
	WBT_EXTENSION = BlockExtension
	// Deprecated: Use BlockRegionType.
	CBT_REGION = BlockRegionType
	// Deprecated: Use BlockTileset.
	CBT_TILESET = BlockTileset
	// Deprecated: Use BlockTile.
	CBT_TILE = BlockTile
)

// Protocol constants (MS-RDPRFX 2.2.2.1.1, 2.2.2.2.4).
const (
	// SyncMagic is the TS_RFX_SYNC magic value.
	SyncMagic uint32 = 0xCACCACCA
	// Version10 is the RemoteFX protocol version 1.0 identifier.
	Version10 uint16 = 0x0100
	// EntropyRLGR1 is the wire flag for RLGR1 entropy coding.
	EntropyRLGR1 uint16 = 0x01
	// EntropyRLGR3 is the wire flag for RLGR3 entropy coding.
	EntropyRLGR3 uint16 = 0x04
)

// Legacy protocol constant aliases.
const (
	// Deprecated: Use SyncMagic.
	WF_MAGIC = SyncMagic
	// Deprecated: Use Version10.
	WF_VERSION_1_0 = Version10
	// Deprecated: Use EntropyRLGR1.
	CLW_ENTROPY_RLGR1 = EntropyRLGR1
	// Deprecated: Use EntropyRLGR3.
	CLW_ENTROPY_RLGR3 = EntropyRLGR3
)

// Errors returned by the RemoteFX decoder.
var (
	// ErrNilContext indicates ParseMessage or ParseRFXMessage was called with a nil Context.
	ErrNilContext = errors.New("rfx: nil context")
	// ErrInvalidBlockType indicates an unexpected block type in a tileset.
	ErrInvalidBlockType = errors.New("rfx: invalid block type")
	// ErrInvalidBlockLength indicates a truncated or inconsistent block length.
	ErrInvalidBlockLength = errors.New("rfx: invalid block length")
	// ErrInvalidHeader indicates a malformed RemoteFX header message or channel identifier.
	ErrInvalidHeader = errors.New("rfx: invalid header message")
	// ErrInvalidTileData indicates tile component lengths exceed the tile payload.
	ErrInvalidTileData = errors.New("rfx: invalid tile data")
	// ErrRLGRDecodeError indicates an invalid or overflowing RLGR entropy stream.
	ErrRLGRDecodeError = errors.New("rfx: RLGR decode error")
	// ErrInvalidQuantValues indicates missing, zero, or out-of-range quantization values.
	ErrInvalidQuantValues = errors.New("rfx: invalid quantization values")
	// ErrNoEntropyMode indicates no entropy mode was specified by context or tileset.
	ErrNoEntropyMode = errors.New("rfx: no entropy mode known")
)

// Tile is a decoded 64×64 tile.
type Tile struct {
	X    uint16 // tile column; the tile's pixel x is X*TileSize
	Y    uint16 // tile row; the tile's pixel y is Y*TileSize
	RGBA []byte // 64×64 pixels, top-down, R,G,B,A with A=255
}

// Frame is what one ParseMessage or ParseRFXMessage call decoded.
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
// messages use. One Context must not be used concurrently by multiple
// ParseMessage or ParseRFXMessage calls.
type Context struct {
	Width, Height uint16 // of the first channel (TS_RFX_CHANNELS)
	EntropyMode   uint8  // RLGR1 or RLGR3 from TS_RFX_CONTEXT; 0 until one is seen

	// pix, tiles and tilePtrs are the decoded tiles' buffers, which the next
	// message's tiles reuse: 8 MB a 1080p frame isn't garbage each time.
	pix      []byte
	tiles    []Tile
	tilePtrs []*Tile
	// Reused per-message parse buffers (valid until next ParseMessage on ctx).
	frame   Frame
	rects   []Rect
	jobs    []tileJob
	scratch *scratch
}

// NewContext returns a Context with no header messages seen.
func NewContext() *Context {
	return &Context{}
}
