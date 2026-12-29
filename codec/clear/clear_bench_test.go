package clear

import (
	"encoding/binary"
	"math/rand"
	"testing"
)

func BenchmarkClearRLEX(b *testing.B) {
	const w, h = 256, 256
	// Build a valid RLEX subcodec stream covering w*h pixels: 4-color palette,
	// segments of run=250 + suite=1 (251 pixels) until w*h pixels covered.
	var rlexPayload []byte
	rlexPayload = append(rlexPayload, 4) // paletteCount=4 (numBits=2)
	rlexPayload = append(rlexPayload,
		0x10, 0x20, 0x30,
		0x40, 0x50, 0x60,
		0x70, 0x80, 0x90,
		0xa0, 0xb0, 0xc0,
	)
	rem := w * h
	for rem > 0 {
		// suiteDepth=0 (suite=1 pixel), stopIndex=0 => packed=0.
		if rem >= 251 {
			rlexPayload = append(rlexPayload, 0x00, 250)
			rem -= 251
		} else {
			rlexPayload = append(rlexPayload, 0x00, byte(rem-1))
			rem = 0
		}
	}
	var sub []byte
	sub = binary.LittleEndian.AppendUint16(sub, 0)
	sub = binary.LittleEndian.AppendUint16(sub, 0)
	sub = binary.LittleEndian.AppendUint16(sub, w)
	sub = binary.LittleEndian.AppendUint16(sub, h)
	sub = binary.LittleEndian.AppendUint32(sub, uint32(len(rlexPayload)))
	sub = append(sub, subcodecRLEX)
	sub = append(sub, rlexPayload...)

	var pkt []byte
	pkt = append(pkt, 0, 0) // glyphFlags=0, seq=0
	pkt = binary.LittleEndian.AppendUint32(pkt, 0)
	pkt = binary.LittleEndian.AppendUint32(pkt, 0)
	pkt = binary.LittleEndian.AppendUint32(pkt, uint32(len(sub)))
	pkt = append(pkt, sub...)

	dst := make([]byte, w*h*4)
	dec := NewDecoder()
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	var seq byte
	for b.Loop() {
		pkt[1] = seq
		seq++
		if err := dec.Decode(pkt, w, h, dst, w*4); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkClearGlyphHit(b *testing.B) {
	const w, h = 128, 128
	dec := NewDecoder()
	var fill []byte
	fill = append(fill, flagGlyphIndex, 0)
	fill = binary.LittleEndian.AppendUint16(fill, 7)
	fill = binary.LittleEndian.AppendUint32(fill, 6) // residual: 3 RGB + 0xff + uint16 len
	fill = binary.LittleEndian.AppendUint32(fill, 0)
	fill = binary.LittleEndian.AppendUint32(fill, 0)
	fill = append(fill, 0x10, 0x20, 0x30, 0xff)
	fill = binary.LittleEndian.AppendUint16(fill, uint16(w*h))
	dst := make([]byte, w*h*4)
	if err := dec.Decode(fill, w, h, dst, w*4); err != nil {
		b.Fatal(err)
	}
	hit := []byte{flagGlyphIndex | flagGlyphHit, 1, 7, 0}
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	seq := byte(1)
	for b.Loop() {
		hit[1] = seq
		seq++
		if err := dec.Decode(hit, w, h, dst, w*4); err != nil {
			b.Fatal(err)
		}
	}
}

// buildBenchBandMiss creates a ClearCodec bands layer of nBands horizontal text
// bands (each bandW x bandH) populated with short V-bar misses so every column
// inserts into shortVBars and vBars.
func buildBenchBandMiss(rng *rand.Rand, bandW, bandH, nBands int) []byte {
	var bands []byte
	for bIdx := range nBands {
		y0 := bIdx * bandH
		y1 := y0 + bandH - 1
		bands = binary.LittleEndian.AppendUint16(bands, 0)
		bands = binary.LittleEndian.AppendUint16(bands, uint16(bandW-1))
		bands = binary.LittleEndian.AppendUint16(bands, uint16(y0))
		bands = binary.LittleEndian.AppendUint16(bands, uint16(y1))
		bands = append(bands, 0x1e, 0x1e, 0x1e) // dark IDE background BGR
		for range bandW {
			yOn := 2 + rng.Intn(4)
			shortLen := 6 + rng.Intn(bandH-8)
			yOff := yOn + shortLen
			hdr := uint16(yOn) | uint16(yOff)<<8 // SHORT_VBAR_CACHE_MISS
			bands = binary.LittleEndian.AppendUint16(bands, hdr)
			for range shortLen {
				bands = append(bands, byte(0x80+rng.Intn(128)), byte(0x80+rng.Intn(128)), byte(0x80+rng.Intn(128)))
			}
		}
	}
	return bands
}

// buildBenchBandHit creates a ClearCodec bands layer referencing already-cached
// V-bar indices [0..vBarCount-1] with realistic text repetition.
func buildBenchBandHit(rng *rand.Rand, bandW, bandH, nBands, poolSize int) []byte {
	var bands []byte
	for bIdx := range nBands {
		y0 := bIdx * bandH
		y1 := y0 + bandH - 1
		bands = binary.LittleEndian.AppendUint16(bands, 0)
		bands = binary.LittleEndian.AppendUint16(bands, uint16(bandW-1))
		bands = binary.LittleEndian.AppendUint16(bands, uint16(y0))
		bands = binary.LittleEndian.AppendUint16(bands, uint16(y1))
		bands = append(bands, 0x1e, 0x1e, 0x1e)
		for range bandW {
			idx := uint16(rng.Intn(poolSize))
			bands = binary.LittleEndian.AppendUint16(bands, 0x8000|idx) // VBAR_CACHE_HIT
		}
	}
	return bands
}

// buildBenchTextRLEX creates an antialiased text RLEX payload with 32 palette
// colors and short runs (0..6 px) + suites (1..6 px) covering w*h pixels.
func buildBenchTextRLEX(rng *rand.Rand, w, h int) []byte {
	const palCount = 32 // numBits = 5, max suiteDepth = (1<<3)-1 = 7
	var p []byte
	p = append(p, palCount)
	for i := range palCount {
		v := byte(i * 8)
		p = append(p, v, v+4, byte(255-i*6))
	}
	rem := w * h
	for rem > 0 {
		suiteDepth := rng.Intn(6) // 0..5 => 1..6 suite pixels
		if suiteDepth+1 > rem {
			suiteDepth = rem - 1
		}
		stopIndex := suiteDepth + rng.Intn(palCount-suiteDepth)
		packed := byte((suiteDepth << 5) | stopIndex)
		maxRun := rem - (suiteDepth + 1)
		run := 0
		if maxRun > 0 {
			if rng.Intn(6) == 0 {
				run = min(maxRun, 12+rng.Intn(32)) // occasional whitespace gap
			} else {
				run = min(maxRun, rng.Intn(7)) // typical 0..6px text run
			}
		}
		p = append(p, packed, byte(run))
		rem -= run + suiteDepth + 1
	}
	return p
}

// buildBenchResidual builds a residual layer with mixed short/medium background runs.
func buildBenchResidual(rng *rand.Rand, w, h int) []byte {
	var res []byte
	rem := w * h
	for rem > 0 {
		run := min(rem, 4+rng.Intn(96))
		if rng.Intn(8) == 0 {
			run = min(rem, 260+rng.Intn(300))
		}
		c := byte(0x20 + rng.Intn(4)*0x10)
		res = append(res, c, c, c)
		if run < 0xff {
			res = append(res, byte(run))
		} else {
			res = append(res, 0xff)
			res = binary.LittleEndian.AppendUint16(res, uint16(run))
		}
		rem -= run
	}
	return res
}

// Steady-state IDE/terminal text rendering: V-bar cache hits across a 1080p stride.
func BenchmarkClearBands_VBarHit_1080pStride(b *testing.B) {
	const (
		w, h      = 640, 160 // 8 lines of 20px-tall text
		bandH     = 20
		nBands    = h / bandH
		dstStride = 1920 * 4
	)
	rng := rand.New(rand.NewSource(101))
	dec := NewDecoder()
	dst := make([]byte, h*dstStride)

	// Warm V-bar cache with 512 distinct text columns.
	warmBands := buildBenchBandMiss(rng, 512, bandH, 1)
	warmPkt := composition(0, 0, nil, warmBands, nil)
	if err := dec.Decode(warmPkt, w, h, dst, dstStride); err != nil {
		b.Fatal(err)
	}

	hitBands := buildBenchBandHit(rng, w, bandH, nBands, 512)
	pkt := composition(0, 1, nil, hitBands, nil)
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	seq := byte(1)
	for b.Loop() {
		pkt[1] = seq
		seq++
		if err := dec.Decode(pkt, w, h, dst, dstStride); err != nil {
			b.Fatal(err)
		}
	}
}

// Cold/scrolling IDE text: short V-bar cache misses populating the V-bar ring.
func BenchmarkClearBands_VBarMiss_1080pStride(b *testing.B) {
	const (
		w, h      = 256, 80 // 4 lines of 20px-tall text
		bandH     = 20
		nBands    = h / bandH
		dstStride = 1920 * 4
	)
	rng := rand.New(rand.NewSource(102))
	missBands := buildBenchBandMiss(rng, w, bandH, nBands)
	pkt := composition(flagCacheReset, 0, nil, missBands, nil)
	dst := make([]byte, h*dstStride)
	dec := NewDecoder()
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	var seq byte
	for b.Loop() {
		pkt[1] = seq
		seq++
		if err := dec.Decode(pkt, w, h, dst, dstStride); err != nil {
			b.Fatal(err)
		}
	}
}

// Antialiased ClearType text RLEX with realistic short runs (0..6px) on 1080p stride.
func BenchmarkClearRLEX_TextShortRuns_1080pStride(b *testing.B) {
	const (
		w, h      = 256, 128
		dstStride = 1920 * 4
	)
	rng := rand.New(rand.NewSource(103))
	rlexPayload := buildBenchTextRLEX(rng, w, h)
	sub := subcodecRect(0, 0, w, h, subcodecRLEX, rlexPayload)
	pkt := composition(0, 0, nil, nil, sub)
	dst := make([]byte, h*dstStride)
	dec := NewDecoder()
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	var seq byte
	for b.Loop() {
		pkt[1] = seq
		seq++
		if err := dec.Decode(pkt, w, h, dst, dstStride); err != nil {
			b.Fatal(err)
		}
	}
}

// ClearCodec residual layer with realistic mixed-length runs on 1080p stride.
func BenchmarkClearResidual_1080pStride(b *testing.B) {
	const (
		w, h      = 512, 128
		dstStride = 1920 * 4
	)
	rng := rand.New(rand.NewSource(104))
	res := buildBenchResidual(rng, w, h)
	pkt := composition(0, 0, res, nil, nil)
	dst := make([]byte, h*dstStride)
	dec := NewDecoder()
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	var seq byte
	for b.Loop() {
		pkt[1] = seq
		seq++
		if err := dec.Decode(pkt, w, h, dst, dstStride); err != nil {
			b.Fatal(err)
		}
	}
}

// ClearCodec glyph cache miss + writeback on 1080p stride.
func BenchmarkClearGlyphStore_1080pStride(b *testing.B) {
	const (
		w, h      = 64, 32
		dstStride = 1920 * 4
	)
	rng := rand.New(rand.NewSource(105))
	res := buildBenchResidual(rng, w, h)
	var pkt []byte
	pkt = append(pkt, flagGlyphIndex, 0)
	pkt = binary.LittleEndian.AppendUint16(pkt, 42)
	pkt = binary.LittleEndian.AppendUint32(pkt, uint32(len(res)))
	pkt = binary.LittleEndian.AppendUint32(pkt, 0)
	pkt = binary.LittleEndian.AppendUint32(pkt, 0)
	pkt = append(pkt, res...)

	dst := make([]byte, h*dstStride)
	dec := NewDecoder()
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	var seq byte
	for b.Loop() {
		pkt[1] = seq
		seq++
		if err := dec.Decode(pkt, w, h, dst, dstStride); err != nil {
			b.Fatal(err)
		}
	}
}

// ClearCodec subcodec rectangles (NSCodec & uncompressed BGR24) on 1080p stride.
func BenchmarkClearSubcodec_NSCodec_1080pStride(b *testing.B) {
	const (
		w, h      = 256, 128
		dstStride = 1920 * 4
	)
	rng := rand.New(rand.NewSource(106))
	yPlane := make([]byte, w*h)
	coPlane := make([]byte, (w/2)*(h/2))
	cgPlane := make([]byte, (w/2)*(h/2))
	for i := range yPlane {
		yPlane[i] = byte(64 + rng.Intn(128))
	}
	for i := range coPlane {
		coPlane[i] = byte(rng.Intn(16) - 8)
		cgPlane[i] = byte(rng.Intn(16) - 8)
	}
	var ns []byte
	ns = binary.LittleEndian.AppendUint32(ns, uint32(len(yPlane)))
	ns = binary.LittleEndian.AppendUint32(ns, uint32(len(coPlane)))
	ns = binary.LittleEndian.AppendUint32(ns, uint32(len(cgPlane)))
	ns = binary.LittleEndian.AppendUint32(ns, 0)
	ns = append(ns, 1, 1, 0, 0) // colorLoss=1, subsampling=1
	ns = append(ns, yPlane...)
	ns = append(ns, coPlane...)
	ns = append(ns, cgPlane...)

	sub := subcodecRect(0, 0, w, h, subcodecNSCodec, ns)
	pkt := composition(0, 0, nil, nil, sub)
	dst := make([]byte, h*dstStride)
	dec := NewDecoder()
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	var seq byte
	for b.Loop() {
		pkt[1] = seq
		seq++
		if err := dec.Decode(pkt, w, h, dst, dstStride); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkClearSubcodec_Uncompressed_1080pStride(b *testing.B) {
	const (
		w, h      = 256, 128
		dstStride = 1920 * 4
	)
	raw := make([]byte, w*h*3)
	for i := range raw {
		raw[i] = byte(i * 37)
	}
	sub := subcodecRect(0, 0, w, h, subcodecUncompressed, raw)
	pkt := composition(0, 0, nil, nil, sub)
	dst := make([]byte, h*dstStride)
	dec := NewDecoder()
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	var seq byte
	for b.Loop() {
		pkt[1] = seq
		seq++
		if err := dec.Decode(pkt, w, h, dst, dstStride); err != nil {
			b.Fatal(err)
		}
	}
}

// Cold first-frame bands decode: a fresh Decoder per op decodes a small
// 8-column bands update, so every V-bar/short V-bar page allocation is paid
// on the first frame instead of being amortized across a session.
func BenchmarkClearBands_ColdFirstFrame(b *testing.B) {
	const (
		w, h  = 8, 12
		bandH = 12
	)
	rng := rand.New(rand.NewSource(108))
	bands := buildBenchBandMiss(rng, w, bandH, 1)
	pkt := composition(0, 0, nil, bands, nil)
	dst := make([]byte, w*h*4)
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		dec := NewDecoder()
		if err := dec.Decode(pkt, w, h, dst, w*4); err != nil {
			b.Fatal(err)
		}
	}
}

// Composite 3-layer ClearCodec IDE update: residual + V-bar text bands + short-run RLEX.
func BenchmarkClearComposite_IDE_1080pStride(b *testing.B) {
	const (
		w, h      = 512, 160
		bandH     = 20
		dstStride = 1920 * 4
	)
	rng := rand.New(rand.NewSource(107))
	dec := NewDecoder()
	dst := make([]byte, h*dstStride)

	warmBands := buildBenchBandMiss(rng, 512, bandH, 1)
	if err := dec.Decode(composition(0, 0, nil, warmBands, nil), w, h, dst, dstStride); err != nil {
		b.Fatal(err)
	}

	res := buildBenchResidual(rng, w, h)
	bands := buildBenchBandHit(rng, w, bandH, 4, 512) // top 80px text bands
	rlexPayload := buildBenchTextRLEX(rng, 192, 64)
	sub := subcodecRect(32, 96, 192, 64, subcodecRLEX, rlexPayload)
	pkt := composition(0, 1, res, bands, sub)

	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	seq := byte(1)
	for b.Loop() {
		pkt[1] = seq
		seq++
		if err := dec.Decode(pkt, w, h, dst, dstStride); err != nil {
			b.Fatal(err)
		}
	}
}
