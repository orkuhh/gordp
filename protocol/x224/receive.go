package x224

import (
	"bytes"
	"fmt"
	"io"
)

type bytesReceiver interface {
	ReceiveBytes() ([]byte, error)
}

// ReceiveBytes reads one X.224 Data TPDU payload directly as a slice with zero
// steady-state allocations when the underlying TPKT layer supports ReceiveBytes.
func (p *Protocol) ReceiveBytes() ([]byte, error) {
	if br, ok := p.tpktConn.(bytesReceiver); ok {
		pkt, err := br.ReceiveBytes()
		if err != nil {
			return nil, err
		}
		if len(pkt) < 3 {
			return nil, io.ErrUnexpectedEOF
		}
		if pkt[0] != dataFixedPartLen {
			return nil, ErrWrongDataLength
		}
		if pkt[1] != 0xF0 {
			return nil, fmt.Errorf("x224: invalid data TPDU code 0x%02x", pkt[1])
		}
		return pkt[3:], nil
	}
	wire, err := p.Receive()
	if err != nil {
		return nil, err
	}
	if b, ok := wire.(*bytes.Buffer); ok {
		data := b.Bytes()
		b.Reset()
		return data, nil
	}
	return io.ReadAll(wire)
}

// Receive reads one X.224 Data TPDU, consumes its 3-byte header, and returns
// a reader positioned at the payload.
func (p *Protocol) Receive() (io.Reader, error) {
	wire, err := p.tpktConn.Receive()
	if err != nil {
		return nil, err
	}

	var resp Data

	if err = resp.Deserialize(wire); err != nil {
		return nil, err
	}

	return wire, nil
}
