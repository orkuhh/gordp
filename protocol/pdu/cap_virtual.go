package pdu

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
)

// VirtualChannelCapabilitySet represents the TS_VIRTUALCHANNEL_CAPABILITYSET
// structure (MS-RDPBCGR 2.2.7.1.10).
type VirtualChannelCapabilitySet struct {
	Flags       uint32
	VCChunkSize uint32
}

// MaxVCChunkSize is the largest virtual channel chunk a client may take
// (MS-RDPBCGR 2.2.7.1.10).
const MaxVCChunkSize = 16256

// NewVirtualChannelCapabilitySet creates the client's virtual channel
// capability set. It takes chunks of up to MaxVCChunkSize: a server that
// honours it sends a graphics pipeline frame in a tenth of the PDUs that
// the default 1600-byte chunks take.
func NewVirtualChannelCapabilitySet() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType:           CapabilitySetTypeVirtualChannel,
		VirtualChannelCapabilitySet: &VirtualChannelCapabilitySet{VCChunkSize: MaxVCChunkSize},
	}
}

// Serialize encodes the capability set to wire format.
func (s *VirtualChannelCapabilitySet) Serialize() []byte {
	buf := new(bytes.Buffer)

	_ = binary.Write(buf, binary.LittleEndian, s.Flags)
	_ = binary.Write(buf, binary.LittleEndian, s.VCChunkSize)

	return buf.Bytes()
}

// Deserialize decodes the VirtualChannelCapabilitySet (4-byte flags plus
// optional 4-byte VCChunkSize per MS-RDPBCGR 2.2.7.1.10).
func (s *VirtualChannelCapabilitySet) Deserialize(wire io.Reader) error {
	var b [8]byte
	n, err := io.ReadFull(wire, b[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	if n < 4 {
		return io.ErrUnexpectedEOF
	}
	s.Flags = binary.LittleEndian.Uint32(b[0:4])
	if n >= 8 {
		s.VCChunkSize = binary.LittleEndian.Uint32(b[4:8])
	} else {
		s.VCChunkSize = 0
	}
	return nil
}
