package rdp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/orkuhh/gordp/protocol/drdynvc"
	"github.com/orkuhh/gordp/protocol/fastpath"
	"github.com/orkuhh/gordp/protocol/mcs"
	"github.com/orkuhh/gordp/protocol/tpkt"
	"github.com/orkuhh/gordp/protocol/x224"
)

// batchTestConn is a net.Conn for exercising outbound framing. It records
// writes, can simulate short writes (maxPerWrite) and mid-stream errors
// (failErr after failAfter bytes), and can discard payload to bound memory.
type batchTestConn struct {
	mu          sync.Mutex
	data        bytes.Buffer
	writes      int
	writeLens   []int
	writeChunks [][]byte
	captureAll  bool
	discard     bool
	maxPerWrite int
	failErr     error
	failAfter   int // bytes allowed before failing; only used when failErr != nil
}

type batchTestAddr string

func (a batchTestAddr) Network() string { return "tcp" }
func (a batchTestAddr) String() string  { return string(a) }

func newBatchTestConn() *batchTestConn {
	return &batchTestConn{failAfter: -1}
}

func (c *batchTestConn) Read([]byte) (int, error)         { return 0, io.EOF }
func (c *batchTestConn) Close() error                     { return nil }
func (c *batchTestConn) LocalAddr() net.Addr              { return batchTestAddr("local") }
func (c *batchTestConn) RemoteAddr() net.Addr             { return batchTestAddr("remote") }
func (c *batchTestConn) SetDeadline(time.Time) error      { return nil }
func (c *batchTestConn) SetReadDeadline(time.Time) error  { return nil }
func (c *batchTestConn) SetWriteDeadline(time.Time) error { return nil }

func (c *batchTestConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes++
	c.writeLens = append(c.writeLens, len(p))
	n := len(p)
	if c.maxPerWrite > 0 && n > c.maxPerWrite {
		n = c.maxPerWrite
	}
	var err error
	if c.failErr != nil {
		if c.failAfter <= 0 {
			return 0, c.failErr
		}
		if n > c.failAfter {
			n = c.failAfter
		}
	}
	if n > 0 {
		if !c.discard {
			c.data.Write(p[:n])
			if c.captureAll {
				c.writeChunks = append(c.writeChunks, append([]byte(nil), p[:n]...))
			}
		}
		if c.failErr != nil {
			c.failAfter -= n
			if c.failAfter <= 0 {
				err = c.failErr
			}
		}
	}
	return n, err
}

func (c *batchTestConn) bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.data.Bytes()...)
}

func (c *batchTestConn) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data.Reset()
	c.writes = 0
	c.writeLens = nil
	c.writeChunks = nil
}

func (c *batchTestConn) clearFailure() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failErr = nil
	c.failAfter = -1
}

type panicWriteNetConn struct {
	writes int
	value  any
}

func (c *panicWriteNetConn) Read([]byte) (int, error)         { return 0, io.EOF }
func (c *panicWriteNetConn) Close() error                     { return nil }
func (c *panicWriteNetConn) LocalAddr() net.Addr              { return batchTestAddr("local") }
func (c *panicWriteNetConn) RemoteAddr() net.Addr             { return batchTestAddr("remote") }
func (c *panicWriteNetConn) SetDeadline(time.Time) error      { return nil }
func (c *panicWriteNetConn) SetReadDeadline(time.Time) error  { return nil }
func (c *panicWriteNetConn) SetWriteDeadline(time.Time) error { return nil }
func (c *panicWriteNetConn) Write([]byte) (int, error) {
	c.writes++
	panic(c.value)
}

func catchBatchPanic(fn func()) (got any) {
	defer func() { got = recover() }()
	fn()
	return nil
}

func newBatchTestClient(conn net.Conn) *Client {
	c := &Client{
		conn:         conn,
		userID:       1001,
		channelIDMap: map[string]uint16{"global": 1003, "cliprdr": 1004, "drdynvc": 1005},
	}
	c.buffReader = c.newReaderFor(conn)
	c.tpktLayer = tpkt.New(c)
	c.x224Layer = x224.New(c.tpktLayer)
	c.mcsLayer = mcs.New(c.x224Layer)
	c.fastPath = fastpath.New(c)
	return c
}

func batchTestData(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*37 + 11)
	}
	return b
}

func firstDiff(got, want []byte) string {
	n := min(len(got), len(want))
	for i := 0; i < n; i++ {
		if got[i] != want[i] {
			return fmt.Sprintf("first difference at byte %d: got %#x want %#x", i, got[i], want[i])
		}
	}
	if len(got) != len(want) {
		return fmt.Sprintf("length mismatch: got %d want %d", len(got), len(want))
	}
	return "equal"
}

// refSVCFrame independently builds one TPKT + X.224 Data + MCS SendDataRequest
// + SVC header + optional prefix + payload frame, matching the protocol layout.
func refSVCFrame(userID, channelID uint16, totalLen, flags uint32, prefix, payload []byte) []byte {
	pduLen := 8 + len(prefix) + len(payload)
	mcsHdr := make([]byte, 0, 8)
	mcsHdr = append(mcsHdr, byte(mcs.SendDataRequest<<2))
	init := userID - 1001
	mcsHdr = append(mcsHdr, byte(init>>8), byte(init))
	mcsHdr = append(mcsHdr, byte(channelID>>8), byte(channelID))
	mcsHdr = append(mcsHdr, 0x70)
	if pduLen > 0x7f {
		v := uint16(pduLen) | 0x8000
		mcsHdr = append(mcsHdr, byte(v>>8), byte(v))
	} else {
		mcsHdr = append(mcsHdr, byte(pduLen))
	}
	total := 4 + 3 + len(mcsHdr) + pduLen
	out := make([]byte, 0, total)
	out = append(out, 0x03, 0x00, byte(total>>8), byte(total))
	out = append(out, 0x02, 0xF0, 0x80)
	out = append(out, mcsHdr...)
	var svcHdr [8]byte
	binary.LittleEndian.PutUint32(svcHdr[0:4], totalLen)
	binary.LittleEndian.PutUint32(svcHdr[4:8], flags)
	out = append(out, svcHdr[:]...)
	out = append(out, prefix...)
	out = append(out, payload...)
	return out
}

func refSendChannelWire(userID, channelID uint16, data []byte, chunkSize int, show bool) []byte {
	var base uint32
	if show {
		base |= uint32(ChannelFlagShowProtocol)
	}
	var out []byte
	for off := 0; off == 0 || off < len(data); off += chunkSize {
		end := min(off+chunkSize, len(data))
		flags := base
		if off == 0 {
			flags |= uint32(ChannelFlagFirst)
		}
		if end == len(data) {
			flags |= uint32(ChannelFlagLast)
		}
		out = append(out, refSVCFrame(userID, channelID, uint32(len(data)), flags, nil, data[off:end])...)
		if len(data) == 0 {
			break
		}
	}
	return out
}

func refSendDynamicWire(userID, drdynvcCh uint16, dynCh uint32, data []byte, vcChunk int) []byte {
	room := vcChunk - 8
	if len(data) <= room {
		var hdr [10]byte
		hn := drdynvc.EncodeDataHeader(&hdr, dynCh)
		return refSVCFrame(userID, drdynvcCh, uint32(hn+len(data)), uint32(ChannelFlagFirst|ChannelFlagLast), hdr[:hn], data)
	}
	var out []byte
	first := true
	for len(data) > 0 {
		var hdr [10]byte
		var hn int
		if first {
			hdr[0] = byte(2 | (2 << 2) | (uint8(drdynvc.CmdDataFirst) << 4))
			binary.LittleEndian.PutUint32(hdr[1:5], dynCh)
			binary.LittleEndian.PutUint32(hdr[5:9], uint32(len(data)))
			hn = 9
		} else {
			hn = drdynvc.EncodeDataHeader(&hdr, dynCh)
		}
		n := min(len(data), room-hn)
		out = append(out, refSVCFrame(userID, drdynvcCh, uint32(hn+n), uint32(ChannelFlagFirst|ChannelFlagLast), hdr[:hn], data[:n])...)
		data = data[n:]
		first = false
	}
	return out
}

type decodedSVCFrame struct {
	userID    uint16
	channelID uint16
	totalLen  uint32
	flags     uint32
	body      []byte
}

func decodeSVCWire(t *testing.T, wire []byte) []decodedSVCFrame {
	t.Helper()
	var frames []decodedSVCFrame
	for off := 0; off < len(wire); {
		if len(wire)-off < 4 {
			t.Fatalf("trailing %d bytes at offset %d", len(wire)-off, off)
		}
		if wire[off] != 0x03 || wire[off+1] != 0x00 {
			t.Fatalf("bad TPKT version/reserved at offset %d: % x", off, wire[off:off+min(8, len(wire)-off)])
		}
		total := int(binary.BigEndian.Uint16(wire[off+2 : off+4]))
		if total < 4 || off+total > len(wire) {
			t.Fatalf("bad TPKT length %d at offset %d (remaining %d)", total, off, len(wire)-off)
		}
		frame := wire[off : off+total]
		off += total
		if len(frame) < 4+3+7+8 {
			t.Fatalf("short TPKT frame %d bytes", len(frame))
		}
		if frame[4] != 0x02 || frame[5] != 0xF0 || frame[6] != 0x80 {
			t.Fatalf("bad X.224 Data header: % x", frame[4:7])
		}
		m := frame[7:]
		if m[0] != byte(mcs.SendDataRequest<<2) {
			t.Fatalf("bad MCS SendDataRequest type %#x", m[0])
		}
		init := binary.BigEndian.Uint16(m[1:3]) + 1001
		channelID := binary.BigEndian.Uint16(m[3:5])
		if m[5] != 0x70 {
			t.Fatalf("bad MCS magic %#x", m[5])
		}
		var hdrLen, payloadLen int
		switch {
		case m[6]&0x80 == 0:
			hdrLen = 7
			payloadLen = int(m[6])
		case m[6]&0xC0 == 0x80:
			if len(m) < 8 {
				t.Fatalf("short MCS 2-byte length header")
			}
			hdrLen = 8
			payloadLen = int(m[6]&0x3F)<<8 | int(m[7])
		default:
			t.Fatalf("unexpected fragmented MCS PER length %#x", m[6])
		}
		if hdrLen+payloadLen != len(m) {
			t.Fatalf("MCS length mismatch: hdr=%d declared=%d framePayload=%d", hdrLen, payloadLen, len(m))
		}
		body := m[hdrLen : hdrLen+payloadLen]
		if len(body) < 8 {
			t.Fatalf("short SVC body %d bytes", len(body))
		}
		frames = append(frames, decodedSVCFrame{
			userID:    init,
			channelID: channelID,
			totalLen:  binary.LittleEndian.Uint32(body[0:4]),
			flags:     binary.LittleEndian.Uint32(body[4:8]),
			body:      body[8:],
		})
	}
	return frames
}

func checkStaticFrames(t *testing.T, frames []decodedSVCFrame, userID, channelID uint16, want []byte, chunkSize int, show bool) {
	t.Helper()
	wantFrames := 1
	if len(want) > 0 {
		wantFrames = (len(want) + chunkSize - 1) / chunkSize
	}
	if len(frames) != wantFrames {
		t.Fatalf("frame count %d, want %d", len(frames), wantFrames)
	}
	var got []byte
	for i, f := range frames {
		if f.userID != userID || f.channelID != channelID {
			t.Fatalf("frame %d routed to user %d channel %d, want %d/%d", i, f.userID, f.channelID, userID, channelID)
		}
		if f.totalLen != uint32(len(want)) {
			t.Fatalf("frame %d totalLen %d, want %d", i, f.totalLen, len(want))
		}
		wantFlags := uint32(0)
		if show {
			wantFlags |= uint32(ChannelFlagShowProtocol)
		}
		if i == 0 {
			wantFlags |= uint32(ChannelFlagFirst)
		}
		if i == len(frames)-1 {
			wantFlags |= uint32(ChannelFlagLast)
		}
		if f.flags != wantFlags {
			t.Fatalf("frame %d flags %#x, want %#x", i, f.flags, wantFlags)
		}
		if i < len(frames)-1 && len(f.body) != chunkSize {
			t.Fatalf("frame %d chunk len %d, want %d", i, len(f.body), chunkSize)
		}
		got = append(got, f.body...)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("reassembled payload mismatch: %s", firstDiff(got, want))
	}
}

func checkDynamicFrames(t *testing.T, frames []decodedSVCFrame, userID, drdynvcCh uint16, dynCh uint32, want []byte) {
	t.Helper()
	var got []byte
	for i, f := range frames {
		if f.userID != userID || f.channelID != drdynvcCh {
			t.Fatalf("frame %d routed to user %d channel %d, want %d/%d", i, f.userID, f.channelID, userID, drdynvcCh)
		}
		if f.flags != uint32(ChannelFlagFirst|ChannelFlagLast) {
			t.Fatalf("DVC fragment %d static flags %#x, want First|Last", i, f.flags)
		}
		if f.totalLen != uint32(len(f.body)) {
			t.Fatalf("DVC fragment %d totalLen %d, want body len %d", i, f.totalLen, len(f.body))
		}
		if len(f.body) < 2 {
			t.Fatalf("DVC fragment %d too short: %d", i, len(f.body))
		}
		var hdr drdynvc.Header
		hdr.Deserialize(f.body[0])
		ch, rem, err := drdynvc.ReadChannelID(f.body[1:], hdr.CbChID)
		if err != nil {
			t.Fatalf("DVC fragment %d channel ID: %v", i, err)
		}
		if ch != dynCh {
			t.Fatalf("DVC fragment %d channel %d, want %d", i, ch, dynCh)
		}
		if len(frames) > 1 && i == 0 {
			if hdr.Cmd != drdynvc.CmdDataFirst || hdr.CbChID != 2 || hdr.Sp != 2 {
				t.Fatalf("first DVC fragment header = %+v, want DataFirst cbChID=2 sp=2", hdr)
			}
			if len(rem) < 4 {
				t.Fatalf("first DVC fragment missing total length")
			}
			total := binary.LittleEndian.Uint32(rem[:4])
			if int(total) != len(want) {
				t.Fatalf("DVC DataFirst length %d, want %d", total, len(want))
			}
			rem = rem[4:]
		} else {
			if hdr.Cmd != drdynvc.CmdData || hdr.Sp != 0 {
				t.Fatalf("DVC fragment %d header = %+v, want Data sp=0", i, hdr)
			}
		}
		got = append(got, rem...)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("reassembled DVC payload mismatch: %s", firstDiff(got, want))
	}
}

var batchGoldenSizes = []int{0, 1, 100, 1599, 1600, 1601, 3200, 16384, 262144, 1048576}

func TestBatchWireGoldenSendChannel(t *testing.T) {
	const limit = 256 << 10
	for _, size := range batchGoldenSizes {
		t.Run(fmt.Sprintf("size_%d", size), func(t *testing.T) {
			conn := newBatchTestConn()
			c := newBatchTestClient(conn)
			data := batchTestData(size)
			if err := c.SendChannel("cliprdr", data); err != nil {
				t.Fatalf("SendChannel: %v", err)
			}
			got := conn.bytes()
			want := refSendChannelWire(1001, 1004, data, channelChunkLength, true)
			if !bytes.Equal(got, want) {
				t.Fatalf("wire bytes differ from per-chunk framing: %s", firstDiff(got, want))
			}
			frames := decodeSVCWire(t, got)
			checkStaticFrames(t, frames, 1001, 1004, data, channelChunkLength, true)
			for i, n := range conn.writeLens {
				if n > limit {
					t.Fatalf("write %d length %d exceeds batch limit %d", i, n, limit)
				}
			}
			if size == 0 || size == 1 || size == 100 || size == 16384 {
				if conn.writes != 1 {
					t.Fatalf("small/non-boundary send used %d writes, want 1", conn.writes)
				}
			}
			if size == 262144 && conn.writes != 2 {
				t.Fatalf("256KiB send used %d writes, want 2", conn.writes)
			}
			if size == 1048576 && conn.writes != 5 {
				t.Fatalf("1MiB send used %d writes, want 5", conn.writes)
			}
		})
	}
}

func TestBatchWireGoldenSendChannelNoShowProtocol(t *testing.T) {
	data := batchTestData(5000)
	conn := newBatchTestConn()
	c := newBatchTestClient(conn)
	if err := c.SendChannel("drdynvc", data); err != nil {
		t.Fatalf("SendChannel: %v", err)
	}
	got := conn.bytes()
	want := refSendChannelWire(1001, 1005, data, channelChunkLength, false)
	if !bytes.Equal(got, want) {
		t.Fatalf("wire bytes differ: %s", firstDiff(got, want))
	}
	frames := decodeSVCWire(t, got)
	checkStaticFrames(t, frames, 1001, 1005, data, channelChunkLength, false)
	for _, f := range frames {
		if f.flags&uint32(ChannelFlagShowProtocol) != 0 {
			t.Fatalf("drdynvc frame unexpectedly has ShowProtocol: %#x", f.flags)
		}
	}
}

func TestBatchWireGoldenSendDRDYNVC(t *testing.T) {
	for _, size := range batchGoldenSizes {
		t.Run(fmt.Sprintf("size_%d", size), func(t *testing.T) {
			conn := newBatchTestConn()
			c := newBatchTestClient(conn)
			h := NewDisplayControlHandler(c)
			h.Initialize(1005)
			data := batchTestData(size)
			if err := h.sendDRDYNVC(data); err != nil {
				t.Fatalf("sendDRDYNVC: %v", err)
			}
			got := conn.bytes()
			want := refSendChannelWire(1001, 1005, data, channelChunkLength, false)
			if !bytes.Equal(got, want) {
				t.Fatalf("wire bytes differ from per-chunk framing: %s", firstDiff(got, want))
			}
			frames := decodeSVCWire(t, got)
			checkStaticFrames(t, frames, 1001, 1005, data, channelChunkLength, false)
			for _, n := range conn.writeLens {
				if n > 256<<10 {
					t.Fatalf("write length %d exceeds 256KiB batch limit", n)
				}
			}
		})
	}
}

func TestBatchWireGoldenSendDynamic(t *testing.T) {
	for _, dynCh := range []uint32{5, 0x1234, 0x01020304} {
		sizes := batchGoldenSizes
		if dynCh != 5 {
			sizes = []int{0, 1, 100, 1599, 1600, 3200, 16384}
		}
		for _, size := range sizes {
			t.Run(fmt.Sprintf("ch_%x_size_%d", dynCh, size), func(t *testing.T) {
				conn := newBatchTestConn()
				c := newBatchTestClient(conn)
				h := NewDisplayControlHandler(c)
				h.Initialize(1005)
				data := batchTestData(size)
				if err := h.sendDynamic(dynCh, data); err != nil {
					t.Fatalf("sendDynamic: %v", err)
				}
				got := conn.bytes()
				want := refSendDynamicWire(1001, 1005, dynCh, data, channelChunkLength)
				if !bytes.Equal(got, want) {
					t.Fatalf("wire bytes differ from per-chunk framing: %s", firstDiff(got, want))
				}
				frames := decodeSVCWire(t, got)
				checkDynamicFrames(t, frames, 1001, 1005, dynCh, data)
				for _, n := range conn.writeLens {
					if n > 256<<10 {
						t.Fatalf("write length %d exceeds 256KiB batch limit", n)
					}
				}
			})
		}
	}
}

func TestBatchCustomVCChunkSizes(t *testing.T) {
	clamp := func(n int) int {
		if n < channelChunkLength {
			return channelChunkLength
		}
		if n > 16256 {
			return 16256
		}
		return n
	}
	cases := []struct {
		name       string
		serverSize int
	}{
		{"unset_defaults_1600", 0},
		{"smaller_clamps_1600", 100},
		{"exact_1600", 1600},
		{"custom_4096", 4096},
		{"max_16256", 16256},
		{"oversized_clamps_16256", 65535},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eff := clamp(tc.serverSize)
			data := batchTestData(40000)

			// SendChannel
			conn := newBatchTestConn()
			c := newBatchTestClient(conn)
			c.serverVCChunkSize = tc.serverSize
			if err := c.SendChannel("cliprdr", data); err != nil {
				t.Fatalf("SendChannel: %v", err)
			}
			got := conn.bytes()
			want := refSendChannelWire(1001, 1004, data, eff, true)
			if !bytes.Equal(got, want) {
				t.Fatalf("SendChannel wire differs: %s", firstDiff(got, want))
			}
			checkStaticFrames(t, decodeSVCWire(t, got), 1001, 1004, data, eff, true)

			// sendDRDYNVC
			conn = newBatchTestConn()
			c = newBatchTestClient(conn)
			c.serverVCChunkSize = tc.serverSize
			h := NewDisplayControlHandler(c)
			h.Initialize(1005)
			if err := h.sendDRDYNVC(data); err != nil {
				t.Fatalf("sendDRDYNVC: %v", err)
			}
			got = conn.bytes()
			want = refSendChannelWire(1001, 1005, data, eff, false)
			if !bytes.Equal(got, want) {
				t.Fatalf("sendDRDYNVC wire differs: %s", firstDiff(got, want))
			}

			// sendDynamic
			conn = newBatchTestConn()
			c = newBatchTestClient(conn)
			c.serverVCChunkSize = tc.serverSize
			h = NewDisplayControlHandler(c)
			h.Initialize(1005)
			if err := h.sendDynamic(5, data); err != nil {
				t.Fatalf("sendDynamic: %v", err)
			}
			got = conn.bytes()
			want = refSendDynamicWire(1001, 1005, 5, data, eff)
			if !bytes.Equal(got, want) {
				t.Fatalf("sendDynamic wire differs: %s", firstDiff(got, want))
			}
			checkDynamicFrames(t, decodeSVCWire(t, got), 1001, 1005, 5, data)
		})
	}
}

func TestBatchReusesBufferAcrossCalls(t *testing.T) {
	conn := newBatchTestConn()
	c := newBatchTestClient(conn)
	big := batchTestData(262144)
	if err := c.SendChannel("cliprdr", big); err != nil {
		t.Fatalf("big SendChannel: %v", err)
	}
	conn.reset()
	small := batchTestData(4096)
	if err := c.SendChannel("cliprdr", small); err != nil {
		t.Fatalf("small SendChannel: %v", err)
	}
	got := conn.bytes()
	want := refSendChannelWire(1001, 1004, small, channelChunkLength, true)
	if !bytes.Equal(got, want) {
		t.Fatalf("wire after big send differs: %s", firstDiff(got, want))
	}
	if conn.writes != 1 {
		t.Fatalf("small send after big send used %d writes, want 1", conn.writes)
	}
}

func TestBatchShortWrites(t *testing.T) {
	data := batchTestData(5000)
	t.Run("SendChannel", func(t *testing.T) {
		conn := newBatchTestConn()
		conn.maxPerWrite = 13
		c := newBatchTestClient(conn)
		if err := c.SendChannel("cliprdr", data); err != nil {
			t.Fatalf("SendChannel: %v", err)
		}
		got := conn.bytes()
		want := refSendChannelWire(1001, 1004, data, channelChunkLength, true)
		if !bytes.Equal(got, want) {
			t.Fatalf("short-write wire differs: %s", firstDiff(got, want))
		}
		if conn.writes <= 10 {
			t.Fatalf("expected many short writes, got %d", conn.writes)
		}
	})
	t.Run("sendDRDYNVC", func(t *testing.T) {
		conn := newBatchTestConn()
		conn.maxPerWrite = 13
		c := newBatchTestClient(conn)
		h := NewDisplayControlHandler(c)
		h.Initialize(1005)
		if err := h.sendDRDYNVC(data); err != nil {
			t.Fatalf("sendDRDYNVC: %v", err)
		}
		got := conn.bytes()
		want := refSendChannelWire(1001, 1005, data, channelChunkLength, false)
		if !bytes.Equal(got, want) {
			t.Fatalf("short-write wire differs: %s", firstDiff(got, want))
		}
	})
	t.Run("sendDynamic", func(t *testing.T) {
		conn := newBatchTestConn()
		conn.maxPerWrite = 13
		c := newBatchTestClient(conn)
		h := NewDisplayControlHandler(c)
		h.Initialize(1005)
		if err := h.sendDynamic(5, data); err != nil {
			t.Fatalf("sendDynamic: %v", err)
		}
		got := conn.bytes()
		want := refSendDynamicWire(1001, 1005, 5, data, channelChunkLength)
		if !bytes.Equal(got, want) {
			t.Fatalf("short-write wire differs: %s", firstDiff(got, want))
		}
	})
}

func TestBatchWriteErrorResetsState(t *testing.T) {
	t.Run("error_during_batch_flush", func(t *testing.T) {
		conn := newBatchTestConn()
		conn.failErr = io.ErrClosedPipe
		conn.failAfter = 1000
		c := newBatchTestClient(conn)
		err := c.SendChannel("cliprdr", batchTestData(1<<20))
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("SendChannel error = %v, want io.ErrClosedPipe", err)
		}
		conn.clearFailure()
		conn.reset()
		fresh := batchTestData(3000)
		if err := c.SendChannel("cliprdr", fresh); err != nil {
			t.Fatalf("SendChannel after error: %v", err)
		}
		got := conn.bytes()
		want := refSendChannelWire(1001, 1004, fresh, channelChunkLength, true)
		if !bytes.Equal(got, want) {
			t.Fatalf("wire after error differs: %s", firstDiff(got, want))
		}
		conn.reset()
		single := batchTestData(32)
		if err := c.SendChannel("cliprdr", single); err != nil {
			t.Fatalf("single-chunk SendChannel after error: %v", err)
		}
		got = conn.bytes()
		want = refSendChannelWire(1001, 1004, single, channelChunkLength, true)
		if !bytes.Equal(got, want) {
			t.Fatalf("single-chunk wire after error differs: %s", firstDiff(got, want))
		}
	})
	t.Run("error_during_final_flush", func(t *testing.T) {
		conn := newBatchTestConn()
		payload := batchTestData(262144)
		// Let the first full batch (161 full 1600-byte chunks) succeed, then
		// fail inside the final flush.
		firstBatch := 161 * 1623
		conn.failErr = io.ErrClosedPipe
		conn.failAfter = firstBatch + 100
		c := newBatchTestClient(conn)
		err := c.SendChannel("cliprdr", payload)
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("SendChannel error = %v, want io.ErrClosedPipe", err)
		}
		conn.clearFailure()
		conn.reset()
		fresh := batchTestData(4096)
		if err := c.SendChannel("cliprdr", fresh); err != nil {
			t.Fatalf("SendChannel after final-flush error: %v", err)
		}
		got := conn.bytes()
		want := refSendChannelWire(1001, 1004, fresh, channelChunkLength, true)
		if !bytes.Equal(got, want) {
			t.Fatalf("wire after final-flush error differs: %s", firstDiff(got, want))
		}
	})
	t.Run("dynamic_error_resets_state", func(t *testing.T) {
		conn := newBatchTestConn()
		conn.failErr = io.ErrClosedPipe
		conn.failAfter = 500
		c := newBatchTestClient(conn)
		h := NewDisplayControlHandler(c)
		h.Initialize(1005)
		err := h.sendDynamic(5, batchTestData(262144))
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("sendDynamic error = %v, want io.ErrClosedPipe", err)
		}
		conn.clearFailure()
		conn.reset()
		fresh := batchTestData(2048)
		if err := h.sendDynamic(5, fresh); err != nil {
			t.Fatalf("sendDynamic after error: %v", err)
		}
		got := conn.bytes()
		want := refSendDynamicWire(1001, 1005, 5, fresh, channelChunkLength)
		if !bytes.Equal(got, want) {
			t.Fatalf("wire after dynamic error differs: %s", firstDiff(got, want))
		}
	})
}

func TestBatchConcurrentCallers(t *testing.T) {
	conn := newBatchTestConn()
	conn.captureAll = true
	c := newBatchTestClient(conn)
	h := NewDisplayControlHandler(c)
	h.Initialize(1005)

	payloadA := batchTestData(20000)
	payloadB := batchTestData(18000)
	payloadC := batchTestData(16000)
	input := []byte{0x20, 0x00, 0x08, 0x64, 0x00, 0x64, 0x00}

	var wg sync.WaitGroup
	errCh := make(chan error, 128)
	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				if err := c.SendChannel("cliprdr", payloadA); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 10 {
			if err := h.sendDRDYNVC(payloadB); err != nil {
				errCh <- err
				return
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 10 {
			if err := h.sendDynamic(5, payloadC); err != nil {
				errCh <- err
				return
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 50 {
			if err := c.SendInputEvents(1, input); err != nil {
				errCh <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent send error: %v", err)
	}

	conn.mu.Lock()
	chunks := append([][]byte(nil), conn.writeChunks...)
	conn.mu.Unlock()
	if len(chunks) == 0 {
		t.Fatal("no writes captured")
	}
	for i, chunk := range chunks {
		if len(chunk) == 0 {
			t.Fatalf("write %d is empty", i)
		}
		if chunk[0] != 0x03 {
			continue // fast-path input PDU
		}
		frames := decodeSVCWire(t, chunk)
		for _, f := range frames {
			if f.channelID != 1004 && f.channelID != 1005 {
				t.Fatalf("write %d routed to unexpected channel %d", i, f.channelID)
			}
		}
	}
}

func TestBatchPanicReleasesTransportLock(t *testing.T) {
	fresh := batchTestData(3000)
	cases := []struct {
		name   string
		size   int
		sender func(c *Client) func([]byte) error
		want   func([]byte) []byte
	}{
		{
			name: "SendChannel_final_flush",
			size: 3000,
			sender: func(c *Client) func([]byte) error {
				return func(d []byte) error { return c.SendChannel("cliprdr", d) }
			},
			want: func(d []byte) []byte { return refSendChannelWire(1001, 1004, d, channelChunkLength, true) },
		},
		{
			name: "SendChannel_auto_flush",
			size: 1 << 20,
			sender: func(c *Client) func([]byte) error {
				return func(d []byte) error { return c.SendChannel("cliprdr", d) }
			},
			want: func(d []byte) []byte { return refSendChannelWire(1001, 1004, d, channelChunkLength, true) },
		},
		{
			name: "sendDRDYNVC_auto_flush",
			size: 1 << 20,
			sender: func(c *Client) func([]byte) error {
				h := NewDisplayControlHandler(c)
				h.Initialize(1005)
				return h.sendDRDYNVC
			},
			want: func(d []byte) []byte { return refSendChannelWire(1001, 1005, d, channelChunkLength, false) },
		},
		{
			name: "sendDynamic_final_flush",
			size: 5000,
			sender: func(c *Client) func([]byte) error {
				h := NewDisplayControlHandler(c)
				h.Initialize(1005)
				return func(d []byte) error { return h.sendDynamic(5, d) }
			},
			want: func(d []byte) []byte { return refSendDynamicWire(1001, 1005, 5, d, channelChunkLength) },
		},
		{
			name: "sendDynamic_auto_flush",
			size: 262144,
			sender: func(c *Client) func([]byte) error {
				h := NewDisplayControlHandler(c)
				h.Initialize(1005)
				return func(d []byte) error { return h.sendDynamic(5, d) }
			},
			want: func(d []byte) []byte { return refSendDynamicWire(1001, 1005, 5, d, channelChunkLength) },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pw := &panicWriteNetConn{value: "write panic"}
			c := newBatchTestClient(pw)
			send := tc.sender(c)
			if got := catchBatchPanic(func() { _ = send(batchTestData(tc.size)) }); got != "write panic" {
				t.Fatalf("panic = %v, want write panic", got)
			}
			if pw.writes != 1 {
				t.Fatalf("panic writer writes = %d, want 1", pw.writes)
			}
			// The transmit mutex must have been released on panic: retry through
			// the same client with a healthy writer and verify a clean message.
			good := newBatchTestConn()
			c.conn = good
			if err := send(fresh); err != nil {
				t.Fatalf("send after panic: %v", err)
			}
			if good.writes != 1 {
				t.Fatalf("healthy retry writes = %d, want 1", good.writes)
			}
			got := good.bytes()
			want := tc.want(fresh)
			if !bytes.Equal(got, want) {
				t.Fatalf("wire after panic differs: %s", firstDiff(got, want))
			}
		})
	}
}

func TestBatchSteadyStateZeroAllocs(t *testing.T) {
	cases := []struct {
		name string
		size int
		run  func(c *Client, h *DisplayControlHandler, data []byte) error
	}{
		{"SendChannel64B", 64, func(c *Client, _ *DisplayControlHandler, d []byte) error {
			return c.SendChannel("cliprdr", d)
		}},
		{"SendChannel256KB", 256 << 10, func(c *Client, _ *DisplayControlHandler, d []byte) error {
			return c.SendChannel("cliprdr", d)
		}},
		{"SendDRDYNVC256KB", 256 << 10, func(_ *Client, h *DisplayControlHandler, d []byte) error {
			return h.sendDRDYNVC(d)
		}},
		{"SendDynamic256KB", 256 << 10, func(_ *Client, h *DisplayControlHandler, d []byte) error {
			return h.sendDynamic(5, d)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := &benchLoopConn{}
			c := newBenchRDPClient(conn)
			h := NewDisplayControlHandler(c)
			h.Initialize(1005)
			data := batchTestData(tc.size)
			if err := tc.run(c, h, data); err != nil {
				t.Fatalf("warm-up send: %v", err)
			}
			var runErr error
			allocs := testing.AllocsPerRun(5, func() {
				runErr = tc.run(c, h, data)
			})
			if runErr != nil {
				t.Fatalf("send: %v", runErr)
			}
			if allocs != 0 {
				t.Fatalf("steady-state allocations = %v/op, want 0", allocs)
			}
		})
	}
}

func TestBatchSendChannel16MBBoundedWrites(t *testing.T) {
	const total = 16 << 20
	const limit = 256 << 10
	conn := newBatchTestConn()
	conn.discard = true
	c := newBatchTestClient(conn)
	data := batchTestData(total)
	if err := c.SendChannel("cliprdr", data); err != nil {
		t.Fatalf("SendChannel 16MiB: %v", err)
	}
	// Compute expected frame lengths and write count from the independent
	// per-chunk reference layout without materializing 16 MiB of wire bytes.
	chunks := (total + channelChunkLength - 1) / channelChunkLength
	lastPayload := total - (chunks-1)*channelChunkLength
	fullFrameLen := 4 + 3 + 8 + 8 + channelChunkLength
	lastFrameLen := 4 + 3 + 8 + 8 + lastPayload
	wantBytes := (chunks-1)*fullFrameLen + lastFrameLen
	wantWrites := 0
	used := 0
	for i := 0; i < chunks; i++ {
		frameLen := fullFrameLen
		if i == chunks-1 {
			frameLen = lastFrameLen
		}
		if used > 0 && used+frameLen > limit {
			wantWrites++
			used = 0
		}
		used += frameLen
	}
	if used > 0 {
		wantWrites++
	}
	if conn.writes != wantWrites {
		t.Fatalf("16MiB SendChannel used %d writes, want %d", conn.writes, wantWrites)
	}
	for i, n := range conn.writeLens {
		if n > limit {
			t.Fatalf("write %d length %d exceeds 256KiB cap %d", i, n, limit)
		}
	}
	totalBytes := 0
	for _, n := range conn.writeLens {
		totalBytes += n
	}
	if totalBytes != wantBytes {
		t.Fatalf("16MiB SendChannel wrote %d bytes, want %d", totalBytes, wantBytes)
	}
}
