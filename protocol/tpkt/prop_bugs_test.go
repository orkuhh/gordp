package tpkt

import (
	"bytes"
	"io"
	"math/rand"
	"testing"
)

type chunkConn struct {
	r   *bytes.Reader
	w   bytes.Buffer
	rng *rand.Rand
}

func (c *chunkConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	n := 1 + c.rng.Intn(17)
	if n > len(p) {
		n = len(p)
	}
	return c.r.Read(p[:n])
}

func (c *chunkConn) Write(p []byte) (int, error) { return c.w.Write(p) }
func (c *chunkConn) Close() error                { return nil }

// Covers commits 3a92742 & b40f7d2: arbitrary TCP read fragmentation reassembles
// exact TPKT payloads and invalid short/corrupt lengths are rejected cleanly.
func TestPropBugs_TPKT_3a92742_b40f7d2(t *testing.T) {
	rng := rand.New(rand.NewSource(0x3a92742))
	for range 200 {
		n := 1 + rng.Intn(4096)
		want := make([]byte, n)
		rng.Read(want)

		wire := newMockConn()
		sender := New(wire)
		if err := sender.Send(want); err != nil {
			t.Fatalf("Send(%d): %v", n, err)
		}
		recvConn := &chunkConn{r: bytes.NewReader(wire.writeBuf.Bytes()), rng: rng}
		rd, err := New(recvConn).Receive()
		if err != nil {
			t.Fatalf("Receive(%d): %v", n, err)
		}
		got, err := io.ReadAll(rd)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("payload mismatch for n=%d: err=%v len=%d", n, err, len(got))
		}
	}
	for _, badLen := range []byte{0, 1, 2, 3} {
		hdr := []byte{0x03, 0x00, 0x00, badLen}
		mc := newMockConn()
		mc.readBuf = bytes.NewBuffer(hdr)
		if _, err := New(mc).Receive(); err == nil {
			t.Fatalf("Receive accepted impossible TPKT length %d", badLen)
		}
	}
}
