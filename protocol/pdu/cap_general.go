package pdu

import (
	"bytes"
	"encoding/binary"
	"io"
)

// GeneralCapabilitySet represents the General Capability Set (MS-RDPBCGR 2.2.7.1.1).
type GeneralCapabilitySet struct {
	OSMajorType           uint16
	OSMinorType           uint16
	ExtraFlags            uint16
	RefreshRectSupport    uint8
	SuppressOutputSupport uint8
}

// NewGeneralCapabilitySet creates a General Capability Set with default client values.
func NewGeneralCapabilitySet() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType: CapabilitySetTypeGeneral,
		GeneralCapabilitySet: &GeneralCapabilitySet{
			OSMajorType:           0x000A,                                     // Windows 10+ platform
			OSMinorType:           0x0000,                                     // Latest version
			ExtraFlags:            0x0001 | 0x0004 | 0x0400, // FASTPATH_OUTPUT_SUPPORTED | LONG_CREDENTIALS_SUPPORTED | NO_BITMAP_COMPRESSION_HDR
			RefreshRectSupport:    1,                                          // We support Refresh Rect PDU
			SuppressOutputSupport: 1,                                          // We support Suppress Output PDU
		},
	}
}

// Serialize encodes the capability set to wire format.
func (s *GeneralCapabilitySet) Serialize() []byte {
	buf := new(bytes.Buffer)

	_ = binary.Write(buf, binary.LittleEndian, s.OSMajorType)
	_ = binary.Write(buf, binary.LittleEndian, s.OSMinorType)
	_ = binary.Write(buf, binary.LittleEndian, uint16(0x0200)) // protocolVersion
	_ = binary.Write(buf, binary.LittleEndian, uint16(0x0000)) // padding
	_ = binary.Write(buf, binary.LittleEndian, uint16(0x0000)) // compressionTypes
	_ = binary.Write(buf, binary.LittleEndian, s.ExtraFlags)
	_ = binary.Write(buf, binary.LittleEndian, uint16(0x0000)) // updateCapabilityFlag
	_ = binary.Write(buf, binary.LittleEndian, uint16(0x0000)) // remoteUnshareFlag
	_ = binary.Write(buf, binary.LittleEndian, uint16(0x0000)) // compressionLevel
	_ = binary.Write(buf, binary.LittleEndian, s.RefreshRectSupport)
	_ = binary.Write(buf, binary.LittleEndian, s.SuppressOutputSupport)

	return buf.Bytes()
}

// Deserialize decodes the GeneralCapabilitySet from wire format (20-byte body).
func (s *GeneralCapabilitySet) Deserialize(wire io.Reader) error {
	var b [20]byte
	if _, err := io.ReadFull(wire, b[:]); err != nil {
		return err
	}
	le := binary.LittleEndian
	s.OSMajorType = le.Uint16(b[0:2])
	s.OSMinorType = le.Uint16(b[2:4])
	s.ExtraFlags = le.Uint16(b[10:12])
	s.RefreshRectSupport = b[18]
	s.SuppressOutputSupport = b[19]
	return nil
}
