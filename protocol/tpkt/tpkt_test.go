package tpkt

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

type mockConn struct {
	readBuf  *bytes.Buffer
	writeBuf *bytes.Buffer
}

func newMockConn() *mockConn {
	return &mockConn{readBuf: new(bytes.Buffer), writeBuf: new(bytes.Buffer)}
}

func (m *mockConn) Read(p []byte) (int, error)  { return m.readBuf.Read(p) }
func (m *mockConn) Write(p []byte) (int, error) { return m.writeBuf.Write(p) }
func (m *mockConn) Close() error                { return nil }

func TestProtocolSendReceive(t *testing.T) {
	conn := newMockConn()
	p := New(conn)
	payload := []byte{0x01, 0x02, 0x03, 0x04}
	if err := p.Send(payload); err != nil {
		t.Fatalf("Send: %v", err)
	}
	conn.readBuf = bytes.NewBuffer(conn.writeBuf.Bytes())
	r, err := p.Receive()
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	got, _ := io.ReadAll(r)
	if !bytes.Equal(got, payload) {
		t.Fatalf("got %x, want %x", got, payload)
	}
}

func TestSendChunksRejectsOversizedPayload(t *testing.T) {
	conn := newMockConn()
	p := New(conn)

	// 4-byte TPKT header + 0xfffc bytes exceeds max uint16 packet length (0xffff).
	err := p.SendChunks([]byte{0x01, 0x02}, make([]byte, 0xfffa))
	if err == nil {
		t.Fatal("SendChunks accepted payload exceeding 65535-byte TPKT limit")
	}
	if conn.writeBuf.Len() != 0 {
		t.Fatalf("SendChunks wrote %d bytes despite overflow error", conn.writeBuf.Len())
	}
}

func TestReceiveRejectsInvalidVersionAndSendFixedHeadersBounds(t *testing.T) {
	conn := newMockConn()
	conn.readBuf = bytes.NewBuffer([]byte{0x04, 0x00, 0x00, 0x04})
	if _, err := New(conn).ReceiveBytes(); err == nil {
		t.Fatal("ReceiveBytes accepted non-0x03 TPKT version")
	}

	p := New(newMockConn())
	if err := p.SendFixedHeaders([3]byte{}, 4, [8]byte{}, 0, [18]byte{}, 0, nil); err == nil {
		t.Fatal("SendFixedHeaders accepted h1Len > 3")
	}
	if err := p.SendFixedHeaders([3]byte{}, 0, [8]byte{}, -1, [18]byte{}, 0, nil); err == nil {
		t.Fatal("SendFixedHeaders accepted negative h2Len")
	}
	if err := p.SendFixedHeaders([3]byte{}, 0, [8]byte{}, 0, [18]byte{}, 19, nil); err == nil {
		t.Fatal("SendFixedHeaders accepted h3Len > 18")
	}
}

func BenchmarkSend(b *testing.B) {
	conn := newMockConn()
	p := New(conn)
	data := bytes.Repeat([]byte{0x00}, 1024)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		conn.writeBuf.Reset()
		_ = p.Send(data)
	}
}

func BenchmarkReceive(b *testing.B) {
	var packetBuf bytes.Buffer
	packetBuf.Write([]byte{0x03, 0x00})
	_ = binary.Write(&packetBuf, binary.BigEndian, uint16(1028))
	packetBuf.Write(bytes.Repeat([]byte{0x00}, 1024))
	packetData := packetBuf.Bytes()

	conn := newMockConn()
	p := New(conn)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		conn.readBuf = bytes.NewBuffer(packetData)
		_, _ = p.Receive()
	}
}
