package pdu

import (
	"encoding/binary"
	"io"
)

// BitmapCapabilitySet advertises bitmap-related capabilities as defined in MS-RDPBCGR section 2.2.7.1.2.
type BitmapCapabilitySet struct {
	PreferredBitsPerPixel uint16
	Receive1BitPerPixel   uint16
	Receive4BitsPerPixel  uint16
	Receive8BitsPerPixel  uint16
	DesktopWidth          uint16
	DesktopHeight         uint16
	DesktopResizeFlag     uint16
	DrawingFlags          uint8
}

// BitmapCapabilitySet drawing flags (MS-RDPBCGR 2.2.7.1.2).
const (
	DrawAllowDynamicColorFidelity uint8 = 0x02
	DrawAllowColorSubsampling     uint8 = 0x04
	DrawAllowSkipAlpha            uint8 = 0x08
)

// NewBitmapCapabilitySet creates a BitmapCapabilitySet with the specified desktop dimensions.
func NewBitmapCapabilitySet(desktopWidth, desktopHeight uint16) CapabilitySet {
	return CapabilitySet{
		CapabilitySetType: CapabilitySetTypeBitmap,
		BitmapCapabilitySet: &BitmapCapabilitySet{
			PreferredBitsPerPixel: 0x0020, // HIGH_COLOR_32BPP (32-bit color support)
			Receive1BitPerPixel:   0x0001,
			Receive4BitsPerPixel:  0x0001,
			Receive8BitsPerPixel:  0x0001,
			DesktopWidth:          desktopWidth,
			DesktopHeight:         desktopHeight,
			DesktopResizeFlag:     0x0001, // Support dynamic resizing
			DrawingFlags:          DrawAllowDynamicColorFidelity | DrawAllowSkipAlpha,
		},
	}
}

// Serialize encodes the BitmapCapabilitySet to wire format.
func (s *BitmapCapabilitySet) Serialize() []byte {
	var out [24]byte
	le := binary.LittleEndian
	le.PutUint16(out[0:2], s.PreferredBitsPerPixel)
	le.PutUint16(out[2:4], s.Receive1BitPerPixel)
	le.PutUint16(out[4:6], s.Receive4BitsPerPixel)
	le.PutUint16(out[6:8], s.Receive8BitsPerPixel)
	le.PutUint16(out[8:10], s.DesktopWidth)
	le.PutUint16(out[10:12], s.DesktopHeight)
	le.PutUint16(out[14:16], s.DesktopResizeFlag)
	le.PutUint16(out[16:18], 0x0001) // bitmapCompressionFlag
	out[19] = s.DrawingFlags
	le.PutUint16(out[20:22], 0x0001) // multipleRectangleSupport
	return out[:]
}

// Deserialize decodes the BitmapCapabilitySet from wire format.
func (s *BitmapCapabilitySet) Deserialize(wire io.Reader) error {
	var b [24]byte
	if _, err := io.ReadFull(wire, b[:]); err != nil {
		return err
	}
	le := binary.LittleEndian
	s.PreferredBitsPerPixel = le.Uint16(b[0:2])
	s.Receive1BitPerPixel = le.Uint16(b[2:4])
	s.Receive4BitsPerPixel = le.Uint16(b[4:6])
	s.Receive8BitsPerPixel = le.Uint16(b[6:8])
	s.DesktopWidth = le.Uint16(b[8:10])
	s.DesktopHeight = le.Uint16(b[10:12])
	s.DesktopResizeFlag = le.Uint16(b[14:16])
	s.DrawingFlags = b[19]
	return nil
}
