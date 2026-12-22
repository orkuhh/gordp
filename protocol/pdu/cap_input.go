package pdu

import (
	"encoding/binary"
)

// InputCapabilitySet represents the Input Capability Set (MS-RDPBCGR 2.2.7.1.6).
type InputCapabilitySet struct {
	InputFlags          uint16
	KeyboardLayout      uint32
	KeyboardType        uint32
	KeyboardSubType     uint32
	KeyboardFunctionKey uint32
	ImeFileName         [64]byte
}

// NewInputCapabilitySet creates an Input Capability Set with default client values.
func NewInputCapabilitySet() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType: CapabilitySetTypeInput,
		InputCapabilitySet: &InputCapabilitySet{
			InputFlags:          0x0001 | 0x0004 | 0x0010 | 0x0020, // INPUT_FLAG_SCANCODES, INPUT_FLAG_MOUSEX, INPUT_FLAG_UNICODE, INPUT_FLAG_FASTPATH_INPUT2
			KeyboardLayout:      0x00000409,                        // US
			KeyboardType:        0x00000004,                        // IBM enhanced (101- or 102-key) keyboard
			KeyboardFunctionKey: 12,
		},
	}
}

// Serialize encodes the capability set to wire format.
func (s *InputCapabilitySet) Serialize() []byte {
	var out [84]byte
	le := binary.LittleEndian
	le.PutUint16(out[0:2], s.InputFlags)
	// out[2:4] padding (zeroed)
	le.PutUint32(out[4:8], s.KeyboardLayout)
	le.PutUint32(out[8:12], s.KeyboardType)
	le.PutUint32(out[12:16], s.KeyboardSubType)
	le.PutUint32(out[16:20], s.KeyboardFunctionKey)
	copy(out[20:84], s.ImeFileName[:])
	return out[:]
}
