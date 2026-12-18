package codec

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"
)

func TestRGB565ToRGBA_Exhaustive(t *testing.T) {
	// Test all 65536 possible RGB565 values at once (covers AVX2 main loop)
	// plus every tail length 0..35.
	src := make([]byte, 65536*2)
	want := make([]byte, 65536*4)
	for pel := 0; pel < 65536; pel++ {
		binary.LittleEndian.PutUint16(src[pel*2:], uint16(pel))
		r := (pel & 0xF800) >> 11
		g := (pel & 0x07E0) >> 5
		b := pel & 0x001F
		r = (r << 3) | (r >> 2)
		g = (g << 2) | (g >> 4)
		b = (b << 3) | (b >> 2)
		want[pel*4+0] = byte(r)
		want[pel*4+1] = byte(g)
		want[pel*4+2] = byte(b)
		want[pel*4+3] = 255
	}
	got := make([]byte, len(want))
	RGB565ToRGBA(src, got)
	if !bytes.Equal(got, want) {
		for i := 0; i < 65536; i++ {
			if !bytes.Equal(got[i*4:i*4+4], want[i*4:i*4+4]) {
				t.Fatalf("RGB565 pel=0x%04x: got %x want %x", i, got[i*4:i*4+4], want[i*4:i*4+4])
			}
		}
	}
	for n := 0; n <= 35; n++ {
		off := n * 17
		g := make([]byte, n*4)
		RGB565ToRGBA(src[off*2:(off+n)*2], g)
		if !bytes.Equal(g, want[off*4:(off+n)*4]) {
			t.Fatalf("RGB565 tail n=%d mismatch", n)
		}
	}
}

func TestRGB555ToRGBA_Exhaustive(t *testing.T) {
	// Test all 65536 uint16 values including bit 15 = 0 and bit 15 = 1.
	src := make([]byte, 65536*2)
	want := make([]byte, 65536*4)
	for pel := 0; pel < 65536; pel++ {
		binary.LittleEndian.PutUint16(src[pel*2:], uint16(pel))
		r := (pel & 0x7C00) >> 10
		g := (pel & 0x03E0) >> 5
		b := pel & 0x001F
		r = (r << 3) | (r >> 2)
		g = (g << 3) | (g >> 2)
		b = (b << 3) | (b >> 2)
		want[pel*4+0] = byte(r)
		want[pel*4+1] = byte(g)
		want[pel*4+2] = byte(b)
		want[pel*4+3] = 255
	}
	got := make([]byte, len(want))
	RGB555ToRGBA(src, got)
	if !bytes.Equal(got, want) {
		for i := 0; i < 65536; i++ {
			if !bytes.Equal(got[i*4:i*4+4], want[i*4:i*4+4]) {
				t.Fatalf("RGB555 pel=0x%04x: got %x want %x", i, got[i*4:i*4+4], want[i*4:i*4+4])
			}
		}
	}
	for n := 0; n <= 35; n++ {
		off := 32750 + n*7
		g := make([]byte, n*4)
		RGB555ToRGBA(src[off*2:(off+n)*2], g)
		if !bytes.Equal(g, want[off*4:(off+n)*4]) {
			t.Fatalf("RGB555 tail n=%d mismatch", n)
		}
	}
}

func TestBGR24BGRA32Palette_ExactLengths(t *testing.T) {
	rng := rand.New(rand.NewSource(99))
	pal := DefaultPalette()
	for n := 0; n <= 65; n++ {
		// BGR24
		src24 := make([]byte, n*3)
		rng.Read(src24)
		got24 := make([]byte, n*4)
		want24 := make([]byte, n*4)
		for i := 0; i < n; i++ {
			want24[i*4+0] = src24[i*3+2]
			want24[i*4+1] = src24[i*3+1]
			want24[i*4+2] = src24[i*3+0]
			want24[i*4+3] = 255
		}
		BGR24ToRGBA(src24, got24)
		if !bytes.Equal(got24, want24) {
			t.Fatalf("BGR24 n=%d mismatch", n)
		}

		// BGRA32
		src32 := make([]byte, n*4)
		rng.Read(src32)
		got32 := make([]byte, n*4)
		want32 := make([]byte, n*4)
		for i := 0; i < n; i++ {
			want32[i*4+0] = src32[i*4+2]
			want32[i*4+1] = src32[i*4+1]
			want32[i*4+2] = src32[i*4+0]
			want32[i*4+3] = 255
		}
		BGRA32ToRGBA(src32, got32)
		if !bytes.Equal(got32, want32) {
			t.Fatalf("BGRA32 n=%d mismatch", n)
		}

		// Palette8
		src8 := make([]byte, n)
		rng.Read(src8)
		got8 := make([]byte, n*4)
		want8 := make([]byte, n*4)
		for i := 0; i < n; i++ {
			copy(want8[i*4:i*4+4], pal[src8[i]][:])
		}
		pal.ToRGBA(src8, got8)
		if !bytes.Equal(got8, want8) {
			t.Fatalf("Palette8 n=%d mismatch", n)
		}
	}
}

func TestRLE32AndEdgeRowDeltas(t *testing.T) {
	rng := rand.New(rand.NewSource(77))
	for i := range 20000 {
		w, h := 1+rng.Intn(24), 1+rng.Intn(8)
		src := randomOrders(rng, 1+rng.Intn(40))
		a, b := make([]byte, w*h*4), make([]byte, w*h*4)
		ok := RLEDecompress32(src, a, w*4)
		rleDecompressRef(Pixel32, src, b, w*4)
		if ok && !bytes.Equal(a, b) {
			t.Fatalf("case %d bpp=4 mismatch", i)
		}
		a15, b15 := make([]byte, w*h*2), make([]byte, w*h*2)
		ok15 := RLEDecompress15(src, a15, w*2)
		rleDecompressRef(Pixel15, src, b15, w*2)
		if ok15 && !bytes.Equal(a15, b15) {
			t.Fatalf("case %d bpp=15 mismatch", i)
		}
	}
	// Edge rowDelta values (0, 1, 2, 3, 4, 5, 7) across all bpp.
	for _, rd := range []int{0, 1, 2, 3, 4, 5, 7} {
		for range 500 {
			src := randomOrders(rng, 1+rng.Intn(20))
			for _, tc := range []struct {
				bpp int
				got func([]byte, []byte, int) bool
				ref func([]byte, []byte, int) bool
			}{
				{1, RLEDecompress8, func(s, d []byte, r int) bool { return rleDecompressRef(Pixel8, s, d, r) }},
				{2, RLEDecompress16, func(s, d []byte, r int) bool { return rleDecompressRef(Pixel16, s, d, r) }},
				{3, RLEDecompress24, func(s, d []byte, r int) bool { return rleDecompressRef(Pixel24, s, d, r) }},
				{4, RLEDecompress32, func(s, d []byte, r int) bool { return rleDecompressRef(Pixel32, s, d, r) }},
			} {
				a, b := make([]byte, 32*tc.bpp), make([]byte, 32*tc.bpp)
				if tc.got(src, a, rd) {
					tc.ref(src, b, rd)
					if !bytes.Equal(a, b) {
						t.Fatalf("rd=%d bpp=%d mismatch", rd, tc.bpp)
					}
				}
			}
		}
	}
}

func TestIntoAPIsPreserveStridePadding(t *testing.T) {
	const (
		w, h      = 37, 19
		padBytes  = 20
		dstStride = w*4 + padBytes
		sentinel  = 0xA5
	)
	rng := rand.New(rand.NewSource(123))

	// Planar with custom stride
	srcRGBA := make([]byte, w*h*4)
	rng.Read(srcRGBA)
	for i := 3; i < len(srcRGBA); i += 4 {
		srcRGBA[i] = 255
	}
	planarStream := make([]byte, 1+w*h*3)
	planarStream[0] = PlanarFlagNoAlpha
	off := 1
	for c := 0; c < 3; c++ {
		for i := 0; i < w*h; i++ {
			planarStream[off] = srcRGBA[i*4+c]
			off++
		}
	}
	wantPlanar, err := DecodePlanar(planarStream, w, h)
	if err != nil {
		t.Fatalf("DecodePlanar: %v", err)
	}
	dst := bytes.Repeat([]byte{sentinel}, h*dstStride)
	if err := DecodePlanarInto(dst, dstStride, planarStream, w, h, false); err != nil {
		t.Fatalf("DecodePlanarInto: %v", err)
	}
	for y := 0; y < h; y++ {
		row := dst[y*dstStride : y*dstStride+w*4]
		if !bytes.Equal(row, wantPlanar[y*w*4:(y+1)*w*4]) {
			t.Fatalf("DecodePlanarInto row %d mismatch", y)
		}
		for x := w * 4; x < dstStride; x++ {
			if dst[y*dstStride+x] != sentinel {
				t.Fatalf("DecodePlanarInto clobbered stride padding at row %d off %d", y, x)
			}
		}
	}

	// ProcessBitmapInto with custom stride (uncompressed 24-bit)
	raw24 := make([]byte, w*h*3)
	rng.Read(raw24)
	pal := DefaultPalette()
	wantBmp := ProcessBitmapPalette(raw24, w, h, 24, false, w*3, false, &pal)
	dst = bytes.Repeat([]byte{sentinel}, h*dstStride)
	if !ProcessBitmapInto(dst, dstStride, raw24, w, h, 24, false, w*3, false, &pal) {
		t.Fatalf("ProcessBitmapInto failed")
	}
	for y := 0; y < h; y++ {
		row := dst[y*dstStride : y*dstStride+w*4]
		if !bytes.Equal(row, wantBmp[y*w*4:(y+1)*w*4]) {
			t.Fatalf("ProcessBitmapInto row %d mismatch", y)
		}
		for x := w * 4; x < dstStride; x++ {
			if dst[y*dstStride+x] != sentinel {
				t.Fatalf("ProcessBitmapInto clobbered stride padding at row %d off %d", y, x)
			}
		}
	}
}

func TestPlanarDeltaRLEAVX2MatchesScalar(t *testing.T) {
	if !useAVX2 {
		t.Skip("AVX2 not available")
	}
	rng := rand.New(rand.NewSource(707))
	for _, w := range []int{1, 2, 7, 15, 16, 17, 31, 32, 47, 48, 63, 64, 65, 80, 127, 128, 193} {
		h := 1 + rng.Intn(8)
		plane := make([]byte, w*h)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if y > 0 && rng.Intn(3) != 0 {
					plane[y*w+x] = plane[(y-1)*w+x] + byte(rng.Intn(3)-1)
				} else {
					plane[y*w+x] = byte(rng.Intn(256))
				}
			}
		}
		rle := planarEncodePlaneRLETest(plane, w, h)
		got := make([]byte, w*h)
		nGot, errGot := planarDecodePlaneRLE(rle, got, w, h)
		if errGot != nil {
			t.Fatalf("w=%d h=%d AVX2 err: %v", w, h, errGot)
		}
		if nGot != len(rle) || !bytes.Equal(got, plane) {
			t.Fatalf("w=%d h=%d round-trip mismatch (n=%d/%d)", w, h, nGot, len(rle))
		}
		// Truncated stream must error identically without panicking.
		if len(rle) > 1 {
			if _, err := planarDecodePlaneRLE(rle[:len(rle)-1], got, w, h); err == nil {
				t.Fatalf("w=%d h=%d truncated stream succeeded", w, h)
			}
		}
	}
}

func planarEncodePlaneRLETest(plane []byte, w, h int) []byte {
	var out []byte
	emit := func(vals []byte) {
		var prev byte
		for i := 0; i < len(vals); {
			// Check for an extended run repeating prev (0 at start of row).
			if vals[i] == prev {
				run := 0
				for i+run < len(vals) && vals[i+run] == prev && run < 47 {
					run++
				}
				if run >= 32 {
					out = append(out, byte((run-32)<<4)|2)
					i += run
					continue
				}
				if run >= 16 {
					out = append(out, byte((run-16)<<4)|1)
					i += run
					continue
				}
				if run >= 3 {
					out = append(out, byte(run))
					i += run
					continue
				}
			}
			// Check for raw=1 + run=(run-1) of a new value.
			v := vals[i]
			run := 1
			for i+run < len(vals) && vals[i+run] == v && run < 16 {
				run++
			}
			if run >= 4 {
				out = append(out, (1<<4)|byte(run-1), v)
				prev = v
				i += run
				continue
			}
			raw := 0
			for raw < 15 && i+raw < len(vals) {
				raw++
			}
			out = append(out, byte(raw<<4))
			out = append(out, vals[i:i+raw]...)
			prev = vals[i+raw-1]
			i += raw
		}
	}
	emit(plane[:w])
	delta := make([]byte, w)
	for y := 1; y < h; y++ {
		for x := 0; x < w; x++ {
			d := int8(plane[y*w+x] - plane[(y-1)*w+x])
			if d >= 0 {
				delta[x] = byte(d) << 1
			} else {
				delta[x] = (byte(-d) << 1) - 1
			}
		}
		emit(delta)
	}
	return out
}
