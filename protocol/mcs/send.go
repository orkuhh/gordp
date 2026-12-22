package mcs

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/orkuhh/gordp/protocol/encoding"
)

// ClientSendDataRequest represents an MCS Send Data Request PDU (T.125).
type ClientSendDataRequest struct {
	Initiator uint16
	ChannelId uint16
	Data      []byte
}

func encodeSendDataHeader(dst []byte, userID, channelID uint16, payloadLen int) int {
	binary.BigEndian.PutUint16(dst[0:2], userID-1001)
	binary.BigEndian.PutUint16(dst[2:4], channelID)
	dst[4] = 0x70 // magic word
	if payloadLen > 0x7f {
		binary.BigEndian.PutUint16(dst[5:7], uint16(payloadLen)|0x8000) // #nosec G115
		return 7
	}
	dst[5] = byte(payloadLen)
	return 6
}

// Serialize encodes the Send Data Request PDU to wire format.
func (d *ClientSendDataRequest) Serialize() []byte {
	if d.Initiator < 1001 {
		return nil
	}
	hdrLen := 6
	if len(d.Data) > 0x7f {
		hdrLen = 7
	}
	out := make([]byte, hdrLen+len(d.Data))
	encodeSendDataHeader(out, d.Initiator, d.ChannelId, len(d.Data))
	copy(out[hdrLen:], d.Data)
	return out
}

// Deserialize decodes the Send Data Request header from wire format.
func (d *ClientSendDataRequest) Deserialize(wire io.Reader) error {
	var err error

	d.Initiator, err = encoding.PerReadInteger16(1001, wire)
	if err != nil {
		return err
	}

	d.ChannelId, err = encoding.PerReadInteger16(0, wire)
	if err != nil {
		return err
	}

	var magic uint8
	err = binary.Read(wire, binary.LittleEndian, &magic)
	if err != nil {
		return err
	}

	_, err = encoding.PerReadLength(wire)
	if err != nil {
		return err
	}

	return nil
}

type chunkSender interface {
	SendChunks(header, payload []byte) error
}

type fixedHeaderSender interface {
	SendFixedHeaders(mcsHdr [8]byte, mcsLen int, extraHdr [18]byte, extraLen int, payload []byte) error
}

// Send transmits pduData on channelID as an MCS Send Data Request.
func (p *Protocol) Send(userID, channelID uint16, pduData []byte) error {
	if userID < 1001 {
		return fmt.Errorf("client MCS send data request: invalid user ID %d", userID)
	}
	if len(pduData) > 0x3fff {
		return fmt.Errorf("client MCS send data request: payload too large (%d bytes)", len(pduData))
	}
	var hdr [8]byte
	hdr[0] = uint8(SendDataRequest << 2)
	n := 1 + encodeSendDataHeader(hdr[1:], userID, channelID, len(pduData))

	if fs, ok := p.x224Conn.(fixedHeaderSender); ok {
		if err := fs.SendFixedHeaders(hdr, n, [18]byte{}, 0, pduData); err != nil {
			return fmt.Errorf("client MCS send data request: %w", err)
		}
		return nil
	}

	return p.sendFallback(hdr, n, pduData)
}

//go:noinline
func (p *Protocol) sendFallback(hdr [8]byte, n int, pduData []byte) error {
	if cs, ok := p.x224Conn.(chunkSender); ok {
		if err := cs.SendChunks(hdr[:n], pduData); err != nil {
			return fmt.Errorf("client MCS send data request: %w", err)
		}
		return nil
	}

	buf := make([]byte, n+len(pduData))
	copy(buf, hdr[:n])
	copy(buf[n:], pduData)
	if err := p.x224Conn.Send(buf); err != nil {
		return fmt.Errorf("client MCS send data request: %w", err)
	}

	return nil
}

// SendFixed sends up to 18 bytes of stack-value payload (such as autodetect
// responses) without heap-escaping the payload slice on the fast path.
func (p *Protocol) SendFixed(userID, channelID uint16, data [18]byte, dataLen int) error {
	if userID < 1001 {
		return fmt.Errorf("client MCS send data request: invalid user ID %d", userID)
	}
	if dataLen < 0 || dataLen > len(data) {
		return fmt.Errorf("client MCS send data request: invalid data length %d", dataLen)
	}
	var mcsHdr [8]byte
	mcsHdr[0] = uint8(SendDataRequest << 2)
	n := 1 + encodeSendDataHeader(mcsHdr[1:], userID, channelID, dataLen)
	if fs, ok := p.x224Conn.(fixedHeaderSender); ok {
		if err := fs.SendFixedHeaders(mcsHdr, n, data, dataLen, nil); err != nil {
			return fmt.Errorf("client MCS send data request: %w", err)
		}
		return nil
	}
	return p.sendFixedFallback(mcsHdr, n, data, dataLen)
}

//go:noinline
func (p *Protocol) sendFixedFallback(mcsHdr [8]byte, n int, data [18]byte, dataLen int) error {
	return p.sendFallback(mcsHdr, n, data[:dataLen])
}

// SendSVCChunk sends a static virtual channel chunk (8-byte SVC header + optional
// prefix bytes such as a DRDYNVC header + payload) in a single zero-allocation
// TPKT/X.224/MCS write.
func (p *Protocol) SendSVCChunk(userID, channelID uint16, totalLen, flags uint32, prefix [10]byte, prefixLen int, payload []byte) error {
	if userID < 1001 {
		return fmt.Errorf("client MCS send data request: invalid user ID %d", userID)
	}
	if prefixLen < 0 || prefixLen > len(prefix) {
		return fmt.Errorf("client MCS send data request: invalid prefix length %d", prefixLen)
	}
	pduLen := 8 + prefixLen + len(payload)
	if pduLen > 0x3fff {
		return fmt.Errorf("client MCS send data request: payload too large (%d bytes)", pduLen)
	}
	var mcsHdr [8]byte
	mcsHdr[0] = uint8(SendDataRequest << 2)
	n := 1 + encodeSendDataHeader(mcsHdr[1:], userID, channelID, pduLen)

	var extra [18]byte
	binary.LittleEndian.PutUint32(extra[0:4], totalLen)
	binary.LittleEndian.PutUint32(extra[4:8], flags)
	if prefixLen > 0 {
		copy(extra[8:], prefix[:prefixLen])
	}
	if fs, ok := p.x224Conn.(fixedHeaderSender); ok {
		if err := fs.SendFixedHeaders(mcsHdr, n, extra, 8+prefixLen, payload); err != nil {
			return fmt.Errorf("client MCS send data request: %w", err)
		}
		return nil
	}
	buf := make([]byte, pduLen)
	copy(buf, extra[:8+prefixLen])
	copy(buf[8+prefixLen:], payload)
	return p.Send(userID, channelID, buf)
}
