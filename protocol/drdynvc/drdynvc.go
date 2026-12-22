// Package drdynvc implements the Dynamic Virtual Channel Protocol (MS-RDPEDYC).
// This protocol allows creation and management of dynamic virtual channels over RDP.
package drdynvc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Static channel name for DRDYNVC
const ChannelName = "drdynvc"

// Command IDs (MS-RDPEDYC 2.2.1)
const (
	CmdCreate     uint8 = 0x01 // DYNVC_CREATE_REQ / _RSP
	CmdDataFirst  uint8 = 0x02 // DYNVC_DATA_FIRST
	CmdData       uint8 = 0x03 // DYNVC_DATA
	CmdClose      uint8 = 0x04 // DYNVC_CLOSE
	CmdCapability uint8 = 0x05 // DYNVC_CAPS_VERSION
)

// Capability versions
const (
	CapsVersion1 uint16 = 0x0001
	CapsVersion2 uint16 = 0x0002
)

// Create response result codes. CreationStatus is an HRESULT
// (MS-RDPEDYC 2.2.2.2): only a negative value refuses the channel, so a
// small positive code such as 3 opens it as success does.
const (
	CreateResultOK              uint32 = 0x00000000
	CreateResultDenied          uint32 = 0x80070005 // E_ACCESSDENIED
	CreateResultNoMemory        uint32 = 0x8007000E // E_OUTOFMEMORY
	CreateResultNoListener      uint32 = 0xC0000001 // STATUS_UNSUCCESSFUL, as FreeRDP refuses
	CreateResultChannelNotFound uint32 = 0x80070490
)

// Header represents the common DRDYNVC PDU header
type Header struct {
	CbChID uint8 // Length of ChannelId field (0=1byte, 1=2bytes, 2=4bytes)
	Sp     uint8 // Varies by command type
	Cmd    uint8 // Command identifier
}

// Serialize encodes the header byte
func (h *Header) Serialize() byte {
	return (h.CbChID & 0x03) | ((h.Sp & 0x03) << 2) | ((h.Cmd & 0x0F) << 4)
}

// Deserialize decodes the header byte
func (h *Header) Deserialize(b byte) {
	h.CbChID = b & 0x03
	h.Sp = (b >> 2) & 0x03
	h.Cmd = (b >> 4) & 0x0F
}

// CapsPDU represents DYNVC_CAPS (MS-RDPEDYC 2.2.1.1)
type CapsPDU struct {
	Version uint16
}

// Serialize encodes CapsPDU to wire format
func (c *CapsPDU) Serialize() []byte {
	buf := new(bytes.Buffer)

	// Header: CbChID=0, Sp=0 (pad), Cmd=CmdCapability
	header := Header{CbChID: 0, Sp: 0, Cmd: CmdCapability}
	buf.WriteByte(header.Serialize())
	buf.WriteByte(0) // Pad

	_ = binary.Write(buf, binary.LittleEndian, c.Version)
	return buf.Bytes()
}

// Deserialize decodes CapsPDU from wire format
func (c *CapsPDU) Deserialize(r io.Reader) error {
	var headerByte, pad byte
	if err := binary.Read(r, binary.LittleEndian, &headerByte); err != nil {
		return fmt.Errorf("drdynvc: caps header: %w", err)
	}
	var header Header
	header.Deserialize(headerByte)
	if header.Cmd != CmdCapability {
		return fmt.Errorf("drdynvc: unexpected caps command 0x%02x", header.Cmd)
	}
	if err := binary.Read(r, binary.LittleEndian, &pad); err != nil {
		return fmt.Errorf("drdynvc: caps pad: %w", err)
	}
	if err := binary.Read(r, binary.LittleEndian, &c.Version); err != nil {
		return fmt.Errorf("drdynvc: caps version: %w", err)
	}
	return nil
}

// CreateResponsePDU represents DYNVC_CREATE_RSP (MS-RDPEDYC 2.2.2.2)
type CreateResponsePDU struct {
	ChannelID    uint32
	CreationCode uint32
}

// Serialize encodes CreateResponsePDU with a channel ID of cbChID's size,
// as the request had it.
func (c *CreateResponsePDU) Serialize(cbChID uint8) []byte {
	switch cbChID {
	case 0:
		if c.ChannelID > 0xFF {
			cbChID = 2
		}
	case 1:
		if c.ChannelID > 0xFFFF {
			cbChID = 2
		}
	default:
		cbChID = 2
	}
	buf := new(bytes.Buffer)
	header := Header{CbChID: cbChID, Cmd: CmdCreate}
	buf.WriteByte(header.Serialize())
	switch cbChID {
	case 0:
		buf.WriteByte(byte(c.ChannelID))
	case 1:
		_ = binary.Write(buf, binary.LittleEndian, uint16(c.ChannelID)) // #nosec G115
	default:
		_ = binary.Write(buf, binary.LittleEndian, c.ChannelID)
	}
	_ = binary.Write(buf, binary.LittleEndian, c.CreationCode)
	return buf.Bytes()
}

// DataPDU represents DYNVC_DATA (MS-RDPEDYC 2.2.3.2)
type DataPDU struct {
	ChannelID uint32
	Data      []byte
}

// EncodeDataHeader writes a DYNVC_DATA header + variable-width channel ID into
// dst (at most 5 bytes) and returns its length without allocating.
func EncodeDataHeader(dst *[10]byte, channelID uint32) int {
	var cbChID uint8
	switch {
	case channelID <= 0xFF:
		cbChID = 0
	case channelID <= 0xFFFF:
		cbChID = 1
	default:
		cbChID = 2
	}
	header := Header{CbChID: cbChID, Sp: 0, Cmd: CmdData}
	dst[0] = header.Serialize()
	switch cbChID {
	case 0:
		dst[1] = byte(channelID)
		return 2
	case 1:
		binary.LittleEndian.PutUint16(dst[1:3], uint16(channelID)) // #nosec G115
		return 3
	default:
		binary.LittleEndian.PutUint32(dst[1:5], channelID)
		return 5
	}
}

// Serialize encodes DataPDU to wire format
func (d *DataPDU) Serialize() []byte {
	var hdr [10]byte
	n := EncodeDataHeader(&hdr, d.ChannelID)
	out := make([]byte, n+len(d.Data))
	copy(out, hdr[:n])
	copy(out[n:], d.Data)
	return out
}

// ParsePDU parses a DRDYNVC PDU and returns the command type and remaining data
func ParsePDU(data []byte) (cmd uint8, cbChID uint8, remaining []byte, err error) {
	if len(data) < 1 {
		return 0, 0, nil, errors.New("drdynvc: pdu too short")
	}

	var header Header
	header.Deserialize(data[0])

	return header.Cmd, header.CbChID, data[1:], nil
}

// ReadChannelID reads a channel ID from data based on cbChID
func ReadChannelID(data []byte, cbChID uint8) (channelID uint32, remaining []byte, err error) {
	size := 1
	switch cbChID {
	case 0:
		size = 1
	case 1:
		size = 2
	case 2:
		size = 4
	default:
		return 0, nil, fmt.Errorf("drdynvc: invalid channel ID size selector %d", cbChID)
	}

	if len(data) < size {
		return 0, nil, errors.New("drdynvc: not enough data for channel ID")
	}

	switch cbChID {
	case 0:
		channelID = uint32(data[0])
	case 1:
		channelID = uint32(binary.LittleEndian.Uint16(data[:2]))
	case 2:
		channelID = binary.LittleEndian.Uint32(data[:4])
	}

	return channelID, data[size:], nil
}
