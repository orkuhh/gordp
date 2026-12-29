package progressive

import (
	"math/rand"
	"sync"
	"testing"

	"github.com/orkuhh/gordp/codec/rfx"
)

func buildBenchProgressiveGrid(u *upgradeSequence, passIdx, gw, gh int) []byte {
	var tiles [][]byte
	for y := range gh {
		for x := range gw {
			t := append([]byte(nil), u.passes[passIdx]...)
			copy(t[9:], le16(x))
			copy(t[11:], le16(y))
			tiles = append(tiles, t)
		}
	}
	return message(u.region(tiles...))
}

// Warmed-surface 1080p TILE_FIRST decode (510 tiles, steady-state allocations).
func BenchmarkProgressive_FirstPass_1080p(b *testing.B) {
	rng := rand.New(rand.NewSource(401))
	u := newUpgradeSequence(rng, 0, 0, 0)
	msg := buildBenchProgressiveGrid(u, 0, 30, 17)
	d := NewDecoder()
	d.CreateSurface(0, 1920, 1080)
	s := newSurfaceBuf(1920, 1080)
	if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(1920 * 1080 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// Small dirty-rect TILE_FIRST decode (16 tiles on a 1080p surface).
func BenchmarkProgressive_FirstPass_16Tiles(b *testing.B) {
	rng := rand.New(rand.NewSource(402))
	u := newUpgradeSequence(rng, 0, 0, 0)
	msg := buildBenchProgressiveGrid(u, 0, 4, 4)
	d := NewDecoder()
	d.CreateSurface(0, 1920, 1080)
	s := newSurfaceBuf(1920, 1080)
	if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(16 * rfx.TileRGBASize)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// Small dirty-rect TILE_FIRST decode (2-4 tiles on a 1080p surface).
func benchProgressiveGrid(b *testing.B, gw, gh int, seed int64) {
	rng := rand.New(rand.NewSource(seed))
	u := newUpgradeSequence(rng, 0, 0, 0)
	msg := buildBenchProgressiveGrid(u, 0, gw, gh)
	d := NewDecoder()
	d.CreateSurface(0, 1920, 1080)
	s := newSurfaceBuf(1920, 1080)
	if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(gw*gh) * rfx.TileRGBASize)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkProgressive_FirstPass_2Tiles(b *testing.B) {
	benchProgressiveGrid(b, 2, 1, 408)
}

func BenchmarkProgressive_FirstPass_3Tiles(b *testing.B) {
	benchProgressiveGrid(b, 3, 1, 408)
}

func BenchmarkProgressive_FirstPass_4Tiles(b *testing.B) {
	benchProgressiveGrid(b, 2, 2, 408)
}

// Four independent Decoders decoding a 4-tile TILE_FIRST region concurrently:
// measures multi-decoder throughput sharing the worker pool.
func BenchmarkProgressive_Concurrent4Decoders_4Tiles(b *testing.B) {
	rng := rand.New(rand.NewSource(409))
	u := newUpgradeSequence(rng, 0, 0, 0)
	msg := buildBenchProgressiveGrid(u, 0, 2, 2)
	const nDecoders = 4
	decoders := make([]*Decoder, nDecoders)
	surfs := make([]*surfaceBuf, nDecoders)
	for i := range nDecoders {
		d := NewDecoder()
		d.CreateSurface(0, 1920, 1080)
		s := newSurfaceBuf(1920, 1080)
		if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
			b.Fatal(err)
		}
		decoders[i] = d
		surfs[i] = s
	}
	var (
		start [nDecoders]chan struct{}
		done  [nDecoders]chan struct{}
		errs  [nDecoders]error
		wg    sync.WaitGroup
	)
	for i := range nDecoders {
		start[i] = make(chan struct{})
		done[i] = make(chan struct{})
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for range start[i] {
				errs[i] = decoders[i].Decode(0, msg, surfs[i].pix, surfs[i].stride, nil)
				done[i] <- struct{}{}
			}
		}(i)
	}
	b.SetBytes(nDecoders * 4 * rfx.TileRGBASize)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for i := range nDecoders {
			start[i] <- struct{}{}
		}
		for i := range nDecoders {
			<-done[i]
		}
	}
	b.StopTimer()
	for i := range nDecoders {
		close(start[i])
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			b.Fatal(err)
		}
	}
}

// Warmed full 4-pass progressive upgrade sequence at 1080p (first + 3 upgrades),
// isolating steady-state decode cost from one-time cold tile allocation.
func BenchmarkProgressive_UpgradeSequence_1080p_Warmed(b *testing.B) {
	rng := rand.New(rand.NewSource(403))
	u := newUpgradeSequence(rng, 0, 0, 0)
	msgs := make([][]byte, len(u.passes))
	for p := range u.passes {
		msgs[p] = buildBenchProgressiveGrid(u, p, 30, 17)
	}
	d := NewDecoder()
	d.CreateSurface(0, 1920, 1080)
	s := newSurfaceBuf(1920, 1080)
	for _, m := range msgs {
		if err := d.Decode(0, m, s.pix, s.stride, nil); err != nil {
			b.Fatal(err)
		}
	}
	b.SetBytes(int64(len(msgs)) * 1920 * 1080 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, m := range msgs {
			if err := d.Decode(0, m, s.pix, s.stride, nil); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// Subband-diffing TILE_SIMPLE frame at 1080p (RFX_TILE_DIFFERENCE set).
func BenchmarkProgressive_SubbandDiff_1080p(b *testing.B) {
	rng := rand.New(rand.NewSource(404))
	u := newUpgradeSequence(rng, 0, 0, tileDifference)
	var tiles [][]byte
	for y := range 17 {
		for x := range 30 {
			t := append([]byte(nil), u.simple...)
			copy(t[9:], le16(x))
			copy(t[11:], le16(y))
			tiles = append(tiles, t)
		}
	}
	msg := message(u.region(tiles...))
	d := NewDecoder()
	d.CreateSurface(0, 1920, 1080)
	s := newSurfaceBuf(1920, 1080)
	if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(1920 * 1080 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// Multi-rect clipping (64 tiles clipped against 16 overlapping/disjoint rects).
func BenchmarkProgressive_MultiRectClip_64Tiles(b *testing.B) {
	rng := rand.New(rand.NewSource(405))
	u := newUpgradeSequence(rng, 0, 0, 0)
	var rects []xywh
	for i := range 16 {
		rects = append(rects, xywh{
			x: (i % 4) * 112,
			y: (i / 4) * 112,
			w: 140,
			h: 140,
		})
	}
	var tiles [][]byte
	for y := range 8 {
		for x := range 8 {
			t := append([]byte(nil), u.simple...)
			copy(t[9:], le16(x))
			copy(t[11:], le16(y))
			tiles = append(tiles, t)
		}
	}
	msg := message(regionBlock(regionSpec{
		rects:  rects,
		quants: u.quants,
		progs:  u.progs,
		flags:  dwtReduceExtrapolate,
		tiles:  tiles,
	}))
	d := NewDecoder()
	d.CreateSurface(0, 1920, 1080)
	s := newSurfaceBuf(1920, 1080)
	if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(64 * rfx.TileRGBASize)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// Per-stage microbenchmark: reduce-extrapolate inverse DWT for one 64x64 component.
func BenchmarkProgressive_Stage_InverseDWTExtrapolate(b *testing.B) {
	rng := rand.New(rand.NewSource(406))
	src := randCoeffs(rng, &bandsExtrapolate, 120)
	buf := make([]int16, rfx.TilePixels)
	tmp := make([]int16, rfx.TilePixels)
	b.SetBytes(rfx.TilePixels * 2)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		copy(buf, src)
		inverseDWTExtrapolate(buf, tmp)
	}
}

// Per-stage microbenchmark: progressive SRL+RAW upgradeComponent for one 64x64 component.
func BenchmarkProgressive_Stage_UpgradeComponent(b *testing.B) {
	rng := rand.New(rand.NewSource(407))
	var coder progressiveCoder
	coder.target = randCoeffs(rng, &bandsExtrapolate, 120)
	p0 := uniformQuant(3)
	p1 := uniformQuant(1)
	_ = coder.first(p0)
	baseSign := make([]byte, rfx.TilePixels)
	baseCur := make([]int16, rfx.TilePixels)
	for i, v := range coder.sent {
		if v > 0 {
			baseSign[i] = signPos
		} else if v < 0 {
			baseSign[i] = signNeg
		}
		baseCur[i] = v << 8
	}
	srl, raw := coder.upgrade(p1)
	shift := uniformQuant(6)
	numBits := uniformQuant(2)

	cur := make([]int16, rfx.TilePixels)
	sign := make([]byte, rfx.TilePixels)
	b.SetBytes(rfx.TilePixels * 2)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		copy(cur, baseCur)
		copy(sign, baseSign)
		if err := upgradeComponent(cur, sign, &shift, &numBits, srl, raw); err != nil {
			b.Fatal(err)
		}
	}
}
