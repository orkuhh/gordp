// Virtual channel PDU handling for RDP audio.
package audio

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
)

// Channel PDU flags (MS-RDPBCGR 2.2.6.1)
const (
	ChannelFlagFirst         uint32 = 0x00000001
	ChannelFlagLast          uint32 = 0x00000002
	ChannelFlagShowProtocol  uint32 = 0x00000010
	ChannelFlagSuspend       uint32 = 0x00000020
	ChannelFlagResume        uint32 = 0x00000040
	ChannelFlagCompress      uint32 = 0x00200000
	ChannelFlagPacketAt      uint32 = 0x00100000
	ChannelFlagPacketFlushed uint32 = 0x00080000
)

// ChannelPDUHeader represents the virtual channel PDU header
type ChannelPDUHeader struct {
	Length uint32 // Total length of uncompressed channel data
	Flags  uint32 // Channel flags
}

// Serialize encodes the virtual channel PDU header to wire format.
func (h *ChannelPDUHeader) Serialize() []byte {
	buf := make([]byte, 8)
	binary.LittleEndian.PutUint32(buf[0:4], h.Length)
	binary.LittleEndian.PutUint32(buf[4:8], h.Flags)
	return buf
}

// Deserialize decodes the virtual channel PDU header from wire format.
func (h *ChannelPDUHeader) Deserialize(r io.Reader) error {
	if err := binary.Read(r, binary.LittleEndian, &h.Length); err != nil {
		return fmt.Errorf("channel header length: %w", err)
	}
	if err := binary.Read(r, binary.LittleEndian, &h.Flags); err != nil {
		return fmt.Errorf("channel header flags: %w", err)
	}
	return nil
}

// IsFirst returns true if this is the first chunk of a fragmented message
func (h *ChannelPDUHeader) IsFirst() bool {
	return h.Flags&ChannelFlagFirst != 0
}

// IsLast returns true if this is the last chunk of a fragmented message
func (h *ChannelPDUHeader) IsLast() bool {
	return h.Flags&ChannelFlagLast != 0
}

// IsComplete returns true if this is a complete (non-fragmented) message
func (h *ChannelPDUHeader) IsComplete() bool {
	return h.IsFirst() && h.IsLast()
}

// ChannelChunk represents a chunk of virtual channel data
type ChannelChunk struct {
	Header ChannelPDUHeader
	Data   []byte
}

const maxChannelMessageSize = 16 * 1024 * 1024 // 16 MiB

// ChannelDefragmenter handles reassembly of fragmented channel PDUs
type ChannelDefragmenter struct {
	buffer    bytes.Buffer
	totalLen  uint32
	receiving bool
}

// Process handles a channel chunk and returns complete data when available.
// For single-chunk complete messages, the returned slice aliases chunk.Data.
// For reassembled multi-chunk messages, the returned slice aliases internal
// buffer storage and remains valid until the next Process call.
func (d *ChannelDefragmenter) Process(chunk *ChannelChunk) ([]byte, bool) {
	if chunk.Header.IsComplete() {
		d.buffer.Reset()
		d.totalLen = 0
		d.receiving = false
		if uint64(chunk.Header.Length) > uint64(len(chunk.Data)) {
			return nil, false
		}
		if chunk.Header.Length > 0 && uint64(chunk.Header.Length) < uint64(len(chunk.Data)) {
			return chunk.Data[:chunk.Header.Length], true
		}
		return chunk.Data, true
	}
	if chunk.Header.IsFirst() {
		d.buffer.Reset()
		if chunk.Header.Length > maxChannelMessageSize {
			d.totalLen = 0
			d.receiving = false
			return nil, false
		}
		d.totalLen = chunk.Header.Length
		d.receiving = true
	}

	if !d.receiving {
		return nil, false
	}

	limit := uint64(maxChannelMessageSize)
	if d.totalLen > 0 && uint64(d.totalLen) < limit {
		limit = uint64(d.totalLen)
	}
	if uint64(d.buffer.Len())+uint64(len(chunk.Data)) > limit {
		d.buffer.Reset()
		d.totalLen = 0
		d.receiving = false
		return nil, false
	}

	d.buffer.Write(chunk.Data)

	if chunk.Header.IsLast() {
		total := d.totalLen
		d.totalLen = 0
		d.receiving = false
		if total > 0 && uint64(d.buffer.Len()) != uint64(total) {
			d.buffer.Reset()
			return nil, false
		}
		return d.buffer.Bytes(), true
	}

	return nil, false
}

// ParseChannelData parses raw channel data into header and payload
func ParseChannelData(data []byte) (*ChannelChunk, error) {
	if len(data) < 8 {
		return nil, fmt.Errorf("channel data too short: %d bytes", len(data))
	}
	return &ChannelChunk{
		Header: ChannelPDUHeader{
			Length: binary.LittleEndian.Uint32(data[0:4]),
			Flags:  binary.LittleEndian.Uint32(data[4:8]),
		},
		Data: data[8:],
	}, nil
}

// BuildChannelData creates a channel PDU with the given data
func BuildChannelData(data []byte) []byte {
	buf := make([]byte, 8+len(data))
	binary.LittleEndian.PutUint32(buf[0:4], uint32(len(data))) // #nosec G115
	binary.LittleEndian.PutUint32(buf[4:8], ChannelFlagFirst|ChannelFlagLast)
	copy(buf[8:], data)
	return buf
}

// BuildChannelPDU creates a complete RDPSND PDU
func BuildChannelPDU(msgType uint8, body []byte) []byte {
	pduLen := 4 + len(body)
	buf := make([]byte, 8+pduLen)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(pduLen)) // #nosec G115
	binary.LittleEndian.PutUint32(buf[4:8], ChannelFlagFirst|ChannelFlagLast)
	buf[8] = msgType
	buf[9] = 0
	binary.LittleEndian.PutUint16(buf[10:12], uint16(len(body))) // #nosec G115
	copy(buf[12:], body)
	return buf
}
