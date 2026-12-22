package pdu

import (
	"encoding/binary"
)

// SoundCapabilitySet represents the Sound Capability Set (MS-RDPBCGR 2.2.7.1.11).
type SoundCapabilitySet struct {
	SoundFlags uint16
}

// NewSoundCapabilitySet creates a Sound Capability Set with default values.
func NewSoundCapabilitySet() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType:  CapabilitySetTypeSound,
		SoundCapabilitySet: &SoundCapabilitySet{},
	}
}

// Serialize encodes the capability set to wire format.
func (s *SoundCapabilitySet) Serialize() []byte {
	var out [4]byte
	binary.LittleEndian.PutUint16(out[0:2], s.SoundFlags)
	// out[2:4] padding (zeroed)
	return out[:]
}
