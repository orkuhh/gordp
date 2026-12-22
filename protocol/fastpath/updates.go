package fastpath

import (
	"encoding/binary"
	"fmt"
)

// UpdateCode identifies the type of a Fast-Path update (MS-RDPBCGR 2.2.9.1.2.1).
type UpdateCode uint8

const (
	// UpdateOrders represents FASTPATH_UPDATETYPE_ORDERS.
	UpdateOrders UpdateCode = 0x0
	// UpdateBitmap represents FASTPATH_UPDATETYPE_BITMAP.
	UpdateBitmap UpdateCode = 0x1
	// UpdatePalette represents FASTPATH_UPDATETYPE_PALETTE.
	UpdatePalette UpdateCode = 0x2
	// UpdateSynchronize represents FASTPATH_UPDATETYPE_SYNCHRONIZE.
	UpdateSynchronize UpdateCode = 0x3
	// UpdateSurfaceCommands represents FASTPATH_UPDATETYPE_SURFCMDS.
	UpdateSurfaceCommands UpdateCode = 0x4
	// UpdatePtrNull represents FASTPATH_UPDATETYPE_PTR_NULL.
	UpdatePtrNull UpdateCode = 0x5
	// UpdatePtrDefault represents FASTPATH_UPDATETYPE_PTR_DEFAULT.
	UpdatePtrDefault UpdateCode = 0x6
	// UpdatePtrPosition represents FASTPATH_UPDATETYPE_PTR_POSITION.
	UpdatePtrPosition UpdateCode = 0x8
	// UpdatePtrColor represents FASTPATH_UPDATETYPE_COLOR.
	UpdatePtrColor UpdateCode = 0x9
	// UpdatePtrCached represents FASTPATH_UPDATETYPE_CACHED.
	UpdatePtrCached UpdateCode = 0xA
	// UpdatePtrNew represents FASTPATH_UPDATETYPE_POINTER.
	UpdatePtrNew UpdateCode = 0xB
	// UpdatePtrLarge represents FASTPATH_UPDATETYPE_LARGE_POINTER.
	UpdatePtrLarge UpdateCode = 0xC
)

// Fast-Path update fragmentation values (MS-RDPBCGR 2.2.9.1.2.1).
const (
	FragmentSingle uint8 = 0x0
	FragmentLast   uint8 = 0x1
	FragmentFirst  uint8 = 0x2
	FragmentNext   uint8 = 0x3
)

// CompressionUsed corresponds to FASTPATH_OUTPUT_COMPRESSION_USED (MS-RDPBCGR 2.2.9.1.2.1).
const CompressionUsed uint8 = 0x2

// Bitmap data flags (MS-RDPBCGR 2.2.9.1.1.3.1.2.2).
const (
	BitmapFlagCompressed       uint16 = 0x0001
	BitmapFlagNoCompressionHdr uint16 = 0x0400
)

const updateTypeBitmap uint16 = 0x0001

// UpdateHeader holds the decoded header fields of a TS_FP_UPDATE structure.
type UpdateHeader struct {
	Code             UpdateCode
	Fragmentation    uint8
	Compression      uint8
	CompressionFlags uint8
}

// NextUpdate reads one TS_FP_UPDATE from stream without allocating.
// Both payload and rest alias stream.
func NextUpdate(stream []byte) (hdr UpdateHeader, payload []byte, rest []byte, err error) {
	if len(stream) < 3 {
		return UpdateHeader{}, nil, nil, fmt.Errorf("fastpath: update too short: %d bytes", len(stream))
	}
	b := stream[0]
	hdr = UpdateHeader{
		Code:          UpdateCode(b & 0x0F),
		Fragmentation: (b >> 4) & 0x03,
		Compression:   (b >> 6) & 0x03,
	}
	off := 1
	if hdr.Compression&CompressionUsed != 0 {
		if len(stream) < 4 {
			return UpdateHeader{}, nil, nil, fmt.Errorf("fastpath: compressed update too short: %d bytes", len(stream))
		}
		hdr.CompressionFlags = stream[1]
		off = 2
	}
	size := int(binary.LittleEndian.Uint16(stream[off : off+2]))
	off += 2
	if off+size > len(stream) {
		return UpdateHeader{}, nil, nil, fmt.Errorf("fastpath: update size %d exceeds remaining %d bytes", size, len(stream)-off)
	}
	return hdr, stream[off : off+size], stream[off+size:], nil
}

// BitmapRect represents a single TS_BITMAP_DATA rectangle (MS-RDPBCGR 2.2.9.1.1.3.1.2.2).
type BitmapRect struct {
	DestLeft     uint16
	DestTop      uint16
	DestRight    uint16
	DestBottom   uint16
	Width        uint16
	Height       uint16
	BitsPerPixel uint16
	Flags        uint16
	Data         []byte
}

// ParseBitmapUpdate parses a TS_UPDATE_BITMAP_DATA payload (MS-RDPBCGR 2.2.9.1.2.1.2).
// Each BitmapRect.Data slice aliases payload without copying.
func ParseBitmapUpdate(payload []byte) ([]BitmapRect, error) {
	if len(payload) < 4 {
		return nil, fmt.Errorf("fastpath: bitmap update too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	updateType := le.Uint16(payload[0:2])
	if updateType != updateTypeBitmap {
		return nil, fmt.Errorf("fastpath: unexpected bitmap updateType 0x%04x", updateType)
	}
	count := int(le.Uint16(payload[2:4]))
	off := 4
	if count > (len(payload)-off)/18 {
		return nil, fmt.Errorf("fastpath: bitmap rectangle count %d exceeds %d bytes", count, len(payload)-off)
	}
	rects := make([]BitmapRect, 0, count)
	for i := range count {
		if off+18 > len(payload) {
			return nil, fmt.Errorf("fastpath: bitmap rectangle %d header truncated", i)
		}
		bmpLen := int(le.Uint16(payload[off+16 : off+18]))
		if off+18+bmpLen > len(payload) {
			return nil, fmt.Errorf("fastpath: bitmap rectangle %d data length %d exceeds remaining %d bytes", i, bmpLen, len(payload)-off-18)
		}
		rects = append(rects, BitmapRect{
			DestLeft:     le.Uint16(payload[off : off+2]),
			DestTop:      le.Uint16(payload[off+2 : off+4]),
			DestRight:    le.Uint16(payload[off+4 : off+6]),
			DestBottom:   le.Uint16(payload[off+6 : off+8]),
			Width:        le.Uint16(payload[off+8 : off+10]),
			Height:       le.Uint16(payload[off+10 : off+12]),
			BitsPerPixel: le.Uint16(payload[off+12 : off+14]),
			Flags:        le.Uint16(payload[off+14 : off+16]),
			Data:         payload[off+18 : off+18+bmpLen],
		})
		off += 18 + bmpLen
	}
	return rects, nil
}

// PointerPosition represents TS_POINTERPOSATTRIBUTE (MS-RDPBCGR 2.2.9.1.2.1.6).
type PointerPosition struct {
	X uint16
	Y uint16
}

// ParsePointerPosition parses a Fast-Path pointer position update payload.
func ParsePointerPosition(payload []byte) (PointerPosition, error) {
	if len(payload) < 4 {
		return PointerPosition{}, fmt.Errorf("fastpath: pointer position too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	return PointerPosition{
		X: le.Uint16(payload[0:2]),
		Y: le.Uint16(payload[2:4]),
	}, nil
}

// ColorPointer represents TS_COLORPOINTERATTRIBUTE (MS-RDPBCGR 2.2.9.1.2.1.7 / 2.2.9.1.1.4.4).
type ColorPointer struct {
	CacheIndex uint16
	HotSpotX   uint16
	HotSpotY   uint16
	Width      uint16
	Height     uint16
	AndMask    []byte
	XorMask    []byte
}

// ParseColorPointer parses a TS_COLORPOINTERATTRIBUTE payload.
// XorMask and AndMask alias payload without copying.
func ParseColorPointer(payload []byte) (ColorPointer, error) {
	if len(payload) < 14 {
		return ColorPointer{}, fmt.Errorf("fastpath: color pointer too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	lenAnd := uint64(le.Uint16(payload[10:12]))
	lenXor := uint64(le.Uint16(payload[12:14]))
	if 14+lenXor+lenAnd > uint64(len(payload)) {
		return ColorPointer{}, fmt.Errorf("fastpath: color pointer masks (%d+%d) exceed %d bytes", lenXor, lenAnd, len(payload)-14)
	}
	xorEnd := 14 + int(lenXor)
	return ColorPointer{
		CacheIndex: le.Uint16(payload[0:2]),
		HotSpotX:   le.Uint16(payload[2:4]),
		HotSpotY:   le.Uint16(payload[4:6]),
		Width:      le.Uint16(payload[6:8]),
		Height:     le.Uint16(payload[8:10]),
		XorMask:    payload[14:xorEnd],
		AndMask:    payload[xorEnd : xorEnd+int(lenAnd)],
	}, nil
}

// NewPointer represents TS_POINTERATTRIBUTE (MS-RDPBCGR 2.2.9.1.2.1.8 / 2.2.9.1.1.4.5).
type NewPointer struct {
	XorBpp uint16
	Color  ColorPointer
}

// ParseNewPointer parses a TS_POINTERATTRIBUTE payload.
func ParseNewPointer(payload []byte) (NewPointer, error) {
	if len(payload) < 16 {
		return NewPointer{}, fmt.Errorf("fastpath: new pointer too short: %d bytes", len(payload))
	}
	color, err := ParseColorPointer(payload[2:])
	if err != nil {
		return NewPointer{}, err
	}
	return NewPointer{
		XorBpp: binary.LittleEndian.Uint16(payload[0:2]),
		Color:  color,
	}, nil
}

// LargePointer represents TS_FP_LARGEPOINTERATTRIBUTE (MS-RDPBCGR 2.2.9.1.2.1.10).
type LargePointer struct {
	XorBpp     uint16
	CacheIndex uint16
	HotSpotX   uint16
	HotSpotY   uint16
	Width      uint16
	Height     uint16
	AndMask    []byte
	XorMask    []byte
}

// ParseLargePointer parses a TS_FP_LARGEPOINTERATTRIBUTE payload.
// XorMask and AndMask alias payload without copying.
func ParseLargePointer(payload []byte) (LargePointer, error) {
	if len(payload) < 20 {
		return LargePointer{}, fmt.Errorf("fastpath: large pointer too short: %d bytes", len(payload))
	}
	le := binary.LittleEndian
	lenAnd := uint64(le.Uint32(payload[12:16]))
	lenXor := uint64(le.Uint32(payload[16:20]))
	if 20+lenXor+lenAnd > uint64(len(payload)) {
		return LargePointer{}, fmt.Errorf("fastpath: large pointer masks (%d+%d) exceed %d bytes", lenXor, lenAnd, len(payload)-20)
	}
	xorEnd := 20 + int(lenXor)
	return LargePointer{
		XorBpp:     le.Uint16(payload[0:2]),
		CacheIndex: le.Uint16(payload[2:4]),
		HotSpotX:   le.Uint16(payload[4:6]),
		HotSpotY:   le.Uint16(payload[6:8]),
		Width:      le.Uint16(payload[8:10]),
		Height:     le.Uint16(payload[10:12]),
		XorMask:    payload[20:xorEnd],
		AndMask:    payload[xorEnd : xorEnd+int(lenAnd)],
	}, nil
}

// ParseCachedPointer parses a TS_FP_CACHEDPOINTERATTRIBUTE payload (MS-RDPBCGR 2.2.9.1.2.1.9)
// and returns the cached cursor index.
func ParseCachedPointer(payload []byte) (uint16, error) {
	if len(payload) < 2 {
		return 0, fmt.Errorf("fastpath: cached pointer too short: %d bytes", len(payload))
	}
	return binary.LittleEndian.Uint16(payload[0:2]), nil
}
