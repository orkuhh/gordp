package x224

import (
	"bytes"
	"io"
	"testing"
)

type mockTPKT struct {
	sent [][]byte
	recv []byte
	err  error
}

func (m *mockTPKT) Send(pduData []byte) error {
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, append([]byte(nil), pduData...))
	return nil
}

func (m *mockTPKT) Receive() (io.Reader, error) {
	if m.err != nil {
		return nil, m.err
	}
	return bytes.NewBuffer(m.recv), nil
}

type mockBytesTPKT struct {
	mockTPKT
}

func (m *mockBytesTPKT) ReceiveBytes() ([]byte, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.recv, nil
}

func TestConnectionRequestSerializeBounds(t *testing.T) {
	req := ConnectionRequest{
		CRCDT:    0xE0,
		UserData: []byte("hello"),
	}
	raw := req.Serialize()
	if req.li != 0 {
		t.Fatalf("Serialize mutated req.li to %d", req.li)
	}
	if len(raw) != 7+5 || raw[0] != 6+5 {
		t.Fatalf("unexpected serialized request: %x", raw)
	}

	// Oversized UserData (6 + 249 = 255 > 0xfe) returns nil instead of wrapping LI.
	over := ConnectionRequest{CRCDT: 0xE0, UserData: make([]byte, 249)}
	if got := over.Serialize(); got != nil {
		t.Fatalf("expected nil for oversized ConnectionRequest, got %d bytes", len(got))
	}

	mc := &mockTPKT{}
	if _, err := NewWithConn(mc).Connect(make([]byte, 249)); err == nil {
		t.Fatal("Connect accepted oversized user data")
	}
	if len(mc.sent) != 0 {
		t.Fatalf("Connect sent %d packets on oversized user data", len(mc.sent))
	}
}

func TestConnectionConfirmDeserializeLI(t *testing.T) {
	for _, li := range []byte{6, 14, 20, 0xfe} {
		pkt := make([]byte, int(li)+1)
		pkt[0] = li
		pkt[1] = 0xD0
		var cc ConnectionConfirm
		if err := cc.Deserialize(bytes.NewReader(pkt)); err != nil {
			t.Fatalf("LI=%d rejected: %v", li, err)
		}
		if cc.LI != li || cc.CCCDT != 0xD0 {
			t.Fatalf("unexpected confirm: %+v", cc)
		}
	}
	for _, badLI := range []byte{0, 5, 0xff} {
		pkt := []byte{badLI, 0xD0, 0, 0, 0, 0, 0}
		var cc ConnectionConfirm
		if err := cc.Deserialize(bytes.NewReader(pkt)); err != ErrSmallConnectionConfirmLength {
			t.Fatalf("LI=%d: got err %v, want %v", badLI, err, ErrSmallConnectionConfirmLength)
		}
	}
	var cc ConnectionConfirm
	if err := cc.Deserialize(bytes.NewReader([]byte{6, 0xE0, 0, 0, 0, 0, 0})); err != ErrWrongConnectionConfirmCode {
		t.Fatalf("bad code: got %v, want %v", err, ErrWrongConnectionConfirmCode)
	}
}

func TestDataDTROAValidation(t *testing.T) {
	var d Data
	if err := d.Deserialize(bytes.NewBuffer([]byte{0x02, 0xF0, 0x80})); err != nil {
		t.Fatalf("valid buffer Data.Deserialize: %v", err)
	}
	if err := d.Deserialize(bytes.NewReader([]byte{0x02, 0xE0, 0x80})); err == nil {
		t.Fatal("Data.Deserialize accepted bad DTROA from reader")
	}
	if err := d.Deserialize(bytes.NewBuffer([]byte{0x02, 0xE0, 0x80})); err == nil {
		t.Fatal("Data.Deserialize accepted bad DTROA from buffer")
	}

	mb := &mockBytesTPKT{mockTPKT: mockTPKT{recv: []byte{0x02, 0xE0, 0x80, 0x01}}}
	if _, err := NewWithConn(mb).ReceiveBytes(); err == nil {
		t.Fatal("ReceiveBytes accepted bad DTROA")
	}
	mb.recv = []byte{0x02, 0xF0, 0x80, 0xAA, 0xBB}
	got, err := NewWithConn(mb).ReceiveBytes()
	if err != nil || !bytes.Equal(got, []byte{0xAA, 0xBB}) {
		t.Fatalf("ReceiveBytes = (%x, %v), want (aabb, nil)", got, err)
	}
}

func TestSendFixedHeadersBounds(t *testing.T) {
	p := NewWithConn(&mockTPKT{})
	if err := p.SendFixedHeaders([8]byte{}, -1, [18]byte{}, 0, nil); err == nil {
		t.Fatal("expected error for negative mcsLen")
	}
	if err := p.SendFixedHeaders([8]byte{}, 9, [18]byte{}, 0, nil); err == nil {
		t.Fatal("expected error for mcsLen > 8")
	}
	if err := p.SendFixedHeaders([8]byte{}, 0, [18]byte{}, -1, nil); err == nil {
		t.Fatal("expected error for negative extraLen")
	}
	if err := p.SendFixedHeaders([8]byte{}, 0, [18]byte{}, 19, nil); err == nil {
		t.Fatal("expected error for extraLen > 18")
	}
}
