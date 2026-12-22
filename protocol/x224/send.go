package x224

import (
	"bytes"
	"fmt"
	"io"
)

// Data represents an X.224 Data (DT) TPDU.
type Data struct {
	LI       uint8
	DTROA    uint8
	NREOT    uint8
	UserData []byte
}

// Serialize encodes the X.224 Data TPDU to wire format.
func (pdu *Data) Serialize() []byte {
	out := make([]byte, 3+len(pdu.UserData))
	out[0] = pdu.LI
	out[1] = pdu.DTROA
	out[2] = pdu.NREOT
	copy(out[3:], pdu.UserData)
	return out
}

// Deserialize reads and validates the 3-byte X.224 Data TPDU header from wire.
func (pdu *Data) Deserialize(wire io.Reader) error {
	if b, ok := wire.(*bytes.Buffer); ok {
		if b.Len() < 3 {
			return io.ErrUnexpectedEOF
		}
		h := b.Next(3)
		pdu.LI, pdu.DTROA, pdu.NREOT = h[0], h[1], h[2]
	} else {
		var hdr [3]byte
		if _, err := io.ReadFull(wire, hdr[:]); err != nil {
			return err
		}
		pdu.LI, pdu.DTROA, pdu.NREOT = hdr[0], hdr[1], hdr[2]
	}
	if pdu.LI != dataFixedPartLen {
		return ErrWrongDataLength
	}
	if pdu.DTROA != 0xF0 {
		return fmt.Errorf("x224: invalid data TPDU code 0x%02x", pdu.DTROA)
	}
	return nil
}

const dataFixedPartLen uint8 = 0x02

type chunkSender interface {
	SendChunks(header, payload []byte) error
}

type fixedHeaderSender interface {
	SendFixedHeaders(h1 [3]byte, h1Len int, h2 [8]byte, h2Len int, h3 [18]byte, h3Len int, payload []byte) error
}

// Send transmits userData wrapped in an X.224 Data TPDU.
func (p *Protocol) Send(userData []byte) error {
	return p.SendChunks(nil, userData)
}

// SendFixedHeaders prepends the 3-byte X.224 Data TPDU header and forwards
// stack-value headers directly to TPKT without heap-escaping header slices.
func (p *Protocol) SendFixedHeaders(mcsHdr [8]byte, mcsLen int, extraHdr [18]byte, extraLen int, payload []byte) error {
	if mcsLen < 0 || mcsLen > len(mcsHdr) || extraLen < 0 || extraLen > len(extraHdr) {
		return fmt.Errorf("x224: invalid header lengths (%d, %d)", mcsLen, extraLen)
	}
	xHdr := [3]byte{dataFixedPartLen, 0xF0, 0x80}
	if fs, ok := p.tpktConn.(fixedHeaderSender); ok {
		return fs.SendFixedHeaders(xHdr, 3, mcsHdr, mcsLen, extraHdr, extraLen, payload)
	}
	buf := make([]byte, 3+mcsLen+extraLen+len(payload))
	copy(buf[0:3], xHdr[:])
	copy(buf[3:], mcsHdr[:mcsLen])
	copy(buf[3+mcsLen:], extraHdr[:extraLen])
	copy(buf[3+mcsLen+extraLen:], payload)
	return p.tpktConn.Send(buf)
}

// SendChunks prepends the X.224 Data TPDU header to header+payload and forwards
// to the TPKT layer in a single allocation-free framing path when supported.
func (p *Protocol) SendChunks(header, payload []byte) error {
	if fs, ok := p.tpktConn.(fixedHeaderSender); ok && len(header) <= 8 {
		var mcsHdr [8]byte
		copy(mcsHdr[:], header)
		return fs.SendFixedHeaders([3]byte{dataFixedPartLen, 0xF0, 0x80}, 3, mcsHdr, len(header), [18]byte{}, 0, payload)
	}
	return p.sendChunksFallback(header, payload)
}

//go:noinline
func (p *Protocol) sendChunksFallback(header, payload []byte) error {
	if cs, ok := p.tpktConn.(chunkSender); ok && len(header) <= 29 {
		var hdr [32]byte
		hdr[0] = dataFixedPartLen
		hdr[1] = 0xF0 // message type TPDU_DATA
		hdr[2] = 0x80 // EOT flag is up, which indicates that current TPDU is the last data unit of a complete TPDU sequence
		copy(hdr[3:], header)
		return cs.SendChunks(hdr[:3+len(header)], payload)
	}
	buf := make([]byte, 3+len(header)+len(payload))
	buf[0] = dataFixedPartLen
	buf[1] = 0xF0
	buf[2] = 0x80
	copy(buf[3:], header)
	copy(buf[3+len(header):], payload)
	return p.tpktConn.Send(buf)
}
