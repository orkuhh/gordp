// Package rdpegfx implements MS-RDPEGFX graphics pipeline wire framing and AVC420/AVC444 demuxing.
package rdpegfx

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// ChannelName is the dynamic virtual channel name for MS-RDPEGFX.
const ChannelName = "Microsoft::Windows::RDS::Graphics"

// HeaderSize is the fixed byte size of an RDPGFX_HEADER (MS-RDPEGFX 2.2.2.1).
const HeaderSize = 8

// Command IDs (MS-RDPEGFX 2.2.2.1).
const (
	CmdWireToSurface1           uint16 = 0x0001
	CmdWireToSurface2           uint16 = 0x0002
	CmdDeleteEncodingContext    uint16 = 0x0003
	CmdSolidFill                uint16 = 0x0004
	CmdSurfaceToSurface         uint16 = 0x0005
	CmdSurfaceToCache           uint16 = 0x0006
	CmdCacheToSurface           uint16 = 0x0007
	CmdEvictCacheEntry          uint16 = 0x0008
	CmdCreateSurface            uint16 = 0x0009
	CmdDeleteSurface            uint16 = 0x000A
	CmdStartFrame               uint16 = 0x000B
	CmdEndFrame                 uint16 = 0x000C
	CmdFrameAcknowledge         uint16 = 0x000D
	CmdResetGraphics            uint16 = 0x000E
	CmdMapSurfaceToOutput       uint16 = 0x000F
	CmdCacheImportOffer         uint16 = 0x0010
	CmdCacheImportReply         uint16 = 0x0011
	CmdCapsAdvertise            uint16 = 0x0012
	CmdCapsConfirm              uint16 = 0x0013
	CmdMapSurfaceToWindow       uint16 = 0x0015
	CmdQOEFrameAcknowledge      uint16 = 0x0016
	CmdMapSurfaceToScaledOutput uint16 = 0x0017
	CmdMapSurfaceToScaledWindow uint16 = 0x0018
)

// Codec IDs (MS-RDPEGFX 2.2.2.1 / 2.2.2.2).
const (
	CodecUncompressed  uint16 = 0x0000
	CodecRemoteFX      uint16 = 0x0003
	CodecClear         uint16 = 0x0008
	CodecProgressive   uint16 = 0x0009
	CodecPlanar        uint16 = 0x000A
	CodecAVC420        uint16 = 0x000B
	CodecAlpha         uint16 = 0x000C
	CodecProgressiveV2 uint16 = 0x000D
	CodecAVC444        uint16 = 0x000E
	CodecAVC444v2      uint16 = 0x000F
)

// Pixel formats (MS-RDPEGFX 2.2.1.1).
const (
	PixelFormatXRGB8888 uint8 = 0x20
	PixelFormatARGB8888 uint8 = 0x21
)

// Capability set versions (MS-RDPEGFX 2.2.3.1).
const (
	CapVersion8      uint32 = 0x00080004
	CapVersion81     uint32 = 0x00080105
	CapVersion10     uint32 = 0x000A0002
	CapVersion102    uint32 = 0x000A0200
	CapVersion103    uint32 = 0x000A0301
	CapVersion104    uint32 = 0x000A0400
	CapVersion105    uint32 = 0x000A0502
	CapVersion106    uint32 = 0x000A0600
	CapVersion106Err uint32 = 0x000A0601
	CapVersion107    uint32 = 0x000A0701
)

// Capability flags (MS-RDPEGFX 2.2.3.1–2.2.3.10).
const (
	CapFlagThinClient       uint32 = 0x00000001
	CapFlagSmallCache       uint32 = 0x00000002
	CapFlagAVC420Enabled    uint32 = 0x00000010
	CapFlagAVCDisabled      uint32 = 0x00000020
	CapFlagAVCThinClient    uint32 = 0x00000040
	CapFlagScaledMapDisable uint32 = 0x00000080
)

// Sentinel errors returned by RDPEGFX wire parsers.
var (
	ErrShortHeader   = errors.New("rdpegfx: short PDU header")
	ErrInvalidPDULen = errors.New("rdpegfx: PDU length smaller than header")
	ErrTruncatedPDU  = errors.New("rdpegfx: truncated PDU")
)

// Header represents the common 8-byte RDPGFX_HEADER (MS-RDPEGFX 2.2.2.1).
type Header struct {
	CmdID  uint16
	Flags  uint16
	PDULen uint32
}

// NextPDU splits the next MS-RDPEGFX PDU from stream without allocating.
// Both payload and rest alias stream.
func NextPDU(stream []byte) (hdr Header, payload []byte, rest []byte, err error) {
	if len(stream) < HeaderSize {
		return Header{}, nil, nil, ErrShortHeader
	}
	le := binary.LittleEndian
	hdr = Header{
		CmdID:  le.Uint16(stream[0:2]),
		Flags:  le.Uint16(stream[2:4]),
		PDULen: le.Uint32(stream[4:8]),
	}
	if hdr.PDULen < HeaderSize {
		return Header{}, nil, nil, fmt.Errorf("%w: %d", ErrInvalidPDULen, hdr.PDULen)
	}
	if uint64(hdr.PDULen) > uint64(len(stream)) {
		return Header{}, nil, nil, fmt.Errorf("%w: need %d bytes, have %d", ErrTruncatedPDU, hdr.PDULen, len(stream))
	}
	return hdr, stream[HeaderSize:hdr.PDULen], stream[hdr.PDULen:], nil
}

// Rect represents RDPGFX_RECT16 (MS-RDPEGFX 2.2.1.2).
type Rect struct {
	Left   uint16
	Top    uint16
	Right  uint16
	Bottom uint16
}

// Point represents RDPGFX_POINT16 (MS-RDPEGFX 2.2.1.1).
type Point struct {
	X uint16
	Y uint16
}

// Color32 represents RDPGFX_COLOR32 (MS-RDPEGFX 2.2.1.4).
type Color32 struct {
	B  uint8
	G  uint8
	R  uint8
	XA uint8
}

// QuantQuality represents RDPGFX_AVC420_QUANT_QUALITY (MS-RDPEGFX 2.2.4.4.1).
type QuantQuality struct {
	Quant   uint8
	Quality uint8
}

// MonitorDef represents MONITOR_DEF (MS-RDPBCGR 2.2.1.3.6.1) used in ResetGraphics.
type MonitorDef struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
	Flags  uint32
}

// CapSet represents RDPGFX_CAPSET (MS-RDPEGFX 2.2.2.1).
type CapSet struct {
	Version uint32
	Data    []byte
}

// NewCapSet constructs a CapSet with a 4-byte little-endian flags payload.
func NewCapSet(version, flags uint32) CapSet {
	var data [4]byte
	binary.LittleEndian.PutUint32(data[:], flags)
	return CapSet{Version: version, Data: data[:]}
}

// Flags decodes a 4-byte little-endian flags field from Data when present.
func (c CapSet) Flags() (uint32, bool) {
	if len(c.Data) < 4 {
		return 0, false
	}
	return binary.LittleEndian.Uint32(c.Data[:4]), true
}

func appendHeader(dst []byte, cmdID, flags uint16, pduLen uint32) []byte {
	le := binary.LittleEndian
	dst = le.AppendUint16(dst, cmdID)
	dst = le.AppendUint16(dst, flags)
	return le.AppendUint32(dst, pduLen)
}

// AppendCapsAdvertise appends an RDPGFX_CAPS_ADVERTISE_PDU (MS-RDPEGFX 2.2.2.18) to dst.
func AppendCapsAdvertise(dst []byte, caps []CapSet) []byte {
	bodyLen := 2
	for _, c := range caps {
		bodyLen += 8 + len(c.Data)
	}
	le := binary.LittleEndian
	dst = appendHeader(dst, CmdCapsAdvertise, 0, uint32(HeaderSize+bodyLen)) // #nosec G115
	dst = le.AppendUint16(dst, uint16(len(caps)))                            // #nosec G115
	for _, c := range caps {
		dst = le.AppendUint32(dst, c.Version)
		dst = le.AppendUint32(dst, uint32(len(c.Data))) // #nosec G115
		dst = append(dst, c.Data...)
	}
	return dst
}

// BuildCapsAdvertise encodes an RDPGFX_CAPS_ADVERTISE_PDU.
func BuildCapsAdvertise(caps []CapSet) []byte {
	size := HeaderSize + 2
	for _, c := range caps {
		size += 8 + len(c.Data)
	}
	return AppendCapsAdvertise(make([]byte, 0, size), caps)
}

// AppendFrameAcknowledge appends an RDPGFX_FRAME_ACKNOWLEDGE_PDU (MS-RDPEGFX 2.2.2.13) to dst.
func AppendFrameAcknowledge(dst []byte, queueDepth, frameID, totalFramesDecoded uint32) []byte {
	le := binary.LittleEndian
	dst = appendHeader(dst, CmdFrameAcknowledge, 0, HeaderSize+12)
	dst = le.AppendUint32(dst, queueDepth)
	dst = le.AppendUint32(dst, frameID)
	return le.AppendUint32(dst, totalFramesDecoded)
}

// BuildFrameAcknowledge encodes an RDPGFX_FRAME_ACKNOWLEDGE_PDU.
func BuildFrameAcknowledge(queueDepth, frameID, totalFramesDecoded uint32) []byte {
	return AppendFrameAcknowledge(make([]byte, 0, HeaderSize+12), queueDepth, frameID, totalFramesDecoded)
}

// BuildCacheImportReply encodes an RDPGFX_CACHE_IMPORT_REPLY_PDU (MS-RDPEGFX 2.2.2.17).
func BuildCacheImportReply(entries []uint16) []byte {
	le := binary.LittleEndian
	total := HeaderSize + 2 + len(entries)*2
	out := make([]byte, 0, total)
	out = appendHeader(out, CmdCacheImportReply, 0, uint32(total)) // #nosec G115
	out = le.AppendUint16(out, uint16(len(entries)))               // #nosec G115
	for _, slot := range entries {
		out = le.AppendUint16(out, slot)
	}
	return out
}

func readRect(b []byte) Rect {
	le := binary.LittleEndian
	return Rect{
		Left:   le.Uint16(b[0:2]),
		Top:    le.Uint16(b[2:4]),
		Right:  le.Uint16(b[4:6]),
		Bottom: le.Uint16(b[6:8]),
	}
}

func readPoint(b []byte) Point {
	le := binary.LittleEndian
	return Point{
		X: le.Uint16(b[0:2]),
		Y: le.Uint16(b[2:4]),
	}
}

// ParseCapsConfirm parses an RDPGFX_CAPS_CONFIRM_PDU payload (MS-RDPEGFX 2.2.2.19).
// The returned Data slice aliases payload.
func ParseCapsConfirm(payload []byte) (CapSet, error) {
	if len(payload) < 8 {
		return CapSet{}, fmt.Errorf("rdpegfx: caps confirm too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	version := le.Uint32(payload[0:4])
	dataLen := le.Uint32(payload[4:8])
	if uint64(dataLen) > uint64(len(payload)-8) {
		return CapSet{}, fmt.Errorf("rdpegfx: caps confirm data length %d exceeds %d bytes", dataLen, len(payload)-8)
	}
	return CapSet{
		Version: version,
		Data:    payload[8 : 8+dataLen],
	}, nil
}

// ResetGraphicsPDU represents RDPGFX_RESET_GRAPHICS_PDU (MS-RDPEGFX 2.2.2.14).
type ResetGraphicsPDU struct {
	Width    uint32
	Height   uint32
	Monitors []MonitorDef
}

// ParseResetGraphics parses an RDPGFX_RESET_GRAPHICS_PDU payload.
// Trailing protocol padding bytes are ignored.
func ParseResetGraphics(payload []byte) (ResetGraphicsPDU, error) {
	if len(payload) < 12 {
		return ResetGraphicsPDU{}, fmt.Errorf("rdpegfx: reset graphics too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	width := le.Uint32(payload[0:4])
	height := le.Uint32(payload[4:8])
	count := le.Uint32(payload[8:12])
	rem := payload[12:]
	if uint64(count) > uint64(len(rem))/20 {
		return ResetGraphicsPDU{}, fmt.Errorf("rdpegfx: reset graphics monitor count %d exceeds %d bytes", count, len(rem))
	}
	var monitors []MonitorDef
	if count > 0 {
		monitors = make([]MonitorDef, count)
		for i := range monitors {
			off := i * 20
			monitors[i] = MonitorDef{
				Left:   int32(le.Uint32(rem[off : off+4])),     // #nosec G115
				Top:    int32(le.Uint32(rem[off+4 : off+8])),   // #nosec G115
				Right:  int32(le.Uint32(rem[off+8 : off+12])),  // #nosec G115
				Bottom: int32(le.Uint32(rem[off+12 : off+16])), // #nosec G115
				Flags:  le.Uint32(rem[off+16 : off+20]),
			}
		}
	}
	return ResetGraphicsPDU{Width: width, Height: height, Monitors: monitors}, nil
}

// CreateSurfacePDU represents RDPGFX_CREATE_SURFACE_PDU (MS-RDPEGFX 2.2.2.9).
type CreateSurfacePDU struct {
	SurfaceID   uint16
	Width       uint16
	Height      uint16
	PixelFormat uint8
}

// ParseCreateSurface parses an RDPGFX_CREATE_SURFACE_PDU payload.
func ParseCreateSurface(payload []byte) (CreateSurfacePDU, error) {
	if len(payload) < 7 {
		return CreateSurfacePDU{}, fmt.Errorf("rdpegfx: create surface too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	return CreateSurfacePDU{
		SurfaceID:   le.Uint16(payload[0:2]),
		Width:       le.Uint16(payload[2:4]),
		Height:      le.Uint16(payload[4:6]),
		PixelFormat: payload[6],
	}, nil
}

// DeleteSurfacePDU represents RDPGFX_DELETE_SURFACE_PDU (MS-RDPEGFX 2.2.2.10).
type DeleteSurfacePDU struct {
	SurfaceID uint16
}

// ParseDeleteSurface parses an RDPGFX_DELETE_SURFACE_PDU payload.
func ParseDeleteSurface(payload []byte) (DeleteSurfacePDU, error) {
	if len(payload) < 2 {
		return DeleteSurfacePDU{}, fmt.Errorf("rdpegfx: delete surface too short: %d bytes", len(payload))
	}
	return DeleteSurfacePDU{SurfaceID: binary.LittleEndian.Uint16(payload[0:2])}, nil
}

// MapSurfaceToOutputPDU represents RDPGFX_MAP_SURFACE_TO_OUTPUT_PDU (MS-RDPEGFX 2.2.2.15).
type MapSurfaceToOutputPDU struct {
	SurfaceID     uint16
	Reserved      uint16
	OutputOriginX uint32
	OutputOriginY uint32
}

// ParseMapSurfaceToOutput parses an RDPGFX_MAP_SURFACE_TO_OUTPUT_PDU payload.
func ParseMapSurfaceToOutput(payload []byte) (MapSurfaceToOutputPDU, error) {
	if len(payload) < 12 {
		return MapSurfaceToOutputPDU{}, fmt.Errorf("rdpegfx: map surface to output too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	return MapSurfaceToOutputPDU{
		SurfaceID:     le.Uint16(payload[0:2]),
		Reserved:      le.Uint16(payload[2:4]),
		OutputOriginX: le.Uint32(payload[4:8]),
		OutputOriginY: le.Uint32(payload[8:12]),
	}, nil
}

// MapSurfaceToScaledOutputPDU represents RDPGFX_MAP_SURFACE_TO_SCALED_OUTPUT_PDU (MS-RDPEGFX 2.2.2.21).
type MapSurfaceToScaledOutputPDU struct {
	SurfaceID     uint16
	Reserved      uint16
	OutputOriginX uint32
	OutputOriginY uint32
	TargetWidth   uint32
	TargetHeight  uint32
}

// ParseMapSurfaceToScaledOutput parses an RDPGFX_MAP_SURFACE_TO_SCALED_OUTPUT_PDU payload.
func ParseMapSurfaceToScaledOutput(payload []byte) (MapSurfaceToScaledOutputPDU, error) {
	if len(payload) < 20 {
		return MapSurfaceToScaledOutputPDU{}, fmt.Errorf("rdpegfx: map surface to scaled output too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	return MapSurfaceToScaledOutputPDU{
		SurfaceID:     le.Uint16(payload[0:2]),
		Reserved:      le.Uint16(payload[2:4]),
		OutputOriginX: le.Uint32(payload[4:8]),
		OutputOriginY: le.Uint32(payload[8:12]),
		TargetWidth:   le.Uint32(payload[12:16]),
		TargetHeight:  le.Uint32(payload[16:20]),
	}, nil
}

// StartFramePDU represents RDPGFX_START_FRAME_PDU (MS-RDPEGFX 2.2.2.11).
type StartFramePDU struct {
	Timestamp uint32
	FrameID   uint32
}

// ParseStartFrame parses an RDPGFX_START_FRAME_PDU payload.
func ParseStartFrame(payload []byte) (StartFramePDU, error) {
	if len(payload) < 8 {
		return StartFramePDU{}, fmt.Errorf("rdpegfx: start frame too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	return StartFramePDU{
		Timestamp: le.Uint32(payload[0:4]),
		FrameID:   le.Uint32(payload[4:8]),
	}, nil
}

// EndFramePDU represents RDPGFX_END_FRAME_PDU (MS-RDPEGFX 2.2.2.12).
type EndFramePDU struct {
	FrameID uint32
}

// ParseEndFrame parses an RDPGFX_END_FRAME_PDU payload.
func ParseEndFrame(payload []byte) (EndFramePDU, error) {
	if len(payload) < 4 {
		return EndFramePDU{}, fmt.Errorf("rdpegfx: end frame too short: %d bytes", len(payload))
	}
	return EndFramePDU{FrameID: binary.LittleEndian.Uint32(payload[0:4])}, nil
}

// SolidFillPDU represents RDPGFX_SOLIDFILL_PDU (MS-RDPEGFX 2.2.2.4).
type SolidFillPDU struct {
	SurfaceID uint16
	FillPixel Color32
	FillRects []Rect
}

// ParseSolidFill parses an RDPGFX_SOLIDFILL_PDU payload.
func ParseSolidFill(payload []byte) (SolidFillPDU, error) {
	if len(payload) < 8 {
		return SolidFillPDU{}, fmt.Errorf("rdpegfx: solid fill too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	surfaceID := le.Uint16(payload[0:2])
	pixel := Color32{B: payload[2], G: payload[3], R: payload[4], XA: payload[5]}
	count := int(le.Uint16(payload[6:8]))
	rem := payload[8:]
	if count > len(rem)/8 {
		return SolidFillPDU{}, fmt.Errorf("rdpegfx: solid fill rect count %d exceeds %d bytes", count, len(rem))
	}
	var rects []Rect
	if count > 0 {
		rects = make([]Rect, count)
		for i := range rects {
			rects[i] = readRect(rem[i*8 : i*8+8])
		}
	}
	return SolidFillPDU{SurfaceID: surfaceID, FillPixel: pixel, FillRects: rects}, nil
}

// SurfaceToSurfacePDU represents RDPGFX_SURFACE_TO_SURFACE_PDU (MS-RDPEGFX 2.2.2.5).
type SurfaceToSurfacePDU struct {
	SurfaceIDSrc  uint16
	SurfaceIDDest uint16
	RectSrc       Rect
	DestPts       []Point
}

// ParseSurfaceToSurface parses an RDPGFX_SURFACE_TO_SURFACE_PDU payload.
func ParseSurfaceToSurface(payload []byte) (SurfaceToSurfacePDU, error) {
	if len(payload) < 14 {
		return SurfaceToSurfacePDU{}, fmt.Errorf("rdpegfx: surface to surface too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	count := int(le.Uint16(payload[12:14]))
	rem := payload[14:]
	if count > len(rem)/4 {
		return SurfaceToSurfacePDU{}, fmt.Errorf("rdpegfx: surface to surface point count %d exceeds %d bytes", count, len(rem))
	}
	var pts []Point
	if count > 0 {
		pts = make([]Point, count)
		for i := range pts {
			pts[i] = readPoint(rem[i*4 : i*4+4])
		}
	}
	return SurfaceToSurfacePDU{
		SurfaceIDSrc:  le.Uint16(payload[0:2]),
		SurfaceIDDest: le.Uint16(payload[2:4]),
		RectSrc:       readRect(payload[4:12]),
		DestPts:       pts,
	}, nil
}

// SurfaceToCachePDU represents RDPGFX_SURFACE_TO_CACHE_PDU (MS-RDPEGFX 2.2.2.6).
type SurfaceToCachePDU struct {
	SurfaceID uint16
	CacheKey  uint64
	CacheSlot uint16
	RectSrc   Rect
}

// ParseSurfaceToCache parses an RDPGFX_SURFACE_TO_CACHE_PDU payload.
func ParseSurfaceToCache(payload []byte) (SurfaceToCachePDU, error) {
	if len(payload) < 20 {
		return SurfaceToCachePDU{}, fmt.Errorf("rdpegfx: surface to cache too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	return SurfaceToCachePDU{
		SurfaceID: le.Uint16(payload[0:2]),
		CacheKey:  le.Uint64(payload[2:10]),
		CacheSlot: le.Uint16(payload[10:12]),
		RectSrc:   readRect(payload[12:20]),
	}, nil
}

// CacheToSurfacePDU represents RDPGFX_CACHE_TO_SURFACE_PDU (MS-RDPEGFX 2.2.2.7).
type CacheToSurfacePDU struct {
	CacheSlot uint16
	SurfaceID uint16
	DestPts   []Point
}

// ParseCacheToSurface parses an RDPGFX_CACHE_TO_SURFACE_PDU payload.
func ParseCacheToSurface(payload []byte) (CacheToSurfacePDU, error) {
	if len(payload) < 6 {
		return CacheToSurfacePDU{}, fmt.Errorf("rdpegfx: cache to surface too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	count := int(le.Uint16(payload[4:6]))
	rem := payload[6:]
	if count > len(rem)/4 {
		return CacheToSurfacePDU{}, fmt.Errorf("rdpegfx: cache to surface point count %d exceeds %d bytes", count, len(rem))
	}
	var pts []Point
	if count > 0 {
		pts = make([]Point, count)
		for i := range pts {
			pts[i] = readPoint(rem[i*4 : i*4+4])
		}
	}
	return CacheToSurfacePDU{
		CacheSlot: le.Uint16(payload[0:2]),
		SurfaceID: le.Uint16(payload[2:4]),
		DestPts:   pts,
	}, nil
}

// EvictCacheEntryPDU represents RDPGFX_EVICT_CACHE_ENTRY_PDU (MS-RDPEGFX 2.2.2.8).
type EvictCacheEntryPDU struct {
	CacheSlot uint16
}

// ParseEvictCacheEntry parses an RDPGFX_EVICT_CACHE_ENTRY_PDU payload.
func ParseEvictCacheEntry(payload []byte) (EvictCacheEntryPDU, error) {
	if len(payload) < 2 {
		return EvictCacheEntryPDU{}, fmt.Errorf("rdpegfx: evict cache entry too short: %d bytes", len(payload))
	}
	return EvictCacheEntryPDU{CacheSlot: binary.LittleEndian.Uint16(payload[0:2])}, nil
}

// DeleteEncodingContextPDU represents RDPGFX_DELETE_ENCODING_CONTEXT_PDU (MS-RDPEGFX 2.2.2.3).
type DeleteEncodingContextPDU struct {
	SurfaceID      uint16
	CodecContextID uint32
}

// ParseDeleteEncodingContext parses an RDPGFX_DELETE_ENCODING_CONTEXT_PDU payload.
func ParseDeleteEncodingContext(payload []byte) (DeleteEncodingContextPDU, error) {
	if len(payload) < 6 {
		return DeleteEncodingContextPDU{}, fmt.Errorf("rdpegfx: delete encoding context too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	return DeleteEncodingContextPDU{
		SurfaceID:      le.Uint16(payload[0:2]),
		CodecContextID: le.Uint32(payload[2:6]),
	}, nil
}

// WireToSurface1PDU represents RDPGFX_WIRE_TO_SURFACE_PDU_1 (MS-RDPEGFX 2.2.2.1).
type WireToSurface1PDU struct {
	SurfaceID   uint16
	CodecID     uint16
	PixelFormat uint8
	DestRect    Rect
	BitmapData  []byte
}

// ParseWireToSurface1 parses an RDPGFX_WIRE_TO_SURFACE_PDU_1 payload.
// BitmapData aliases payload without copying.
func ParseWireToSurface1(payload []byte) (WireToSurface1PDU, error) {
	if len(payload) < 17 {
		return WireToSurface1PDU{}, fmt.Errorf("rdpegfx: wire to surface 1 too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	dataLen := le.Uint32(payload[13:17])
	if uint64(dataLen) > uint64(len(payload)-17) {
		return WireToSurface1PDU{}, fmt.Errorf("rdpegfx: wire to surface 1 bitmap length %d exceeds %d bytes", dataLen, len(payload)-17)
	}
	return WireToSurface1PDU{
		SurfaceID:   le.Uint16(payload[0:2]),
		CodecID:     le.Uint16(payload[2:4]),
		PixelFormat: payload[4],
		DestRect:    readRect(payload[5:13]),
		BitmapData:  payload[17 : 17+dataLen],
	}, nil
}

// WireToSurface2PDU represents RDPGFX_WIRE_TO_SURFACE_PDU_2 (MS-RDPEGFX 2.2.2.2).
type WireToSurface2PDU struct {
	SurfaceID      uint16
	CodecID        uint16
	CodecContextID uint32
	PixelFormat    uint8
	BitmapData     []byte
}

// ParseWireToSurface2 parses an RDPGFX_WIRE_TO_SURFACE_PDU_2 payload.
// BitmapData aliases payload without copying.
func ParseWireToSurface2(payload []byte) (WireToSurface2PDU, error) {
	if len(payload) < 13 {
		return WireToSurface2PDU{}, fmt.Errorf("rdpegfx: wire to surface 2 too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	dataLen := le.Uint32(payload[9:13])
	if uint64(dataLen) > uint64(len(payload)-13) {
		return WireToSurface2PDU{}, fmt.Errorf("rdpegfx: wire to surface 2 bitmap length %d exceeds %d bytes", dataLen, len(payload)-13)
	}
	return WireToSurface2PDU{
		SurfaceID:      le.Uint16(payload[0:2]),
		CodecID:        le.Uint16(payload[2:4]),
		CodecContextID: le.Uint32(payload[4:8]),
		PixelFormat:    payload[8],
		BitmapData:     payload[13 : 13+dataLen],
	}, nil
}
