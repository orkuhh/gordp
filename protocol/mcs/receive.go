package mcs

import (
	"bytes"
	"encoding/binary"
	"io"

	"github.com/orkuhh/gordp/protocol/encoding"
)

type bytesReceiver interface {
	ReceiveBytes() ([]byte, error)
}

type ServerSendDataIndication struct {
	Initiator uint16
	ChannelId uint16
}

func (d *ServerSendDataIndication) Deserialize(wire io.Reader) error {
	var err error

	d.Initiator, err = encoding.PerReadInteger16(1001, wire)
	if err != nil {
		return err
	}

	d.ChannelId, err = encoding.PerReadInteger16(0, wire)
	if err != nil {
		return err
	}

	_, err = encoding.PerReadEnumerates(wire)
	if err != nil {
		return err
	}

	_, err = encoding.PerReadLength(wire)
	if err != nil {
		return err
	}

	return nil
}

// ReceiveBytes reads one MCS SendDataIndication directly as a slice with zero
// steady-state allocations when the underlying X.224 layer supports ReceiveBytes.
func (p *Protocol) ReceiveBytes() (uint16, []byte, error) {
	if br, ok := p.x224Conn.(bytesReceiver); ok {
		pkt, err := br.ReceiveBytes()
		if err != nil {
			return 0, nil, err
		}
		if len(pkt) < 1 {
			return 0, nil, io.ErrUnexpectedEOF
		}
		app := DomainPDUApplication(pkt[0] >> 2)
		if app != SendDataIndication {
			if app == disconnectProviderUltimatum {
				return 0, nil, ErrDisconnectUltimatum
			}
			return 0, nil, ErrUnknownDomainApplication
		}
		// Initiator (2) + ChannelID (2) + DataPriority/Seg (1) + PER length (1 or 2)
		if len(pkt) < 7 {
			return 0, nil, io.ErrUnexpectedEOF
		}
		channelID := binary.BigEndian.Uint16(pkt[3:5])
		off := 7
		if pkt[6]&0x80 != 0 {
			if len(pkt) < 8 {
				return 0, nil, io.ErrUnexpectedEOF
			}
			off = 8
		}
		return channelID, pkt[off:], nil
	}
	ch, wire, err := p.Receive()
	if err != nil {
		return 0, nil, err
	}
	if b, ok := wire.(*bytes.Buffer); ok {
		data := b.Bytes()
		b.Reset()
		return ch, data, nil
	}
	data, err := io.ReadAll(wire)
	return ch, data, err
}

// Receive returns channelName, reader or error
func (p *Protocol) Receive() (uint16, io.Reader, error) {
	wire, err := p.x224Conn.Receive()
	if err != nil {
		return 0, nil, err
	}

	var resp DomainPDU
	if err = resp.Deserialize(wire); err != nil {
		return 0, nil, err
	}

	if resp.Application != SendDataIndication {
		// Log what we actually received for debugging
		if resp.Application == disconnectProviderUltimatum {
			return 0, nil, ErrDisconnectUltimatum
		}
		return 0, nil, ErrUnknownDomainApplication
	}

	return resp.ServerSendDataIndication.ChannelId, wire, nil
}
