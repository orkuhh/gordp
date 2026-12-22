package tpkt

import (
	"encoding/binary"
	"fmt"
)

// Send writes pduData wrapped in a 4-byte TPKT header.
func (p *Protocol) Send(pduData []byte) error {
	return p.SendChunks(nil, pduData)
}

// SendChunks writes a TPKT header, optional protocol header, and payload as a
// single packet into one contiguous write call with zero steady-state allocations.
func (p *Protocol) SendChunks(header, payload []byte) error {
	total := headerLen + len(header) + len(payload)
	if total > 0xffff {
		return fmt.Errorf("TPKT packet too large: %d bytes", total)
	}
	p.txMu.Lock()
	defer p.txMu.Unlock()
	if cap(p.txBuf) < total {
		p.txBuf = make([]byte, total)
	}
	buf := p.txBuf[:total]
	buf[0] = 0x03                                       // TPKT version number
	buf[1] = 0x00                                       // reserved for further study
	binary.BigEndian.PutUint16(buf[2:4], uint16(total)) // #nosec G115 -- checked above
	copy(buf[headerLen:], header)
	copy(buf[headerLen+len(header):], payload)

	_, err := p.conn.Write(buf)
	return err
}

// SendFixedHeaders writes a TPKT packet with up to three stack-value protocol
// headers (passed by value so callers never heap-escape header arrays) and
// payload in one contiguous write call.
func (p *Protocol) SendFixedHeaders(h1 [3]byte, h1Len int, h2 [8]byte, h2Len int, h3 [18]byte, h3Len int, payload []byte) error {
	if h1Len < 0 || h1Len > len(h1) || h2Len < 0 || h2Len > len(h2) || h3Len < 0 || h3Len > len(h3) {
		return fmt.Errorf("tpkt: invalid header lengths (%d, %d, %d)", h1Len, h2Len, h3Len)
	}
	total := headerLen + h1Len + h2Len + h3Len + len(payload)
	if total > 0xffff {
		return fmt.Errorf("TPKT packet too large: %d bytes", total)
	}
	p.txMu.Lock()
	defer p.txMu.Unlock()
	if cap(p.txBuf) < total {
		p.txBuf = make([]byte, total)
	}
	buf := p.txBuf[:total]
	buf[0] = 0x03
	buf[1] = 0x00
	binary.BigEndian.PutUint16(buf[2:4], uint16(total)) // #nosec G115 -- checked above
	pos := headerLen
	if h1Len > 0 {
		copy(buf[pos:], h1[:h1Len])
		pos += h1Len
	}
	if h2Len > 0 {
		copy(buf[pos:], h2[:h2Len])
		pos += h2Len
	}
	if h3Len > 0 {
		copy(buf[pos:], h3[:h3Len])
		pos += h3Len
	}
	copy(buf[pos:], payload)

	_, err := p.conn.Write(buf)
	return err
}
