package tpkt

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

var errShortTPKT = errors.New("TPKT length shorter than its header")

// ReceiveBytes reads one TPKT packet's payload into a reused internal slice
// (zero allocations in steady state). The returned slice is valid until the
// next Receive or ReceiveBytes call.
func (p *Protocol) ReceiveBytes() ([]byte, error) {
	if _, err := io.ReadFull(p.conn, p.rxHdr[:]); err != nil {
		return nil, err
	}

	if p.rxHdr[0] != 0x03 {
		return nil, fmt.Errorf("tpkt: invalid version byte 0x%02x", p.rxHdr[0])
	}

	dataLen := int(binary.BigEndian.Uint16(p.rxHdr[2:4]))
	if dataLen < headerLen {
		return nil, errShortTPKT
	}

	payloadLen := dataLen - headerLen
	if cap(p.rxBuf) < payloadLen {
		p.rxBuf = make([]byte, payloadLen)
	}
	data := p.rxBuf[:payloadLen]
	if _, err := io.ReadFull(p.conn, data); err != nil {
		return nil, err
	}
	return data, nil
}

// Receive reads one TPKT packet's payload. A packet may span TLS records
// and the reader's buffer: both reads take all of it (io.ReadFull), or
// the stream would fall out of step.
func (p *Protocol) Receive() (io.Reader, error) {
	data, err := p.ReceiveBytes()
	if err != nil {
		return nil, err
	}

	p.rx.Reset(data)
	return &p.rx, nil
}
