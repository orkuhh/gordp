package rdp

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

func autodetectReq(seq, typ uint16, body ...byte) []byte {
	le := binary.LittleEndian
	out := le.AppendUint16(nil, secAutodetectReq)
	out = le.AppendUint16(out, 0)
	out = append(out, byte(6+len(body)), typeIDAutodetectRequest)
	out = le.AppendUint16(out, seq)
	out = le.AppendUint16(out, typ)
	return append(out, body...)
}

func TestAutodetect(t *testing.T) {
	var sent [][]byte
	c := &Client{
		channelIDMap: map[string]uint16{"global": 1003},
		mcsLayer: &MockMCSLayer{SendFunc: func(_, ch uint16, data []byte) error {
			if ch != 1003 {
				t.Errorf("sent on channel %d", ch)
			}
			sent = append(sent, data)
			return nil
		}},
	}
	le := binary.LittleEndian

	// A share control PDU isn't one.
	if _, handled, err := c.autodetectOr(bytes.NewReader([]byte{0x16, 0, 0x17, 0, 0xea, 0x03, 0, 0})); handled || err != nil {
		t.Fatalf("share control PDU taken: %v %v", handled, err)
	}

	// A round trip: answered at once, with the sequence number.
	if _, handled, err := c.autodetectOr(bytes.NewReader(autodetectReq(7, rttRequestConnect))); !handled || err != nil {
		t.Fatalf("rtt: %v %v", handled, err)
	}
	if r := sent[0]; le.Uint16(r) != secAutodetectRsp || r[4] != 6 || r[5] != typeIDAutodetectResponse ||
		le.Uint16(r[6:]) != 7 || le.Uint16(r[8:]) != rttResponse {
		t.Fatalf("rtt response % x", r)
	}

	// A bandwidth measurement: the bytes read between start and stop, and
	// the time it took.
	c.handleAutodetect(autodetectReq(8, bwStart)[4:])
	c.bytesIn.Add(5000)
	time.Sleep(5 * time.Millisecond)
	c.handleAutodetect(autodetectReq(9, bwStop)[4:])
	r := sent[1]
	if r[4] != 14 || le.Uint16(r[6:]) != 9 || le.Uint16(r[8:]) != bwResultsContinuous {
		t.Fatalf("bw results % x", r)
	}
	if ms, n := le.Uint32(r[10:]), le.Uint32(r[14:]); ms < 5 || n != 5000 {
		t.Errorf("measured %d ms, %d bytes", ms, n)
	}
	// Connect-time results are typed so.
	c.handleAutodetect(autodetectReq(10, bwStartConnect)[4:])
	c.handleAutodetect(autodetectReq(11, bwStopConnect)[4:])
	if le.Uint16(sent[2][8:]) != bwResultsConnect {
		t.Errorf("connect-time results % x", sent[2])
	}
}

type chunkedReadConn struct {
	net.Conn
	r *bytes.Reader
}

func (c *chunkedReadConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func TestAutodetectBufferedBurstNotUndercounted(t *testing.T) {
	le := binary.LittleEndian

	// Build a single TCP burst containing bwStartConnect + two 4 KiB bwPayload PDUs +
	// bwStopConnect (with 2 KiB trailing payload), all smaller than bufio.Reader's 64 KiB
	// buffer so a single Read() pulls the entire burst into c.buffReader at once.
	mkPayload := func(seq, typ uint16, payloadLen int) []byte {
		body := make([]byte, 2+payloadLen)
		le.PutUint16(body[0:2], uint16(payloadLen))
		out := make([]byte, 0, 10+len(body))
		out = le.AppendUint16(out, secAutodetectReq)
		out = le.AppendUint16(out, 0)
		out = append(out, 8, typeIDAutodetectRequest)
		out = le.AppendUint16(out, seq)
		out = le.AppendUint16(out, typ)
		return append(out, body...)
	}

	pdus := [][]byte{
		autodetectReq(1, bwStartConnect),
		mkPayload(2, bwPayload, 4096),
		mkPayload(3, bwPayload, 4096),
		mkPayload(4, bwStopConnect, 2048),
	}

	// Frame each PDU with a 2-byte length prefix in one contiguous stream.
	var stream bytes.Buffer
	for _, p := range pdus {
		_ = binary.Write(&stream, le, uint16(len(p)))
		stream.Write(p)
	}

	var sent [][]byte
	c := &Client{
		channelIDMap: map[string]uint16{"global": 1003},
		mcsLayer: &MockMCSLayer{SendFunc: func(_, _ uint16, data []byte) error {
			sent = append(sent, append([]byte(nil), data...))
			return nil
		}},
	}
	c.buffReader = c.newReaderFor(&chunkedReadConn{r: bytes.NewReader(stream.Bytes())})

	for range pdus {
		var hdr [2]byte
		if _, err := io.ReadFull(c.buffReader, hdr[:]); err != nil {
			t.Fatalf("read len: %v", err)
		}
		pkt := make([]byte, le.Uint16(hdr[:]))
		if _, err := io.ReadFull(c.buffReader, pkt); err != nil {
			t.Fatalf("read pdu: %v", err)
		}
		_, handled, err := c.autodetectOrBytes(pkt)
		if err != nil || !handled {
			t.Fatalf("autodetectOrBytes: handled=%v err=%v", handled, err)
		}
	}

	if len(sent) != 1 {
		t.Fatalf("expected 1 bwResultsConnect response, got %d", len(sent))
	}
	r := sent[0]
	if le.Uint16(r[8:]) != bwResultsConnect {
		t.Fatalf("unexpected response type: %#x", le.Uint16(r[8:]))
	}
	measuredBytes := le.Uint32(r[14:18])
	const wantMinPayload = 4096 + 4096 + 2048
	if measuredBytes < wantMinPayload {
		t.Fatalf("buffered burst undercounted bandwidth: got %d bytes, want >= %d", measuredBytes, wantMinPayload)
	}
}
