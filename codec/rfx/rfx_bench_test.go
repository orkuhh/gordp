package rfx

import (
	"encoding/binary"
	"math/rand"
	"sync"
	"testing"
)

func makeBenchRFXCoeffs(seed int64, sparse bool) [3][]int16 {
	rng := rand.New(rand.NewSource(seed))
	var comps [3][]int16
	for c := range comps {
		buf := make([]int16, TilePixels)
		for i := range buf {
			var density float64
			var scale int
			switch {
			case i >= offsetLL3: // LL3
				density, scale = 0.9, 64
			case i >= offsetHL3: // level 3
				if sparse {
					density, scale = 0.25, 24
				} else {
					density, scale = 0.70, 48
				}
			case i >= offsetHL2: // level 2
				if sparse {
					density, scale = 0.10, 12
				} else {
					density, scale = 0.55, 24
				}
			default: // level 1 (HL1/LH1/HH1)
				if sparse {
					density, scale = 0.03, 6
				} else {
					density, scale = 0.35, 10
				}
			}
			if c > 0 {
				density *= 0.5
				scale = max(2, scale/2)
			}
			if rng.Float64() < density {
				buf[i] = int16(rng.Intn(2*scale+1) - scale)
			}
		}
		comps[c] = buf
	}
	return comps
}

func encodeBenchRFXComponent(mode uint8, coeffs []int16) []byte {
	tmp := append([]int16(nil), coeffs...)
	for i := offsetLL3 + 63; i > offsetLL3; i-- {
		tmp[i] -= tmp[i-1]
	}
	return rlgrEncode(mode, tmp)
}

func buildBenchRFXFrame(mode uint8, numTiles int, sparse bool, seed int64) []byte {
	le := binary.LittleEndian
	// Build 4 distinct tiles and cycle them to keep setup fast while avoiding trivial single-tile predictability.
	var encoded [4][3][]byte
	for k := range encoded {
		comps := makeBenchRFXCoeffs(seed+int64(k)*17, sparse)
		for c := range 3 {
			encoded[k][c] = encodeBenchRFXComponent(mode, comps[c])
		}
	}

	// TS_RFX_CODEC_QUANT: 5 bytes (10 nibbles >= 1). Typical values 6..8.
	qPacked := []byte{0x66, 0x76, 0x77, 0x78, 0x88}

	var tilesBuf []byte
	for i := range numTiles {
		comp := encoded[i&3]
		tl := uint32(19 + len(comp[0]) + len(comp[1]) + len(comp[2]))
		tilesBuf = le.AppendUint16(tilesBuf, BlockTile)
		tilesBuf = le.AppendUint32(tilesBuf, tl)
		tilesBuf = append(tilesBuf, 0, 0, 0) // quantIdxY, Cb, Cr
		tilesBuf = le.AppendUint16(tilesBuf, uint16(i%30))
		tilesBuf = le.AppendUint16(tilesBuf, uint16(i/30))
		tilesBuf = le.AppendUint16(tilesBuf, uint16(len(comp[0])))
		tilesBuf = le.AppendUint16(tilesBuf, uint16(len(comp[1])))
		tilesBuf = le.AppendUint16(tilesBuf, uint16(len(comp[2])))
		tilesBuf = append(tilesBuf, comp[0]...)
		tilesBuf = append(tilesBuf, comp[1]...)
		tilesBuf = append(tilesBuf, comp[2]...)
	}

	// BlockFrameBegin (6 hdr + 2 chan + 6 body = 14)
	var out []byte
	out = le.AppendUint16(out, BlockFrameBegin)
	out = le.AppendUint32(out, 14)
	out = append(out, 1, 0)
	out = le.AppendUint32(out, 1) // frameIdx
	out = le.AppendUint16(out, 1) // numRegions

	// BlockRegion (6 hdr + 2 chan + 3 + 8 + 4 = 23)
	out = le.AppendUint16(out, BlockRegion)
	out = le.AppendUint32(out, 23)
	out = append(out, 1, 0)
	out = append(out, 1) // regionFlags
	out = le.AppendUint16(out, 1)
	out = le.AppendUint16(out, 0)
	out = le.AppendUint16(out, 0)
	out = le.AppendUint16(out, 1920)
	out = le.AppendUint16(out, 1080)
	out = le.AppendUint16(out, BlockRegionType)
	out = le.AppendUint16(out, 1)

	// BlockExtension / BlockTileset
	entFlag := EntropyRLGR3
	if mode == RLGR1 {
		entFlag = EntropyRLGR1
	}
	props := uint16(entFlag) << 10
	tsLen := uint32(6 + 2 + 14 + len(qPacked) + len(tilesBuf))
	out = le.AppendUint16(out, BlockExtension)
	out = le.AppendUint32(out, tsLen)
	out = append(out, 1, 0)
	out = le.AppendUint16(out, BlockTileset)
	out = le.AppendUint16(out, 0)
	out = le.AppendUint16(out, props)
	out = append(out, 1, 64) // numQuant=1, tileSize=64
	out = le.AppendUint16(out, uint16(numTiles))
	out = le.AppendUint32(out, uint32(len(tilesBuf)))
	out = append(out, qPacked...)
	out = append(out, tilesBuf...)

	// BlockFrameEnd (6 hdr + 2 chan = 8)
	out = le.AppendUint16(out, BlockFrameEnd)
	out = le.AppendUint32(out, 8)
	out = append(out, 1, 0)
	return out
}

func BenchmarkRFX_Frame_RLGR1_510Tiles(b *testing.B) {
	ctx := NewContext()
	ctx.EntropyMode = RLGR1
	data := buildBenchRFXFrame(RLGR1, 510, false, 301)
	if _, err := ParseRFXMessage(data, ctx); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(510 * TileRGBASize)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := ParseRFXMessage(data, ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRFX_Frame_RLGR3_16Tiles(b *testing.B) {
	ctx := NewContext()
	if _, err := ParseRFXMessage(sampleHeader, ctx); err != nil {
		b.Fatal(err)
	}
	data := tilesetStream(16)
	if _, err := ParseRFXMessage(data, ctx); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(16 * TileRGBASize)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := ParseRFXMessage(data, ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRFX_Frame_RLGR3_4Tiles(b *testing.B) {
	ctx := NewContext()
	if _, err := ParseRFXMessage(sampleHeader, ctx); err != nil {
		b.Fatal(err)
	}
	data := tilesetStream(4)
	if _, err := ParseRFXMessage(data, ctx); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(4 * TileRGBASize)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := ParseRFXMessage(data, ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRFX_Frame_SparseText_64Tiles(b *testing.B) {
	ctx := NewContext()
	ctx.EntropyMode = RLGR3
	data := buildBenchRFXFrame(RLGR3, 64, true, 302)
	if _, err := ParseRFXMessage(data, ctx); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(64 * TileRGBASize)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := ParseRFXMessage(data, ctx); err != nil {
			b.Fatal(err)
		}
	}
}

// Small dirty-rect RLGR1 frames (2-4 tiles).
func benchRFXFrameTiles(b *testing.B, mode uint8, numTiles int, seed int64) {
	ctx := NewContext()
	ctx.EntropyMode = mode
	data := buildBenchRFXFrame(mode, numTiles, false, seed)
	if _, err := ParseRFXMessage(data, ctx); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(numTiles) * TileRGBASize)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := ParseRFXMessage(data, ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRFX_Frame_RLGR1_2Tiles(b *testing.B) {
	benchRFXFrameTiles(b, RLGR1, 2, 303)
}

func BenchmarkRFX_Frame_RLGR1_3Tiles(b *testing.B) {
	benchRFXFrameTiles(b, RLGR1, 3, 303)
}

func BenchmarkRFX_Frame_RLGR1_4Tiles(b *testing.B) {
	benchRFXFrameTiles(b, RLGR1, 4, 303)
}

// Four independent decoders on separate Contexts decoding a 4-tile frame
// concurrently: measures multi-decoder throughput sharing the worker pool.
func BenchmarkRFX_Concurrent4Decoders_4Tiles(b *testing.B) {
	data := buildBenchRFXFrame(RLGR1, 4, false, 304)
	const nDecoders = 4
	contexts := make([]*Context, nDecoders)
	for i := range contexts {
		ctx := NewContext()
		ctx.EntropyMode = RLGR1
		if _, err := ParseRFXMessage(data, ctx); err != nil {
			b.Fatal(err)
		}
		contexts[i] = ctx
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
				_, errs[i] = ParseRFXMessage(data, contexts[i])
				done[i] <- struct{}{}
			}
		}(i)
	}
	b.SetBytes(nDecoders * 4 * TileRGBASize)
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

// Per-stage microbenchmarks isolating RLGR1/RLGR3, Dequantize, InverseDWT, and YCbCrToRGBA.
func BenchmarkRFX_Stage_RLGR1_Sparse(b *testing.B) {
	comps := makeBenchRFXCoeffs(310, true)
	enc := encodeBenchRFXComponent(RLGR1, comps[0])
	out := make([]int16, TilePixels)
	b.SetBytes(TilePixels * 2)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := rlgrDecode(RLGR1, enc, out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRFX_Stage_RLGR1_Dense(b *testing.B) {
	comps := makeBenchRFXCoeffs(311, false)
	enc := encodeBenchRFXComponent(RLGR1, comps[0])
	out := make([]int16, TilePixels)
	b.SetBytes(TilePixels * 2)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := rlgrDecode(RLGR1, enc, out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRFX_Stage_RLGR3_Sparse(b *testing.B) {
	comps := makeBenchRFXCoeffs(312, true)
	enc := encodeBenchRFXComponent(RLGR3, comps[0])
	out := make([]int16, TilePixels)
	b.SetBytes(TilePixels * 2)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := rlgrDecode(RLGR3, enc, out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRFX_Stage_RLGR3_Dense(b *testing.B) {
	comps := makeBenchRFXCoeffs(313, false)
	enc := encodeBenchRFXComponent(RLGR3, comps[0])
	out := make([]int16, TilePixels)
	b.SetBytes(TilePixels * 2)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := rlgrDecode(RLGR3, enc, out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRFX_Stage_Dequantize(b *testing.B) {
	comps := makeBenchRFXCoeffs(314, false)
	buf := make([]int16, TilePixels)
	q := quantValues{6, 6, 6, 7, 7, 7, 8, 8, 8, 9}
	b.SetBytes(TilePixels * 2)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		copy(buf, comps[0])
		if err := dequantize(buf, &q); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRFX_Stage_InverseDWT(b *testing.B) {
	comps := makeBenchRFXCoeffs(315, false)
	buf := make([]int16, TilePixels)
	tmp := make([]int16, TilePixels)
	b.SetBytes(TilePixels * 2)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		copy(buf, comps[0])
		inverseDWT(buf, tmp)
	}
}

func BenchmarkRFX_Stage_YCbCrToRGBA(b *testing.B) {
	comps := makeBenchRFXCoeffs(316, false)
	tmp := make([]int16, TilePixels)
	for c := range comps {
		inverseDWT(comps[c], tmp)
	}
	out := make([]byte, TileRGBASize)
	b.SetBytes(TileRGBASize)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		yCbCrToRGBA(comps[0], comps[1], comps[2], out)
	}
}
