package rdp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/orkuhh/gordp/protocol/drdynvc"
)

// makeReassemblyBenchPlain returns deterministic, cheap-to-generate payload bytes.
func makeReassemblyBenchPlain(n int) []byte {
	const unit = 256
	pattern := make([]byte, unit)
	for i := range pattern {
		pattern[i] = byte(i*37 + i/7)
	}
	out := make([]byte, 0, n+unit)
	for len(out) < n {
		out = append(out, pattern...)
	}
	return out[:n]
}

// buildReassemblyBenchEGFX builds an uncompressed multipart ZGFX message and
// splits it into DRDYNVC pieces the way the wire carries them.
func buildReassemblyBenchEGFX(size int) (plain []byte, pieces [][]byte) {
	plain = makeReassemblyBenchPlain(size)
	msg := encodeBenchZgfxMessage(plain, false)
	pieces = buildDRDYNVCPieces(5, msg, 1590)
	return plain, pieces
}

func benchEGFXReassembly(b *testing.B, size int, pool bool) {
	plain, pieces := buildReassemblyBenchEGFX(size)
	var deliveredLen int
	c := &Client{}
	if pool {
		c.EnableGraphics(GraphicsHandler{
			PoolDataPtr: func(pdus *[]byte) {
				deliveredLen = len(*pdus)
				PutGraphicsBufPtr(pdus)
			},
		})
	} else {
		c.EnableGraphics(GraphicsHandler{
			Data: func(pdus []byte) {
				deliveredLen = len(pdus)
			},
		})
	}
	h := NewDisplayControlHandler(c)
	h.gfxChannelID = 5

	feed := func() {
		for _, p := range pieces {
			if err := h.HandleDRDYNVC(p); err != nil {
				b.Fatalf("HandleDRDYNVC: %v", err)
			}
		}
	}

	// Warm up once so steady-state buffer retention is exercised.
	feed()
	if deliveredLen != len(plain) {
		b.Fatalf("warmup delivered %d bytes, want %d", deliveredLen, len(plain))
	}

	b.SetBytes(int64(len(plain)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		feed()
	}
	b.StopTimer()
	if deliveredLen != len(plain) {
		b.Fatalf("delivered %d bytes, want %d", deliveredLen, len(plain))
	}
}

func BenchmarkEGFXReassembly_8MB(b *testing.B) {
	benchEGFXReassembly(b, 8<<20, false)
}

func BenchmarkEGFXReassembly_33MB_4K(b *testing.B) {
	benchEGFXReassembly(b, 33<<20, false)
}

func BenchmarkEGFXReassembly_Pool_8MB(b *testing.B) {
	benchEGFXReassembly(b, 8<<20, true)
}

func BenchmarkEGFXReassembly_Pool_33MB_4K(b *testing.B) {
	benchEGFXReassembly(b, 33<<20, true)
}

// buildStaticVCBenchPackets builds the per-chunk static VC PDUs (8-byte
// CHANNEL_PDU_HEADER + up to channelChunkLength payload bytes).
func buildStaticVCBenchPackets(total int) [][]byte {
	chunkLen := channelChunkLength
	nChunks := (total + chunkLen - 1) / chunkLen
	packets := make([][]byte, 0, nChunks)
	payload := makeReassemblyBenchPlain(total)
	for off := 0; off < total; off += chunkLen {
		end := min(off+chunkLen, total)
		var flags ChannelFlag
		if off == 0 {
			flags |= ChannelFlagFirst
		}
		if end == total {
			flags |= ChannelFlagLast
		}
		pkt := make([]byte, 8+(end-off))
		binary.LittleEndian.PutUint32(pkt[0:4], uint32(total))
		binary.LittleEndian.PutUint32(pkt[4:8], uint32(flags))
		copy(pkt[8:], payload[off:end])
		packets = append(packets, pkt)
	}
	return packets
}

func benchStaticVCReassembly(b *testing.B, total int) {
	packets := buildStaticVCBenchPackets(total)
	c := &Client{}
	var deliveredLen int
	ch := &staticChannel{
		name: "bench",
		handle: func(data []byte) {
			deliveredLen = len(data)
		},
	}
	feed := func() {
		for _, pkt := range packets {
			if _, err := c.channelDataFor(ch, pkt); err != nil {
				b.Fatalf("channelDataFor: %v", err)
			}
		}
	}

	feed()
	if deliveredLen != total {
		b.Fatalf("warmup delivered %d bytes, want %d", deliveredLen, total)
	}

	b.SetBytes(int64(total))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		feed()
	}
	b.StopTimer()
	if deliveredLen != total {
		b.Fatalf("delivered %d bytes, want %d", deliveredLen, total)
	}
}

func BenchmarkStaticVCReassembly_1MB(b *testing.B) {
	benchStaticVCReassembly(b, 1<<20)
}

func BenchmarkStaticVCReassembly_8MB(b *testing.B) {
	benchStaticVCReassembly(b, 8<<20)
}

// TestReassemblyPerfEGFXDoSInitialAllocBounded verifies a tiny hostile
// DYNVC_DATA_FIRST claiming 64 MiB cannot make the client preallocate more than
// the bounded initial chunk size.
func TestReassemblyPerfEGFXDoSInitialAllocBounded(t *testing.T) {
	c := &Client{}
	c.EnableGraphics(GraphicsHandler{Data: func([]byte) {}})
	h := NewDisplayControlHandler(c)
	h.gfxChannelID = 5

	hdr := drdynvc.Header{CbChID: 0, Sp: 2, Cmd: drdynvc.CmdDataFirst}
	k := maxDynamicMessage
	pkt := []byte{hdr.Serialize(), 5}
	pkt = binary.LittleEndian.AppendUint32(pkt, uint32(k))
	pkt = append(pkt, 1, 2, 3, 4)

	if err := h.HandleDRDYNVC(pkt); err != nil {
		t.Fatalf("HandleDRDYNVC: %v", err)
	}
	if !h.gfxActive || h.gfxTotal != maxDynamicMessage || len(h.gfxReasm) != 4 {
		t.Fatalf("state active=%v total=%d len=%d", h.gfxActive, h.gfxTotal, len(h.gfxReasm))
	}
	if cap(h.gfxReasm) > 2<<20 {
		t.Fatalf("hostile first packet allocated cap=%d, want <= %d", cap(h.gfxReasm), 2<<20)
	}
}

// TestReassemblyPerfStaticVCDoSInitialAllocBounded verifies a small hostile
// static VC first chunk claiming 64 MiB allocates at most the 256 KiB initial cap.
func TestReassemblyPerfStaticVCDoSInitialAllocBounded(t *testing.T) {
	c := &Client{}
	ch := &staticChannel{name: "dos", handle: func([]byte) {}}

	pkt := make([]byte, 8+16)
	binary.LittleEndian.PutUint32(pkt[0:4], uint32(maxDynamicMessage))
	binary.LittleEndian.PutUint32(pkt[4:8], uint32(ChannelFlagFirst))
	copy(pkt[8:], bytes.Repeat([]byte{0xaa}, 16))

	handled, err := c.channelDataFor(ch, pkt)
	if err != nil || !handled {
		t.Fatalf("channelDataFor: handled=%v err=%v", handled, err)
	}
	if !ch.active || ch.total != maxDynamicMessage || len(ch.buf) != 16 {
		t.Fatalf("state active=%v total=%d len=%d", ch.active, ch.total, len(ch.buf))
	}
	if cap(ch.buf) > maxChannelBufRetain {
		t.Fatalf("hostile first chunk allocated cap=%d, want <= %d", cap(ch.buf), maxChannelBufRetain)
	}
}

func feedEGFXTest(t *testing.T, h *DisplayControlHandler, pieces [][]byte) {
	t.Helper()
	for _, p := range pieces {
		if err := h.HandleDRDYNVC(p); err != nil {
			t.Fatalf("HandleDRDYNVC: %v", err)
		}
	}
}

// TestReassemblyPerfEGFXLargeFramesBackToBack verifies correctness and
// retention across back-to-back 8 MiB -> 33 MiB -> 8 MiB frames.
func TestReassemblyPerfEGFXLargeFramesBackToBack(t *testing.T) {
	plain8, pieces8 := buildReassemblyBenchEGFX(8 << 20)
	plain33, pieces33 := buildReassemblyBenchEGFX(33 << 20)

	var (
		delivered int
		match     bool
		expected  []byte
	)
	c := &Client{}
	c.EnableGraphics(GraphicsHandler{Data: func(pdus []byte) {
		delivered++
		match = bytes.Equal(pdus, expected)
	}})
	h := NewDisplayControlHandler(c)
	h.gfxChannelID = 5
	feed := func(pieces [][]byte) {
		for _, p := range pieces {
			if err := h.HandleDRDYNVC(p); err != nil {
				t.Fatalf("HandleDRDYNVC: %v", err)
			}
		}
	}

	expected = plain8
	feed(pieces8)
	if delivered != 1 || !match {
		t.Fatalf("8 MiB frame: delivered=%d match=%v", delivered, match)
	}
	expected = plain33
	feed(pieces33)
	if delivered != 2 || !match {
		t.Fatalf("33 MiB frame: delivered=%d match=%v", delivered, match)
	}
	if cap(h.gfxReasm) <= 4<<20 || cap(h.gfxReasm) > maxGraphicsBufRetain {
		t.Fatalf("gfxReasm cap=%d, want in (4 MiB, %d]", cap(h.gfxReasm), maxGraphicsBufRetain)
	}
	if cap(c.graphics.outBuf) <= 4<<20 || cap(c.graphics.outBuf) > maxGraphicsBufRetain {
		t.Fatalf("outBuf cap=%d, want in (4 MiB, %d]", cap(c.graphics.outBuf), maxGraphicsBufRetain)
	}

	// Steady state after both buffers are retained must not allocate.
	expected = plain8
	if allocs := testing.AllocsPerRun(1, func() { feed(pieces8) }); allocs != 0 {
		t.Fatalf("8 MiB steady-state Data mode allocs=%v, want 0", allocs)
	}
	expected = plain33
	if allocs := testing.AllocsPerRun(1, func() { feed(pieces33) }); allocs != 0 {
		t.Fatalf("33 MiB steady-state Data mode allocs=%v, want 0", allocs)
	}
	if delivered < 3 || !match {
		t.Fatalf("steady-state frames: delivered=%d match=%v", delivered, match)
	}
}

// TestReassemblyPerfEGFXMismatchedTotal verifies a declared total smaller
// than the accumulated trailing bytes is still truncated to total and
// delivered intact instead of corrupting or over-allocating.
func TestReassemblyPerfEGFXMismatchedTotal(t *testing.T) {
	plain := []byte("hello")
	msg := encodeBenchZgfxMessage(plain, false) // 0xe0 0x04 + plain (7 bytes)
	wantLen := len(msg)

	var got []byte
	c := &Client{}
	c.EnableGraphics(GraphicsHandler{Data: func(pdus []byte) {
		got = append([]byte(nil), pdus...)
	}})
	h := NewDisplayControlHandler(c)
	h.gfxChannelID = 5

	first := drdynvc.Header{CbChID: 0, Sp: 0, Cmd: drdynvc.CmdDataFirst}
	pkt := []byte{first.Serialize(), 5, byte(wantLen)}
	pkt = append(pkt, msg[:3]...)
	if err := h.HandleDRDYNVC(pkt); err != nil {
		t.Fatalf("first: %v", err)
	}
	if !h.gfxActive {
		t.Fatal("expected active reassembly")
	}

	// Last chunk carries the rest of msg plus trailing padding beyond total.
	data := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdData}
	pkt = []byte{data.Serialize(), 5}
	pkt = append(pkt, msg[3:]...)
	pkt = append(pkt, 0xDE, 0xAD, 0xBE, 0xEF)
	if err := h.HandleDRDYNVC(pkt); err != nil {
		t.Fatalf("last: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("got=%q, want %q", got, plain)
	}
	if h.gfxActive || h.gfxTotal != 0 || len(h.gfxReasm) != 0 {
		t.Fatalf("state active=%v total=%d reasmLen=%d", h.gfxActive, h.gfxTotal, len(h.gfxReasm))
	}
}

// TestReassemblyPerfEGFXCloseResetReleasesBuffers verifies channel close and
// reset drop retained large reassembly/decompression buffers.
func TestReassemblyPerfEGFXCloseResetReleasesBuffers(t *testing.T) {
	_, pieces := buildReassemblyBenchEGFX(8 << 20)
	c := &Client{}
	c.EnableGraphics(GraphicsHandler{Data: func([]byte) {}})
	h := NewDisplayControlHandler(c)
	h.gfxChannelID = 5

	feedEGFXTest(t, h, pieces)
	if cap(h.gfxReasm) <= 4<<20 || cap(c.graphics.outBuf) <= 4<<20 {
		t.Fatalf("large buffers not retained: reasm=%d out=%d", cap(h.gfxReasm), cap(c.graphics.outBuf))
	}

	closeHdr := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdClose}
	if err := h.HandleDRDYNVC([]byte{closeHdr.Serialize(), 5}); err != nil {
		t.Fatalf("close: %v", err)
	}
	if h.gfxChannelID != 0 || h.gfxActive || h.gfxTotal != 0 || h.gfxReasm != nil {
		t.Fatalf("close did not clear reassembly: id=%d active=%v total=%d reasm=%v",
			h.gfxChannelID, h.gfxActive, h.gfxTotal, h.gfxReasm != nil)
	}
	if c.graphics.outBuf != nil {
		t.Fatalf("close did not release outBuf (cap=%d)", cap(c.graphics.outBuf))
	}

	// Feed again, then verify reset releases the decompression buffer too.
	h.gfxChannelID = 5
	feedEGFXTest(t, h, pieces)
	if cap(c.graphics.outBuf) <= 4<<20 {
		t.Fatalf("outBuf not retained after second frame: cap=%d", cap(c.graphics.outBuf))
	}
	initialZGFX := c.graphics.zgfx
	c.graphics.reset()
	if c.graphics.outBuf != nil {
		t.Fatalf("reset did not release outBuf (cap=%d)", cap(c.graphics.outBuf))
	}
	if c.graphics.zgfx != initialZGFX {
		t.Fatal("reset replaced decompressor instead of resetting in place")
	}
}

// TestReassemblyPerfClientCloseReleasesBuffers verifies Client.Close releases
// retained >4 MiB EGFX reassembly and decompression buffers even without a
// DYNVC_CLOSE PDU.
func TestReassemblyPerfClientCloseReleasesBuffers(t *testing.T) {
	_, pieces := buildReassemblyBenchEGFX(8 << 20)
	c := &Client{}
	c.EnableGraphics(GraphicsHandler{Data: func([]byte) {}})
	h := c.displayControl
	if h == nil {
		t.Fatal("EnableGraphics did not create display control handler")
	}
	h.gfxChannelID = 5
	feedEGFXTest(t, h, pieces)
	if cap(h.gfxReasm) <= 4<<20 {
		t.Fatalf("gfxReasm not retained before close: cap=%d", cap(h.gfxReasm))
	}
	if cap(c.graphics.outBuf) <= 4<<20 {
		t.Fatalf("outBuf not retained before close: cap=%d", cap(c.graphics.outBuf))
	}

	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if h.gfxReasm != nil || h.gfxActive || h.gfxTotal != 0 {
		t.Fatalf("Close retained reassembly: reasm=%v active=%v total=%d",
			h.gfxReasm != nil, h.gfxActive, h.gfxTotal)
	}
	if c.graphics.outBuf != nil {
		t.Fatalf("Close retained outBuf: cap=%d", cap(c.graphics.outBuf))
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

// TestReassemblyPerfClientCloseFromCallbackNoDeadlock verifies Client.Close
// called from inside GraphicsHandler.Data does not deadlock on dataMu and
// still releases retained gfxReasm and outBuf.
func TestReassemblyPerfClientCloseFromCallbackNoDeadlock(t *testing.T) {
	_, pieces := buildReassemblyBenchEGFX(8 << 20)
	var (
		closeCalls int
		closeErr   error
	)
	c := &Client{}
	c.EnableGraphics(GraphicsHandler{Data: func([]byte) {
		closeCalls++
		closeErr = c.Close()
	}})
	h := c.displayControl
	if h == nil {
		t.Fatal("EnableGraphics did not create display control handler")
	}
	h.gfxChannelID = 5

	done := make(chan error, 1)
	go func() {
		for _, p := range pieces {
			if err := h.HandleDRDYNVC(p); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("HandleDRDYNVC: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Client.Close from GraphicsHandler.Data deadlocked")
	}
	if closeCalls != 1 || closeErr != nil {
		t.Fatalf("Close calls=%d err=%v", closeCalls, closeErr)
	}
	if h.gfxReasm != nil {
		t.Fatalf("gfxReasm retained after Close from callback: cap=%d", cap(h.gfxReasm))
	}
	if c.graphics.outBuf != nil {
		t.Fatalf("outBuf retained after Close from callback: cap=%d", cap(c.graphics.outBuf))
	}
}

func testEGFXPoolLargeFrameRetention(t *testing.T, poolPtr bool) {
	plain, pieces := buildReassemblyBenchEGFX(8 << 20)
	var (
		delivered int
		bufCap    int
		match     bool
	)
	c := &Client{}
	if poolPtr {
		c.EnableGraphics(GraphicsHandler{PoolDataPtr: func(pdus *[]byte) {
			delivered = len(*pdus)
			bufCap = cap(*pdus)
			match = bytes.Equal(*pdus, plain)
			PutGraphicsBufPtr(pdus)
		}})
	} else {
		c.EnableGraphics(GraphicsHandler{PoolData: func(pdus []byte) {
			delivered = len(pdus)
			bufCap = cap(pdus)
			match = bytes.Equal(pdus, plain)
			PutGraphicsBuf(pdus)
		}})
	}
	h := NewDisplayControlHandler(c)
	h.gfxChannelID = 5
	feed := func() {
		for _, p := range pieces {
			if err := h.HandleDRDYNVC(p); err != nil {
				t.Fatalf("HandleDRDYNVC: %v", err)
			}
		}
	}
	for round := range 2 {
		feed()
		if delivered != len(plain) || !match {
			t.Fatalf("round %d: delivered=%d want=%d match=%v", round, delivered, len(plain), match)
		}
		if bufCap <= 4<<20 || bufCap > maxGraphicsBufRetain {
			t.Fatalf("round %d: pooled buffer cap=%d, want in (4 MiB, %d]", round, bufCap, maxGraphicsBufRetain)
		}
	}
}

func TestReassemblyPerfEGFXPoolDataPtrRetention(t *testing.T) {
	testEGFXPoolLargeFrameRetention(t, true)
}

func TestReassemblyPerfEGFXPoolDataRetention(t *testing.T) {
	testEGFXPoolLargeFrameRetention(t, false)
}

// TestReassemblyPerfStaticVCGrowthAllocs verifies 1 MiB and 8 MiB static VC
// transfers allocate only the bounded initial buffer plus one growth (2 allocs)
// and still release ch.buf when over the 256 KiB retention cap.
func TestReassemblyPerfStaticVCGrowthAllocs(t *testing.T) {
	for _, total := range []int{1 << 20, 8 << 20} {
		t.Run(map[int]string{1 << 20: "1MB", 8 << 20: "8MB"}[total], func(t *testing.T) {
			packets := buildStaticVCBenchPackets(total)
			expected := makeReassemblyBenchPlain(total)
			got := make([]byte, total)
			c := &Client{}
			var delivered int
			ch := &staticChannel{
				name: "bench",
				handle: func(data []byte) {
					delivered = len(data)
					copy(got, data)
				},
			}
			feed := func() {
				for _, pkt := range packets {
					if _, err := c.channelDataFor(ch, pkt); err != nil {
						t.Fatalf("channelDataFor: %v", err)
					}
				}
			}
			feed()
			if delivered != total || !bytes.Equal(got, expected) {
				t.Fatalf("delivered=%d equal=%v", delivered, bytes.Equal(got, expected))
			}
			if ch.buf != nil {
				t.Fatalf("ch.buf retained after %d-byte PDU (cap=%d)", total, cap(ch.buf))
			}
			if allocs := testing.AllocsPerRun(1, feed); allocs != 2 {
				t.Fatalf("%d-byte reassembly allocs=%v, want 2", total, allocs)
			}
		})
	}
}

// TestReassemblyPerfConcurrentPoolsRace exercises both pool APIs and static VC
// growth concurrently across independent clients under -race.
func TestReassemblyPerfConcurrentPoolsRace(t *testing.T) {
	const workers = 4
	const size = 3 << 20
	plain, pieces := buildReassemblyBenchEGFX(size)

	var wg sync.WaitGroup
	errs := make(chan error, workers*4)
	for w := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var delivered int
			c := &Client{}
			if id%2 == 0 {
				c.EnableGraphics(GraphicsHandler{PoolDataPtr: func(pdus *[]byte) {
					delivered = len(*pdus)
					PutGraphicsBufPtr(pdus)
				}})
			} else {
				c.EnableGraphics(GraphicsHandler{PoolData: func(pdus []byte) {
					delivered = len(pdus)
					PutGraphicsBuf(pdus)
				}})
			}
			h := NewDisplayControlHandler(c)
			h.gfxChannelID = 5
			for range 3 {
				for _, p := range pieces {
					if err := h.HandleDRDYNVC(p); err != nil {
						errs <- err
						return
					}
				}
				if delivered != len(plain) {
					errs <- fmt.Errorf("delivered=%d want=%d", delivered, len(plain))
					return
				}
			}
		}(w)
	}
	wg.Wait()

	// Static VC growth under concurrent independent channels.
	staticPackets := buildStaticVCBenchPackets(300 << 10)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := &Client{}
			var delivered int
			ch := &staticChannel{name: "race", handle: func(data []byte) { delivered = len(data) }}
			for range 3 {
				for _, pkt := range staticPackets {
					if _, err := c.channelDataFor(ch, pkt); err != nil {
						errs <- err
						return
					}
				}
				if delivered != 300<<10 {
					errs <- fmt.Errorf("static delivered=%d", delivered)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent reassembly: %v", err)
	}
}
