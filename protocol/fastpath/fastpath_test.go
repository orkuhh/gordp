package fastpath

import (
	"bytes"
	"errors"
	"testing"
)

func buildFastPath(payload []byte) []byte {
	total := len(payload)
	if total+2 <= 0x7f {
		out := make([]byte, 2+total)
		out[0] = 0x00 // action=fastpath, flags=0
		out[1] = byte(total + 2)
		copy(out[2:], payload)
		return out
	}
	total += 3
	out := make([]byte, total)
	out[0] = 0x00
	out[1] = 0x80 | byte(total>>8)
	out[2] = byte(total)
	copy(out[3:], payload)
	return out
}

func TestProtocolReceiveAndBufferCap(t *testing.T) {
	p := New(bytes.NewBuffer(nil))
	if cap(p.updatePDUData) != 32*1024 {
		t.Fatalf("initial updatePDUData cap = %d, want %d", cap(p.updatePDUData), 32*1024)
	}

	payload := bytes.Repeat([]byte{0xAB}, 300)
	wire := buildFastPath(payload)
	p = New(bytes.NewBuffer(wire))
	// Start with small buffer to verify grown slice is written back.
	p.updatePDUData = make([]byte, 8)
	pdu, err := p.Receive()
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if !bytes.Equal(pdu.Data, payload) {
		t.Fatalf("payload mismatch: len %d vs %d", len(pdu.Data), len(payload))
	}
	if cap(p.updatePDUData) < len(payload) {
		t.Fatalf("updatePDUData was not grown: cap=%d, want>=%d", cap(p.updatePDUData), len(payload))
	}
}

func TestUpdatePDUErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want error
	}{
		{"x224", []byte{0x03}, ErrUnexpectedX224},
		{"checksum", []byte{0x40}, errChecksumUnsupported},
		{"encrypted", []byte{0x80}, errEncryptedUnsupported},
		{"short_hdr_2", []byte{0x00, 0x01}, errShortFastPathHeader},
		{"short_hdr_3", []byte{0x00, 0x80, 0x02}, errShortFastPathHeader},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var pdu UpdatePDU
			err := pdu.Deserialize(bytes.NewReader(tc.raw))
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
