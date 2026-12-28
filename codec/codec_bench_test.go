package codec

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"
)

func makeBenchNSCodecStream(w, h int) []byte {
	// Subsampled 2x2: luma rw*h, chroma (rw/2)*(rh/2) with RLE-compressible runs.
	rw := roundUpToMultiple(w, 8)
	rh := roundUpToMultiple(h, 2)
	yRLE := encodeSimpleNSCRLE(rw*h, 0x64)
	coRLE := encodeSimpleNSCRLE((rw/2)*(rh/2), 0x10)
	cgRLE := encodeSimpleNSCRLE((rw/2)*(rh/2), 0xf0)
	hdr := make([]byte, 20)
	binary.LittleEndian.PutUint32(hdr[0:], uint32(len(yRLE)))
	binary.LittleEndian.PutUint32(hdr[4:], uint32(len(coRLE)))
	binary.LittleEndian.PutUint32(hdr[8:], uint32(len(cgRLE)))
	binary.LittleEndian.PutUint32(hdr[12:], 0) // opaque alpha
	hdr[16] = 1
	hdr[17] = 1
	out := make([]byte, 0, len(hdr)+len(yRLE)+len(coRLE)+len(cgRLE))
	out = append(out, hdr...)
	out = append(out, yRLE...)
	out = append(out, coRLE...)
	out = append(out, cgRLE...)
	return out
}

func encodeSimpleNSCRLE(total int, val byte) []byte {
	// Emits a single long run covering total-4 bytes followed by 4 raw end bytes.
	if total <= 4 {
		return bytes.Repeat([]byte{val}, total)
	}
	run := uint32(total - 4)
	out := []byte{val, val, 0xff, 0, 0, 0, 0, val, val, val, val}
	binary.LittleEndian.PutUint32(out[3:7], run)
	return out
}

// encodeMixedNSCRLE encodes a realistic UI/text plane using MS-RDPNSC RLE
// (literals, short runs 2..256, long runs >256, and 4 raw trailing bytes).
func encodeMixedNSCRLE(plane []byte) []byte {
	if len(plane) <= 4 {
		return append([]byte(nil), plane...)
	}
	limit := len(plane) - 4
	out := make([]byte, 0, len(plane)/2)
	for pos := 0; pos < limit; {
		v := plane[pos]
		if pos == limit-1 {
			out = append(out, v)
			pos++
			break
		}
		n := 1
		for pos+n < limit && plane[pos+n] == v {
			n++
		}
		if n >= 2 {
			if n <= 256 {
				out = append(out, v, v, byte(n-2))
			} else {
				out = append(out, v, v, 0xff)
				out = binary.LittleEndian.AppendUint32(out, uint32(n))
			}
			pos += n
		} else {
			out = append(out, v)
			pos++
		}
	}
	out = append(out, plane[limit:]...)
	if len(out) >= len(plane) {
		return append([]byte(nil), plane...)
	}
	return out
}

func makeRealisticUIPlane(rng *rand.Rand, w, h int) []byte {
	p := make([]byte, w*h)
	for y := range h {
		row := p[y*w : (y+1)*w]
		for x := 0; x < w; {
			switch rng.Intn(10) {
			case 0, 1: // short literal glyph edges
				n := min(w-x, 1+rng.Intn(6))
				for k := range n {
					row[x+k] = byte(32 + rng.Intn(192))
				}
				x += n
			case 2, 3, 4, 5: // short solid run (character spacing / UI controls)
				n := min(w-x, 3+rng.Intn(16))
				v := byte(0x1e + rng.Intn(4)*0x30)
				for k := range n {
					row[x+k] = v
				}
				x += n
			default: // background run
				n := min(w-x, 24+rng.Intn(140))
				v := byte(0x1e)
				for k := range n {
					row[x+k] = v
				}
				x += n
			}
		}
	}
	return p
}

func makeBenchNSCodecMixedStream(rng *rand.Rand, w, h int, subsampling, withAlpha bool) []byte {
	rw := roundUpToMultiple(w, 8)
	rh := roundUpToMultiple(h, 2)
	yW, yH := w, h
	cW, cH := w, h
	if subsampling {
		yW, yH = rw, h
		cW, cH = rw/2, rh/2
	}
	yRLE := encodeMixedNSCRLE(makeRealisticUIPlane(rng, yW, yH))
	coRLE := encodeMixedNSCRLE(makeRealisticUIPlane(rng, cW, cH))
	cgRLE := encodeMixedNSCRLE(makeRealisticUIPlane(rng, cW, cH))
	var aRLE []byte
	if withAlpha {
		aPlane := make([]byte, w*h)
		for i := range aPlane {
			aPlane[i] = 0xff
		}
		aRLE = encodeMixedNSCRLE(aPlane)
	}
	hdr := make([]byte, 20)
	binary.LittleEndian.PutUint32(hdr[0:], uint32(len(yRLE)))
	binary.LittleEndian.PutUint32(hdr[4:], uint32(len(coRLE)))
	binary.LittleEndian.PutUint32(hdr[8:], uint32(len(cgRLE)))
	binary.LittleEndian.PutUint32(hdr[12:], uint32(len(aRLE)))
	hdr[16] = 1
	if subsampling {
		hdr[17] = 1
	}
	out := make([]byte, 0, len(hdr)+len(yRLE)+len(coRLE)+len(cgRLE)+len(aRLE))
	out = append(out, hdr...)
	out = append(out, yRLE...)
	out = append(out, coRLE...)
	out = append(out, cgRLE...)
	out = append(out, aRLE...)
	return out
}

func makeBenchPlanarTextRGBA(rng *rand.Rand, w, h int) []byte {
	rgba := make([]byte, w*h*4)
	// Simulate IDE/terminal text: dark background, periodic horizontal code lines,
	// high vertical scanline similarity (delta=0 runs) between repeated rows.
	for y := range h {
		inTextBand := (y%20) >= 4 && (y%20) <= 16
		for x := range w {
			o := (y*w + x) * 4
			if inTextBand && x >= 60 && x < w-80 && ((x/8+y/20)%7 != 0) && ((x+y)%5 == 0) {
				rgba[o], rgba[o+1], rgba[o+2], rgba[o+3] = 0xd4, 0xd4, 0xd4, 0xff
			} else if x < 56 {
				rgba[o], rgba[o+1], rgba[o+2], rgba[o+3] = 0x25, 0x25, 0x26, 0xff
			} else {
				rgba[o], rgba[o+1], rgba[o+2], rgba[o+3] = 0x1e, 0x1e, 0x1e, 0xff
			}
		}
		// Add occasional syntax highlight blocks.
		if inTextBand && rng.Intn(4) == 0 {
			sx := 80 + rng.Intn(max(1, w-160))
			for x := sx; x < min(w, sx+24); x++ {
				o := (y*w + x) * 4
				rgba[o], rgba[o+1], rgba[o+2] = 0x56, 0x9c, 0xd6
			}
		}
	}
	return rgba
}

func BenchmarkNSCodecRLE_1080p(b *testing.B) {
	expected := 1920 * 1080
	comp := encodeSimpleNSCRLE(expected, 0x7f)
	b.SetBytes(int64(expected))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := NSCodecRLEDecompress(comp, expected)
		if len(got) != expected {
			b.Fatalf("len=%d", len(got))
		}
	}
}

func BenchmarkNSCodecRLE_1080p_MixedUI(b *testing.B) {
	rng := rand.New(rand.NewSource(501))
	plane := makeRealisticUIPlane(rng, 1920, 1080)
	comp := encodeMixedNSCRLE(plane)
	b.SetBytes(int64(len(plane)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := NSCodecRLEDecompress(comp, len(plane))
		if len(got) != len(plane) {
			b.Fatalf("len=%d", len(got))
		}
	}
}

func BenchmarkDecodeNSCodec_1080p(b *testing.B) {
	stream := makeBenchNSCodecStream(1920, 1080)
	b.SetBytes(1920 * 1080 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := DecodeNSCodecToRGBA(stream, 1920, 1080)
		if len(got) != 1920*1080*4 {
			b.Fatalf("len=%d", len(got))
		}
	}
}

func BenchmarkDecodeNSCodec_1080p_MixedRLE(b *testing.B) {
	rng := rand.New(rand.NewSource(502))
	stream := makeBenchNSCodecMixedStream(rng, 1920, 1080, true, false)
	b.SetBytes(1920 * 1080 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := DecodeNSCodecToRGBA(stream, 1920, 1080)
		if len(got) != 1920*1080*4 {
			b.Fatalf("len=%d", len(got))
		}
	}
}

func BenchmarkDecodeNSCodec_1080p_NoSubsample(b *testing.B) {
	rng := rand.New(rand.NewSource(503))
	stream := makeBenchNSCodecMixedStream(rng, 1920, 1080, false, false)
	b.SetBytes(1920 * 1080 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := DecodeNSCodecToRGBA(stream, 1920, 1080)
		if len(got) != 1920*1080*4 {
			b.Fatalf("len=%d", len(got))
		}
	}
}

func BenchmarkDecodeNSCodec_64x64_Tile(b *testing.B) {
	rng := rand.New(rand.NewSource(504))
	stream := makeBenchNSCodecMixedStream(rng, 64, 64, true, false)
	b.SetBytes(64 * 64 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := DecodeNSCodecToRGBA(stream, 64, 64)
		if len(got) != 64*64*4 {
			b.Fatalf("len=%d", len(got))
		}
	}
}

func BenchmarkDecodePlanar_1080p(b *testing.B) {
	const w, h = 1920, 1080
	cw, ch := (w+1)/2, (h+1)/2
	yPlane := make([]byte, w*h)
	coPlane := make([]byte, cw*ch)
	cgPlane := make([]byte, cw*ch)
	for y := range h {
		for x := range w {
			yPlane[y*w+x] = byte((x / 32) ^ (y / 32))
		}
	}
	for i := range coPlane {
		coPlane[i] = byte(i%8) - 4
		cgPlane[i] = byte((i/4)%8) - 4
	}
	var buf bytes.Buffer
	// CLL=1, CS=1, RLE=1, NoAlpha=1 => 0x01 | 0x08 | 0x10 | 0x20 = 0x39
	buf.WriteByte(PlanarFlagNoAlpha | PlanarFlagRLE | PlanarFlagCS | 1)
	buf.Write(planarRLEEncode(yPlane, w, h))
	buf.Write(planarRLEEncode(coPlane, cw, ch))
	buf.Write(planarRLEEncode(cgPlane, cw, ch))
	src := buf.Bytes()

	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := DecodePlanar(src, w, h)
		if err != nil || len(got) != w*h*4 {
			b.Fatalf("err=%v len=%d", err, len(got))
		}
	}
}

// Lossless RGB (CLL=0, RLE=1, NoAlpha=1) IDE/text frame with heavy delta=0 runs.
func BenchmarkDecodePlanar_1080p_CLL0_Text(b *testing.B) {
	const w, h = 1920, 1080
	rng := rand.New(rand.NewSource(505))
	rgba := makeBenchPlanarTextRGBA(rng, w, h)
	src := planarEncode(rgba, w, h, planarTestOpts{rle: true, alpha: false, cs: false, cll: 0})
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := DecodePlanar(src, w, h)
		if err != nil || len(got) != w*h*4 {
			b.Fatalf("err=%v len=%d", err, len(got))
		}
	}
}

// Bottom-up bitmap update path (vFlip=true) with lossless CLL=0 text.
func BenchmarkDecompressPlanar_1080p_vFlip(b *testing.B) {
	const w, h = 1920, 1080
	rng := rand.New(rand.NewSource(506))
	rgba := makeBenchPlanarTextRGBA(rng, w, h)
	src := planarEncode(rgba, w, h, planarTestOpts{rle: true, alpha: false, cs: true, cll: 1})
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := DecompressPlanar(src, w, h)
		if len(got) != w*h*4 {
			b.Fatalf("len=%d", len(got))
		}
	}
}

// 4:4:4 YCoCg (CS=0, CLL=1, RLE=1, NoAlpha=1) at 1080p.
func BenchmarkDecodePlanar_1080p_CS0(b *testing.B) {
	const w, h = 1920, 1080
	rng := rand.New(rand.NewSource(507))
	rgba := makeBenchPlanarTextRGBA(rng, w, h)
	src := planarEncode(rgba, w, h, planarTestOpts{rle: true, alpha: false, cs: false, cll: 1})
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := DecodePlanar(src, w, h)
		if err != nil || len(got) != w*h*4 {
			b.Fatalf("err=%v len=%d", err, len(got))
		}
	}
}

// Small 64x64 Planar dirty tile (common in EGFX incremental desktop updates).
func BenchmarkDecodePlanar_64x64_Tile(b *testing.B) {
	const w, h = 64, 64
	rng := rand.New(rand.NewSource(508))
	rgba := makeBenchPlanarTextRGBA(rng, w, h)
	src := planarEncode(rgba, w, h, planarTestOpts{rle: true, alpha: false, cs: true, cll: 1})
	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := DecodePlanar(src, w, h)
		if err != nil || len(got) != w*h*4 {
			b.Fatalf("err=%v len=%d", err, len(got))
		}
	}
}

func BenchmarkRGB565ToRGBA_1080p(b *testing.B) {
	const n = 1920 * 1080
	src := make([]byte, n*2)
	dst := make([]byte, n*4)
	for i := 0; i < len(src); i += 2 {
		src[i] = byte(i)
		src[i+1] = byte(i >> 3)
	}
	b.SetBytes(n * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		RGB565ToRGBA(src, dst)
	}
}

// Random full-16-bit photographic RGB565 input exposing 256 KB LUT L1/L2 misses.
func BenchmarkRGB565ToRGBA_1080p_RandomPhoto(b *testing.B) {
	const n = 1920 * 1080
	rng := rand.New(rand.NewSource(509))
	src := make([]byte, n*2)
	rng.Read(src)
	dst := make([]byte, n*4)
	b.SetBytes(n * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		RGB565ToRGBA(src, dst)
	}
}

func BenchmarkBGR24ToRGBA_1080p(b *testing.B) {
	const n = 1920 * 1080
	src := make([]byte, n*3)
	dst := make([]byte, n*4)
	for i := range src {
		src[i] = byte(i)
	}
	b.SetBytes(n * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		BGR24ToRGBA(src, dst)
	}
}

func BenchmarkBGRA32ToRGBA_1080p(b *testing.B) {
	const n = 1920 * 1080
	src := make([]byte, n*4)
	dst := make([]byte, n*4)
	for i := range src {
		src[i] = byte(i)
	}
	b.SetBytes(n * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		BGRA32ToRGBA(src, dst)
	}
}

func BenchmarkRGB555ToRGBA_1080p(b *testing.B) {
	const n = 1920 * 1080
	rng := rand.New(rand.NewSource(510))
	src := make([]byte, n*2)
	rng.Read(src)
	dst := make([]byte, n*4)
	b.SetBytes(n * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		RGB555ToRGBA(src, dst)
	}
}

func BenchmarkPalette8ToRGBA_1080p(b *testing.B) {
	const n = 1920 * 1080
	rng := rand.New(rand.NewSource(511))
	src := make([]byte, n)
	rng.Read(src)
	dst := make([]byte, n*4)
	pal := DefaultPalette()
	b.SetBytes(n * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		pal.ToRGBA(src, dst)
	}
}

// makeBenchAlphaRGBA builds a deterministic w×h RGBA frame with varying RGB and
// alpha values suitable for alpha-path decode benchmarks.
func makeBenchAlphaRGBA(w, h int) []byte {
	rgba := make([]byte, w*h*4)
	for y := range h {
		for x := range w {
			o := (y*w + x) * 4
			rgba[o] = byte(x + y*3)
			rgba[o+1] = byte(x/3 ^ y)
			rgba[o+2] = byte(x ^ (y / 2))
			rgba[o+3] = byte((x*255)/max(w-1, 1)) ^ byte(y*31)
		}
	}
	return rgba
}

func benchmarkDecodePlanarIntoAlpha(b *testing.B, w, h int, o planarTestOpts) {
	src := planarEncode(makeBenchAlphaRGBA(w, h), w, h, o)
	dst := make([]byte, w*h*4)
	if err := DecodePlanarInto(dst, w*4, src, w, h, false); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(w * h * 4))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := DecodePlanarInto(dst, w*4, src, w, h, false); err != nil {
			b.Fatal(err)
		}
	}
}

// Raw (uncompressed) alpha planes: isolates Planar CLL=0 A/R/G/B interleave.
func BenchmarkDecodePlanar_1080p_AlphaRaw(b *testing.B) {
	benchmarkDecodePlanarIntoAlpha(b, 1920, 1080, planarTestOpts{rle: false, alpha: true, cs: false, cll: 0})
}

// Planar AYCoCg with chroma subsampling and alpha plane.
func BenchmarkDecodePlanar_1080p_AlphaCS(b *testing.B) {
	benchmarkDecodePlanarIntoAlpha(b, 1920, 1080, planarTestOpts{rle: false, alpha: true, cs: true, cll: 1})
}

// Planar AYCoCg 4:4:4 (CS=0) with alpha plane.
func BenchmarkDecodePlanar_1080p_AlphaCS0(b *testing.B) {
	benchmarkDecodePlanarIntoAlpha(b, 1920, 1080, planarTestOpts{rle: false, alpha: true, cs: false, cll: 1})
}

func makeBenchNSCodecRawAlphaStream(w, h int, colorLoss byte, subsampling bool) []byte {
	rw := roundUpToMultiple(w, 8)
	rh := roundUpToMultiple(h, 2)
	ySize, coSize, cgSize, aSize := w*h, w*h, w*h, w*h
	if subsampling {
		ySize = rw * h
		coSize = (rw / 2) * (rh / 2)
		cgSize = coSize
	}
	mkPlane := func(n, seed int) []byte {
		p := make([]byte, n)
		for i := range p {
			p[i] = byte(i*3 + seed*37)
			if i%17 == 0 {
				p[i] ^= 0x80
			}
		}
		return p
	}
	planes := [4][]byte{
		mkPlane(ySize, 1),
		mkPlane(coSize, 2),
		mkPlane(cgSize, 3),
		mkPlane(aSize, 4),
	}
	hdr := make([]byte, 20)
	for i, p := range planes {
		binary.LittleEndian.PutUint32(hdr[4*i:], uint32(len(p)))
	}
	hdr[16] = colorLoss
	if subsampling {
		hdr[17] = 1
	}
	out := make([]byte, 0, len(hdr)+ySize+coSize+cgSize+aSize)
	out = append(out, hdr...)
	for _, p := range planes {
		out = append(out, p...)
	}
	return out
}

func benchmarkDecodeNSCodecIntoAlpha(b *testing.B, w, h int, subsampling bool) {
	src := makeBenchNSCodecRawAlphaStream(w, h, 1, subsampling)
	dst := make([]byte, w*h*4)
	if err := DecodeNSCodecInto(dst, w*4, src, w, h, false); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(w * h * 4))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := DecodeNSCodecInto(dst, w*4, src, w, h, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeNSCodec_1080p_AlphaCS(b *testing.B) {
	benchmarkDecodeNSCodecIntoAlpha(b, 1920, 1080, true)
}

func BenchmarkDecodeNSCodec_1080p_Alpha444(b *testing.B) {
	benchmarkDecodeNSCodecIntoAlpha(b, 1920, 1080, false)
}

// 4K (3840×2160) alpha paths.
func BenchmarkDecodePlanar_4K_AlphaRaw(b *testing.B) {
	benchmarkDecodePlanarIntoAlpha(b, 3840, 2160, planarTestOpts{rle: false, alpha: true, cs: false, cll: 0})
}

func BenchmarkDecodePlanar_4K_AlphaCS(b *testing.B) {
	benchmarkDecodePlanarIntoAlpha(b, 3840, 2160, planarTestOpts{rle: false, alpha: true, cs: true, cll: 1})
}

func BenchmarkDecodePlanar_4K_AlphaCS0(b *testing.B) {
	benchmarkDecodePlanarIntoAlpha(b, 3840, 2160, planarTestOpts{rle: false, alpha: true, cs: false, cll: 1})
}

func BenchmarkDecodeNSCodec_4K_AlphaCS(b *testing.B) {
	benchmarkDecodeNSCodecIntoAlpha(b, 3840, 2160, true)
}

func BenchmarkDecodeNSCodec_4K_Alpha444(b *testing.B) {
	benchmarkDecodeNSCodecIntoAlpha(b, 3840, 2160, false)
}
