package pdu

import (
	"bytes"
	"encoding/binary"
)

// PointerCapabilitySet represents the Pointer Capability Set (MS-RDPBCGR 2.2.7.1.5).
type PointerCapabilitySet struct {
	ColorPointerFlag      uint16
	ColorPointerCacheSize uint16
	PointerCacheSize      uint16
}

// NewPointerCapabilitySet creates a Pointer Capability Set with default client values.
func NewPointerCapabilitySet() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType: CapabilitySetTypePointer,
		PointerCapabilitySet: &PointerCapabilitySet{
			ColorPointerFlag:      1, // advertise color cursor support
			ColorPointerCacheSize: 100,
			PointerCacheSize:      100,
		},
	}
}

// Serialize encodes the capability set to wire format.
func (s *PointerCapabilitySet) Serialize() []byte {
	buf := new(bytes.Buffer)

	_ = binary.Write(buf, binary.LittleEndian, s.ColorPointerFlag)
	_ = binary.Write(buf, binary.LittleEndian, s.ColorPointerCacheSize)
	_ = binary.Write(buf, binary.LittleEndian, s.PointerCacheSize)

	return buf.Bytes()
}

// LargePointerCapabilitySet advertises support for large cursors up to 384x384
// (MS-RDPBCGR 2.2.7.2.7), preventing Windows HiDPI hosts from compositing the
// cursor into the H.264 video stream on every mouse move.
type LargePointerCapabilitySet struct {
	LargePointerSupportFlags uint16
}

const (
	LargePointerFlag96x96   uint16 = 0x0001
	LargePointerFlag384x384 uint16 = 0x0002
)

// NewLargePointerCapabilitySet creates a Large Pointer Capability Set supporting
// both 96x96 and 384x384 cursors.
func NewLargePointerCapabilitySet() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType: CapabilitySetTypeLargePointer,
		LargePointerCapabilitySet: &LargePointerCapabilitySet{
			LargePointerSupportFlags: LargePointerFlag96x96 | LargePointerFlag384x384,
		},
	}
}

// Serialize encodes the LargePointerCapabilitySet to wire format.
func (s *LargePointerCapabilitySet) Serialize() []byte {
	var out [2]byte
	binary.LittleEndian.PutUint16(out[:], s.LargePointerSupportFlags)
	return out[:]
}
