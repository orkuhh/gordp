package rdp

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	cryptorand "crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"io"
	"math/big"
	"math/rand"
	"net"
	"testing"
	"time"

	"github.com/orkuhh/gordp/protocol/drdynvc"
	"github.com/orkuhh/gordp/protocol/fastpath"
	"github.com/orkuhh/gordp/protocol/mcs"
	"github.com/orkuhh/gordp/protocol/tpkt"
	"github.com/orkuhh/gordp/protocol/x224"
)

// benchLoopConn replays a fixed wire byte stream endlessly on Read and counts/discards Writes.
type benchLoopConn struct {
	stream []byte
	pos    int
	writes int64
	bytesW int64
}

func (c *benchLoopConn) Read(p []byte) (int, error) {
	if len(c.stream) == 0 {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) {
		k := copy(p[n:], c.stream[c.pos:])
		n += k
		c.pos += k
		if c.pos == len(c.stream) {
			c.pos = 0
		}
	}
	return n, nil
}

func (c *benchLoopConn) Write(p []byte) (int, error) {
	c.writes++
	c.bytesW += int64(len(p))
	return len(p), nil
}

func (c *benchLoopConn) Close() error                     { return nil }
func (c *benchLoopConn) LocalAddr() net.Addr              { return benchAddr("local") }
func (c *benchLoopConn) RemoteAddr() net.Addr             { return benchAddr("remote") }
func (c *benchLoopConn) SetDeadline(time.Time) error      { return nil }
func (c *benchLoopConn) SetReadDeadline(time.Time) error  { return nil }
func (c *benchLoopConn) SetWriteDeadline(time.Time) error { return nil }

type benchAddr string

func (a benchAddr) Network() string { return "tcp" }
func (a benchAddr) String() string  { return string(a) }

func newBenchRDPClient(conn net.Conn) *Client {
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

// wrapMCSIndication wraps a static virtual channel payload in TPKT + X.224 Data + MCS SendDataIndication.
func wrapMCSIndication(channelID uint16, payload []byte) []byte {
	var mcsHdr [8]byte
	mcsHdr[0] = byte(mcs.SendDataIndication << 2)
	// Initiator (PER uint16 min 1001 -> 0), ChannelID (PER uint16 min 0), DataPriority/Seg (0x70)
	binary.BigEndian.PutUint16(mcsHdr[1:3], 0)
	binary.BigEndian.PutUint16(mcsHdr[3:5], channelID)
	mcsHdr[5] = 0x70
	hlen := 6
	if len(payload) > 0x7f {
		binary.BigEndian.PutUint16(mcsHdr[6:8], uint16(len(payload))|0x8000)
		hlen = 8
	} else {
		mcsHdr[6] = byte(len(payload))
		hlen = 7
	}
	total := 4 + 3 + hlen + len(payload)
	pkt := make([]byte, total)
	// TPKT
	pkt[0], pkt[1] = 0x03, 0x00
	binary.BigEndian.PutUint16(pkt[2:4], uint16(total))
	// X.224 Data TPDU
	pkt[4], pkt[5], pkt[6] = 0x02, 0xF0, 0x80
	// MCS + payload
	copy(pkt[7:], mcsHdr[:hlen])
	copy(pkt[7+hlen:], payload)
	return pkt
}

// chunkStaticVC splits a channel PDU into 1600-byte static VC chunks (MS-RDPBCGR 3.1.5.2.1),
// each wrapped in TPKT+X224+MCS SendDataIndication, returning concatenated wire bytes and chunk count.
func chunkStaticVC(channelID uint16, pdu []byte, chunkSize int) ([]byte, int) {
	var wire []byte
	chunks := 0
	for off := 0; off == 0 || off < len(pdu); off += chunkSize {
		end := min(off+chunkSize, len(pdu))
		var flags ChannelFlag
		if off == 0 {
			flags |= ChannelFlagFirst
		}
		if end == len(pdu) {
			flags |= ChannelFlagLast
		}
		vc := make([]byte, 8+(end-off))
		binary.LittleEndian.PutUint32(vc[0:4], uint32(len(pdu)))
		binary.LittleEndian.PutUint32(vc[4:8], uint32(flags))
		copy(vc[8:], pdu[off:end])
		wire = append(wire, wrapMCSIndication(channelID, vc)...)
		chunks++
		if len(pdu) == 0 {
			break
		}
	}
	return wire, chunks
}

// buildDRDYNVCPieces splits a dynamic channel payload into DYNVC_DATA_FIRST + DYNVC_DATA pieces
// sized so each fits within a single static VC chunk (mimicking Windows RDS server framing).
func buildDRDYNVCPieces(dynChID uint32, msg []byte, pieceSize int) [][]byte {
	if len(msg) <= pieceSize {
		hdr := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdData}
		p := make([]byte, 2+len(msg))
		p[0], p[1] = hdr.Serialize(), byte(dynChID)
		copy(p[2:], msg)
		return [][]byte{p}
	}
	var pieces [][]byte
	first := true
	for off := 0; off < len(msg); {
		if first {
			hdr := drdynvc.Header{CbChID: 0, Sp: 2, Cmd: drdynvc.CmdDataFirst}
			n := min(pieceSize-6, len(msg)-off)
			p := make([]byte, 6+n)
			p[0], p[1] = hdr.Serialize(), byte(dynChID)
			binary.LittleEndian.PutUint32(p[2:6], uint32(len(msg)))
			copy(p[6:], msg[off:off+n])
			pieces = append(pieces, p)
			off += n
			first = false
		} else {
			hdr := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdData}
			n := min(pieceSize-2, len(msg)-off)
			p := make([]byte, 2+n)
			p[0], p[1] = hdr.Serialize(), byte(dynChID)
			copy(p[2:], msg[off:off+n])
			pieces = append(pieces, p)
			off += n
		}
	}
	return pieces
}

// makeBenchUILike generates deterministic desktop-PDU-like bytes with runs, repeats, and literals.
func makeBenchUILike(n int, seed int64) []byte {
	rng := rand.New(rand.NewSource(seed))
	out := make([]byte, 0, n)
	for len(out) < n {
		switch rng.Intn(4) {
		case 0:
			px := [4]byte{byte(rng.Intn(256)), byte(rng.Intn(256)), byte(rng.Intn(256)), 0xff}
			reps := 4 + rng.Intn(160)
			for range reps {
				out = append(out, px[:]...)
			}
		case 1:
			if len(out) > 64 {
				src := len(out) - 1 - rng.Intn(min(len(out)-1, 32000))
				l := 4 + rng.Intn(400)
				for k := 0; k < l && src+k < len(out); k++ {
					out = append(out, out[src+k])
				}
			}
		default:
			l := 1 + rng.Intn(32)
			for range l {
				out = append(out, byte(rng.Intn(256)))
			}
		}
	}
	return out[:n]
}

// Minimal deterministic ZGFX encoder for realistic compressed EGFX benchmarks.
type zgfxBitWriter struct {
	b    []byte
	acc  uint64
	nacc uint
}

func (w *zgfxBitWriter) put(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		w.acc = w.acc<<1 | uint64(v>>uint(i)&1)
		if w.nacc++; w.nacc == 8 {
			w.b = append(w.b, byte(w.acc))
			w.acc, w.nacc = 0, 0
		}
	}
}

func (w *zgfxBitWriter) finish() []byte {
	pad := 0
	if w.nacc > 0 {
		pad = int(8 - w.nacc)
		w.b = append(w.b, byte(w.acc<<(8-w.nacc)))
	}
	return append(w.b, byte(pad))
}

type zgfxMatchTok struct {
	prefixLen  int
	prefixCode uint32
	valueBits  int
	valueBase  uint32
}

var benchZgfxMatchTokens = [...]zgfxMatchTok{
	{5, 17, 5, 0},
	{5, 18, 7, 32},
	{5, 19, 9, 160},
	{5, 20, 10, 672},
	{5, 21, 12, 1696},
	{6, 44, 14, 5792},
	{6, 45, 15, 22176},
	{7, 92, 18, 54944},
}

func encodeBenchZgfxSegment(src []byte, compressed bool) []byte {
	if !compressed {
		return append([]byte{0x04}, src...)
	}
	w := &zgfxBitWriter{}
	head := make(map[uint32]int, len(src)/4)
	for i := 0; i < len(src); {
		bestLen, bestDist := 0, 0
		if i+3 <= len(src) {
			k := uint32(src[i]) | uint32(src[i+1])<<8 | uint32(src[i+2])<<16
			if j, ok := head[k]; ok && i-j > 0 && i-j < 54944 {
				n := 0
				for i+n < len(src) && src[j+n] == src[i+n] && n < 65535 {
					n++
				}
				bestLen, bestDist = n, i-j
			}
			head[k] = i
		}
		if bestLen < 3 {
			w.put(0, 1)
			w.put(uint32(src[i]), 8)
			i++
			continue
		}
		for _, t := range benchZgfxMatchTokens {
			if uint32(bestDist) >= t.valueBase && uint32(bestDist)-t.valueBase < 1<<t.valueBits {
				w.put(t.prefixCode, t.prefixLen)
				w.put(uint32(bestDist)-t.valueBase, t.valueBits)
				break
			}
		}
		n := bestLen
		if n == 3 {
			w.put(0, 1)
		} else {
			m := 0
			for 8<<m <= n {
				m++
			}
			for range m + 1 {
				w.put(1, 1)
			}
			w.put(0, 1)
			w.put(uint32(n-4<<m), m+2)
		}
		for p := i + 1; p < i+n && p+3 <= len(src); p++ {
			head[uint32(src[p])|uint32(src[p+1])<<8|uint32(src[p+2])<<16] = p
		}
		i += n
	}
	return append([]byte{0x24}, w.finish()...)
}

func encodeBenchZgfxMessage(src []byte, compressed bool) []byte {
	const maxSeg = 65000
	if len(src) <= maxSeg {
		return append([]byte{0xe0}, encodeBenchZgfxSegment(src, compressed)...)
	}
	count := (len(src) + maxSeg - 1) / maxSeg
	le := binary.LittleEndian
	msg := []byte{0xe1}
	msg = le.AppendUint16(msg, uint16(count))
	msg = le.AppendUint32(msg, uint32(len(src)))
	for off := 0; off < len(src); off += maxSeg {
		end := min(off+maxSeg, len(src))
		seg := encodeBenchZgfxSegment(src[off:end], compressed)
		msg = le.AppendUint32(msg, uint32(len(seg)))
		msg = append(msg, seg...)
	}
	return msg
}

// BenchmarkWire_TPKT_MCS_DRDYNVC_ZGFX measures the full inbound EGFX wire ingestion path:
// TPKT -> X.224 -> MCS -> static VC chunk reassembly -> DRDYNVC reassembly -> ZGFX decompress.
func BenchmarkWire_TPKT_MCS_DRDYNVC_ZGFX(b *testing.B) {
	cases := []struct {
		name       string
		size       int
		compressed bool
	}{
		{"Small4KB_Raw", 4096, false},
		{"Small4KB_Compressed", 4096, true},
		{"Medium64KB_Compressed", 65000, true},
		{"Large512KB_Multipart", 512 * 1024, true},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			plain := makeBenchUILike(tc.size, int64(tc.size))
			zgfxMsg := encodeBenchZgfxMessage(plain, tc.compressed)
			dynPieces := buildDRDYNVCPieces(5, zgfxMsg, 1590)

			var wire []byte
			totalChunks := 0
			for _, p := range dynPieces {
				w, n := chunkStaticVC(1005, p, channelChunkLength)
				wire = append(wire, w...)
				totalChunks += n
			}

			conn := &benchLoopConn{stream: wire}
			c := newBenchRDPClient(conn)
			var gotLast []byte
			var deliveries int
			c.EnableGraphics(GraphicsHandler{
				Data: func(pdus []byte) {
					gotLast = pdus
					deliveries++
				},
			})
			c.displayControl = NewDisplayControlHandler(c)
			c.displayControl.Initialize(1005)
			c.displayControl.gfxChannelID = 5
			c.AddChannel("drdynvc", func(data []byte) {
				if err := c.displayControl.HandleDRDYNVC(data); err != nil {
					b.Errorf("HandleDRDYNVC: %v", err)
				}
			})
			c.rebuildStaticByID()

			// Sanity-check one full message roundtrip before timing.
			for range totalChunks {
				if _, err := c.getX224Update(); err != nil {
					b.Fatalf("getX224Update: %v", err)
				}
			}
			if deliveries != 1 || !bytes.Equal(gotLast, plain) {
				b.Fatalf("roundtrip mismatch: deliveries=%d got=%d want=%d", deliveries, len(gotLast), len(plain))
			}

			b.SetBytes(int64(len(plain)))
			b.ReportAllocs()
			b.ResetTimer()
			deliveries = 0
			for b.Loop() {
				for range totalChunks {
					if _, err := c.getX224Update(); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.StopTimer()
			if deliveries == 0 {
				b.Fatal("no messages delivered")
			}
		})
	}
}

// BenchmarkWire_DRDYNVC_ZGFX_Direct isolates DRDYNVC multi-chunk reassembly + ZGFX decompression.
func BenchmarkWire_DRDYNVC_ZGFX_Direct(b *testing.B) {
	cases := []struct {
		name       string
		size       int
		compressed bool
	}{
		{"4KB_Compressed", 4096, true},
		{"64KB_Compressed", 65000, true},
		{"512KB_Multipart", 512 * 1024, true},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			plain := makeBenchUILike(tc.size, int64(tc.size+7))
			zgfxMsg := encodeBenchZgfxMessage(plain, tc.compressed)
			pieces := buildDRDYNVCPieces(5, zgfxMsg, 1590)

			c := &Client{}
			var gotLen int
			c.EnableGraphics(GraphicsHandler{
				Data: func(pdus []byte) { gotLen = len(pdus) },
			})
			h := NewDisplayControlHandler(c)
			h.gfxChannelID = 5

			for _, p := range pieces {
				if err := h.HandleDRDYNVC(p); err != nil {
					b.Fatalf("HandleDRDYNVC: %v", err)
				}
			}
			if gotLen != len(plain) {
				b.Fatalf("gotLen=%d want=%d", gotLen, len(plain))
			}

			b.SetBytes(int64(len(plain)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				for _, p := range pieces {
					if err := h.HandleDRDYNVC(p); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

// makeFastPathUpdatePDU frames an uncompressed fast-path update PDU (action=0).
func makeFastPathUpdatePDU(bodyLen int) []byte {
	// Inner TS_FP_UPDATE: [hdr=updateSynchronize(3)][size:2][payload]
	innerLen := 3 + bodyLen
	hdrLen := 2
	if 2+innerLen > 0x7f {
		hdrLen = 3
	}
	total := hdrLen + innerLen
	pkt := make([]byte, total)
	pkt[0] = 0x00 // action=FastPath(0), flags=0
	if hdrLen == 2 {
		pkt[1] = byte(total)
	} else {
		binary.BigEndian.PutUint16(pkt[1:3], uint16(total)|0x8000)
	}
	pkt[hdrLen] = 0x03 // updateSynchronize, single, uncompressed
	binary.LittleEndian.PutUint16(pkt[hdrLen+1:hdrLen+3], uint16(bodyLen))
	return pkt
}

// BenchmarkWire_GetUpdate_FastPath measures the FastPath receive + decompressFastPath loop.
func BenchmarkWire_GetUpdate_FastPath(b *testing.B) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{"Small64B", 64},
		{"Medium4KB", 4096},
		{"Large16KB", 16384},
	} {
		b.Run(tc.name, func(b *testing.B) {
			pkt := makeFastPathUpdatePDU(tc.size)
			conn := &benchLoopConn{stream: pkt}
			c := newBenchRDPClient(conn)

			u, err := c.GetUpdate()
			if err != nil || len(u.Data) != 3+tc.size {
				b.Fatalf("GetUpdate: err=%v len=%d", err, len(u.Data))
			}

			b.SetBytes(int64(len(pkt)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if _, err := c.GetUpdate(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkWire_ReadUpdate_SessionCancelCtx measures ReadUpdate with one
// long-lived session context reused across calls (steady-state client loop).
func BenchmarkWire_ReadUpdate_SessionCancelCtx(b *testing.B) {
	pkt := makeFastPathUpdatePDU(64)
	conn := &benchLoopConn{stream: pkt}
	c := newBenchRDPClient(conn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Two warmups: the first seeds the cancellation-key cache; the second
	// promotes the session context onto the lock-free cached fast path.
	for range 2 {
		if _, err := c.ReadUpdate(ctx); err != nil {
			b.Fatal(err)
		}
	}

	b.SetBytes(int64(len(pkt)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := c.ReadUpdate(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkWire_ReadUpdate_PerCallCancelCtx measures ReadUpdate when the caller
// creates a fresh cancellable context for each call.
func BenchmarkWire_ReadUpdate_PerCallCancelCtx(b *testing.B) {
	pkt := makeFastPathUpdatePDU(64)
	conn := &benchLoopConn{stream: pkt}
	c := newBenchRDPClient(conn)

	b.SetBytes(int64(len(pkt)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ctx, cancel := context.WithCancel(context.Background())
		if _, err := c.ReadUpdate(ctx); err != nil {
			b.Fatal(err)
		}
		cancel()
	}
}

// BenchmarkWire_ReadUpdate_Background measures ReadUpdate with
// context.Background (no cancellation watcher).
func BenchmarkWire_ReadUpdate_Background(b *testing.B) {
	pkt := makeFastPathUpdatePDU(64)
	conn := &benchLoopConn{stream: pkt}
	c := newBenchRDPClient(conn)
	ctx := context.Background()

	if _, err := c.ReadUpdate(ctx); err != nil {
		b.Fatal(err)
	}

	b.SetBytes(int64(len(pkt)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := c.ReadUpdate(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkWire_SendInputEvents measures FastPath input framing and write allocations.
func BenchmarkWire_SendInputEvents(b *testing.B) {
	cases := []struct {
		name      string
		numEvents int
		evSize    int
	}{
		{"SingleMove7B", 1, 7},
		{"Burst16Events", 16, 7},
		{"Burst255Events", 255, 2},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			conn := &benchLoopConn{}
			c := newBenchRDPClient(conn)
			payload := bytes.Repeat([]byte{0x20, 0x00, 0x08, 0x64, 0x00, 0x64, 0x00}, (tc.numEvents*tc.evSize+6)/7)[:tc.numEvents*tc.evSize]

			if err := c.SendInputEvents(tc.numEvents, payload); err != nil {
				b.Fatal(err)
			}
			conn.writes, conn.bytesW = 0, 0

			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if err := c.SendInputEvents(tc.numEvents, payload); err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(conn.writes)/float64(b.N), "writes/op")
		})
	}
}

// BenchmarkWire_SendChannel measures static virtual channel chunking + MCS/X224/TPKT framing.
func BenchmarkWire_SendChannel(b *testing.B) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{"Small64B", 64},
		{"Medium16KB", 16 * 1024},
		{"Upload256KB", 256 * 1024},
	} {
		b.Run(tc.name, func(b *testing.B) {
			conn := &benchLoopConn{}
			c := newBenchRDPClient(conn)
			payload := makeBenchUILike(tc.size, 42)

			if err := c.SendChannel("cliprdr", payload); err != nil {
				b.Fatal(err)
			}
			conn.writes, conn.bytesW = 0, 0

			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if err := c.SendChannel("cliprdr", payload); err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(conn.writes)/float64(b.N), "writes/op")
		})
	}
}

// BenchmarkWire_SendGraphicsFrameAck measures sending a 20-byte EGFX FrameAck over DRDYNVC.
func BenchmarkWire_SendGraphicsFrameAck(b *testing.B) {
	conn := &benchLoopConn{}
	c := newBenchRDPClient(conn)
	c.EnableGraphics(GraphicsHandler{})
	c.displayControl = NewDisplayControlHandler(c)
	c.displayControl.Initialize(1005)
	c.displayControl.gfxChannelID = 5

	ack := make([]byte, 20)
	binary.LittleEndian.PutUint16(ack[0:2], 0x000d)
	binary.LittleEndian.PutUint32(ack[4:8], 20)
	if err := c.SendGraphics(ack); err != nil {
		b.Fatal(err)
	}
	conn.writes, conn.bytesW = 0, 0

	b.SetBytes(int64(len(ack)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := c.SendGraphics(ack); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(conn.writes)/float64(b.N), "writes/op")
}

// BenchmarkWire_GraphicsPoolDataPtr verifies zero-alloc PoolDataPtr + PutGraphicsBufPtr handoff.
func BenchmarkWire_GraphicsPoolDataPtr(b *testing.B) {
	plain := makeBenchUILike(4096, 99)
	msg := encodeBenchZgfxMessage(plain, false)
	c := &Client{}
	c.EnableGraphics(GraphicsHandler{
		PoolDataPtr: func(pdus *[]byte) {
			PutGraphicsBufPtr(pdus)
		},
	})
	g := c.graphics
	if err := g.receive(msg); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(plain)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := g.receive(msg); err != nil {
			b.Fatal(err)
		}
	}
}

// benchWriteCounter wraps a net.Conn and counts application Write calls so
// benchmarks can report writes/op alongside latency and throughput.
type benchWriteCounter struct {
	net.Conn
	writes int64
	bytes  int64
}

func (c *benchWriteCounter) Write(p []byte) (int, error) {
	c.writes++
	c.bytes += int64(len(p))
	return c.Conn.Write(p)
}

// newBenchSelfSignedTLS builds an in-memory server TLS config for loopback
// benchmarks (ECDSA P-256, TLS 1.2 as RDP negotiates).
func newBenchSelfSignedTLS(tb testing.TB) *tls.Config {
	tb.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), cryptorand.Reader)
	if err != nil {
		tb.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "gordp-bench"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(cryptorand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		tb.Fatalf("create certificate: %v", err)
	}
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}},
		MinVersion:   tls.VersionTLS12,
		MaxVersion:   tls.VersionTLS12,
	}
}

// newBenchLoopbackConn opens a loopback TCP connection (TCP_NODELAY enabled on
// both ends), optionally wrapped in TLS, with a server goroutine draining all
// writes so the benchmark measures the client outbound path.
func newBenchLoopbackConn(tb testing.TB, useTLS bool) (*benchWriteCounter, func()) {
	tb.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatalf("listen: %v", err)
	}
	var serverTLS *tls.Config
	if useTLS {
		serverTLS = newBenchSelfSignedTLS(tb)
	}
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
		var rw net.Conn = conn
		if serverTLS != nil {
			tc := tls.Server(conn, serverTLS)
			if err := tc.Handshake(); err != nil {
				return
			}
			rw = tc
		}
		_, _ = io.Copy(io.Discard, rw)
	}()
	raw, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		_ = ln.Close()
		tb.Fatalf("dial: %v", err)
	}
	if tc, ok := raw.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	var client net.Conn = raw
	if useTLS {
		cfg := &tls.Config{
			InsecureSkipVerify: true, // #nosec G402 -- in-memory self-signed benchmark cert
			MinVersion:         tls.VersionTLS12,
			MaxVersion:         tls.VersionTLS12,
		}
		tlsClient := tls.Client(raw, cfg)
		if err := tlsClient.Handshake(); err != nil {
			_ = raw.Close()
			_ = ln.Close()
			tb.Fatalf("tls handshake: %v", err)
		}
		client = tlsClient
	}
	counter := &benchWriteCounter{Conn: client}
	cleanup := func() {
		_ = raw.Close()
		_ = ln.Close()
		select {
		case <-serverDone:
		case <-time.After(2 * time.Second):
		}
	}
	return counter, cleanup
}

func benchSendChannelLoopback(b *testing.B, useTLS bool, size int) {
	b.Helper()
	conn, cleanup := newBenchLoopbackConn(b, useTLS)
	defer cleanup()
	c := newBenchRDPClient(conn)
	payload := makeBenchUILike(size, 42)
	if err := c.SendChannel("cliprdr", payload); err != nil {
		b.Fatal(err)
	}
	conn.writes, conn.bytes = 0, 0

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := c.SendChannel("cliprdr", payload); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(conn.writes)/float64(b.N), "writes/op")
}

func benchSendDynamicLoopback(b *testing.B, useTLS bool, size int) {
	b.Helper()
	conn, cleanup := newBenchLoopbackConn(b, useTLS)
	defer cleanup()
	c := newBenchRDPClient(conn)
	c.EnableGraphics(GraphicsHandler{})
	c.displayControl = NewDisplayControlHandler(c)
	c.displayControl.Initialize(1005)
	c.displayControl.gfxChannelID = 5
	payload := makeBenchUILike(size, 43)
	if err := c.SendGraphics(payload); err != nil {
		b.Fatal(err)
	}
	conn.writes, conn.bytes = 0, 0

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := c.SendGraphics(payload); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(conn.writes)/float64(b.N), "writes/op")
}

func BenchmarkWire_SendChannel_TCP(b *testing.B) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{"16KB", 16 << 10},
		{"256KB", 256 << 10},
		{"1MB", 1 << 20},
	} {
		b.Run(tc.name, func(b *testing.B) {
			benchSendChannelLoopback(b, false, tc.size)
		})
	}
}

func BenchmarkWire_SendChannel_TLS(b *testing.B) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{"16KB", 16 << 10},
		{"256KB", 256 << 10},
		{"1MB", 1 << 20},
	} {
		b.Run(tc.name, func(b *testing.B) {
			benchSendChannelLoopback(b, true, tc.size)
		})
	}
}

func BenchmarkWire_SendDynamic_TCP(b *testing.B) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{"256KB", 256 << 10},
	} {
		b.Run(tc.name, func(b *testing.B) {
			benchSendDynamicLoopback(b, false, tc.size)
		})
	}
}

func BenchmarkWire_SendDynamic_TLS(b *testing.B) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{"256KB", 256 << 10},
	} {
		b.Run(tc.name, func(b *testing.B) {
			benchSendDynamicLoopback(b, true, tc.size)
		})
	}
}
