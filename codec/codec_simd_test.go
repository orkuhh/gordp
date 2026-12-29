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

func TestPlanarDeltaRLESIMDMatchesScalar(t *testing.T) {
	if !useSIMD {
		t.Skip("SIMD not available")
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
			t.Fatalf("w=%d h=%d SIMD err: %v", w, h, errGot)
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

func TestYCoCgAndPlanarRGB_SIMDMatchesReference(t *testing.T) {
	if !useSIMD {
		t.Skip("SIMD not available")
	}
	rng := rand.New(rand.NewSource(2026))
	widths := []int{0, 1, 7, 8, 15, 16, 17, 31, 32, 33, 63, 64, 1920}
	for _, w := range widths {
		n16 := w >> 4
		y0 := make([]byte, w)
		y1 := make([]byte, w)
		cw := (w + 1) >> 1
		co420 := make([]byte, cw)
		cg420 := make([]byte, cw)
		co444 := make([]byte, w)
		cg444 := make([]byte, w)
		r := make([]byte, w)
		g := make([]byte, w)
		b := make([]byte, w)
		rng.Read(y0)
		rng.Read(y1)
		rng.Read(co420)
		rng.Read(cg420)
		rng.Read(co444)
		rng.Read(cg444)
		rng.Read(r)
		rng.Read(g)
		rng.Read(b)

		// planarRGBRowOpaqueSIMD
		gotRGB := make([]byte, w*4)
		wantRGB := make([]byte, w*4)
		for x := range n16 << 4 {
			wantRGB[x*4+0] = r[x]
			wantRGB[x*4+1] = g[x]
			wantRGB[x*4+2] = b[x]
			wantRGB[x*4+3] = 255
		}
		if n16 > 0 {
			planarRGBRowOpaqueSIMD(&r[0], &g[0], &b[0], &gotRGB[0], n16)
		}
		if !bytes.Equal(gotRGB, wantRGB) {
			t.Fatalf("planarRGBRowOpaqueSIMD w=%d mismatch", w)
		}

		for _, shift := range []uint{0, 1, 2, 3, 4, 5, 6} {
			shift8 := uint64(8 + shift)
			for _, swapRB := range []int{0, 1} {
				refPx := func(yv, cov, cgv byte) (byte, byte, byte) {
					yy := 512 + int(yv)
					co := int(int8(cov << shift))
					cg := int(int8(cgv << shift))
					if swapRB != 0 {
						return nsClampLUT[uint(yy-co-cg)&1023], nsClampLUT[uint(yy+cg)&1023], nsClampLUT[uint(yy+co-cg)&1023]
					}
					return nsClampLUT[uint(yy+co-cg)&1023], nsClampLUT[uint(yy+cg)&1023], nsClampLUT[uint(yy-co-cg)&1023]
				}

				got0 := make([]byte, w*4)
				got1 := make([]byte, w*4)
				want0 := make([]byte, w*4)
				want1 := make([]byte, w*4)
				for x := range n16 << 4 {
					cr, cg, cb := refPx(y0[x], co420[x>>1], cg420[x>>1])
					want0[x*4+0], want0[x*4+1], want0[x*4+2], want0[x*4+3] = cr, cg, cb, 255
					cr, cg, cb = refPx(y1[x], co420[x>>1], cg420[x>>1])
					want1[x*4+0], want1[x*4+1], want1[x*4+2], want1[x*4+3] = cr, cg, cb, 255
				}
				if n16 > 0 {
					yCoCg420RowOpaqueSIMD(&y0[0], &co420[0], &cg420[0], &got0[0], n16, shift8, swapRB)
				}
				if !bytes.Equal(got0, want0) {
					t.Fatalf("yCoCg420RowOpaqueSIMD w=%d shift=%d swap=%d mismatch", w, shift, swapRB)
				}
				clear(got0)
				if n16 > 0 {
					yCoCg420Row2OpaqueSIMD(&y0[0], &y1[0], &co420[0], &cg420[0], &got0[0], &got1[0], n16, shift8, swapRB)
				}
				if !bytes.Equal(got0, want0) || !bytes.Equal(got1, want1) {
					t.Fatalf("yCoCg420Row2OpaqueSIMD w=%d shift=%d swap=%d mismatch", w, shift, swapRB)
				}

				got444 := make([]byte, w*4)
				want444 := make([]byte, w*4)
				for x := range n16 << 4 {
					cr, cg, cb := refPx(y0[x], co444[x], cg444[x])
					want444[x*4+0], want444[x*4+1], want444[x*4+2], want444[x*4+3] = cr, cg, cb, 255
				}
				if n16 > 0 {
					yCoCg444RowOpaqueSIMD(&y0[0], &co444[0], &cg444[0], &got444[0], n16, shift8, swapRB)
				}
				if !bytes.Equal(got444, want444) {
					t.Fatalf("yCoCg444RowOpaqueSIMD w=%d shift=%d swap=%d mismatch", w, shift, swapRB)
				}
			}
		}
	}

	// Verify explicit 0 and negative count guards do not touch dst.
	sentinel := bytes.Repeat([]byte{0xCC}, 64)
	dst := bytes.Clone(sentinel)
	buf := make([]byte, 64)
	for _, n := range []int{0, -1, -16} {
		yCoCg420RowOpaqueSIMD(&buf[0], &buf[0], &buf[0], &dst[0], n, 8, 0)
		yCoCg420Row2OpaqueSIMD(&buf[0], &buf[0], &buf[0], &buf[0], &dst[0], &dst[0], n, 8, 0)
		yCoCg444RowOpaqueSIMD(&buf[0], &buf[0], &buf[0], &dst[0], n, 8, 0)
		planarRGBRowOpaqueSIMD(&buf[0], &buf[0], &buf[0], &dst[0], n)
		bgra32ToRGBASIMD(&buf[0], &dst[0], n)
		bgr24ToRGBASIMD(&buf[0], &dst[0], n)
		rgb565ToRGBASIMD(&buf[0], &dst[0], n)
		rgb555ToRGBASIMD(&buf[0], &dst[0], n)
		if !bytes.Equal(dst, sentinel) {
			t.Fatalf("SIMD kernel mutated dst for count=%d", n)
		}
	}
	if n := planarDecodeDeltaRowsSIMD(&buf[0], 0, &dst[0], 0, 1, &planarCtrlLUT[0].run, &planarZigZagLUT[0]); n != 0 {
		t.Fatalf("planarDecodeDeltaRowsSIMD(w=0) = %d, want 0", n)
	}
	if n := planarDecodeDeltaRowsSIMD(&buf[0], 0, &dst[0], 16, 0, &planarCtrlLUT[0].run, &planarZigZagLUT[0]); n != 0 {
		t.Fatalf("planarDecodeDeltaRowsSIMD(rows=0) = %d, want 0", n)
	}
	if n := planarDecodeDeltaRowsSIMD(&buf[0], -1, &dst[0], 16, 1, &planarCtrlLUT[0].run, &planarZigZagLUT[0]); n != -1 {
		t.Fatalf("planarDecodeDeltaRowsSIMD(srcLen=-1) = %d, want -1", n)
	}
}

func ycocgAlphaTestPixel(y, coByte, cgByte, a byte, shift uint) (byte, byte, byte, byte) {
	yy := 512 + int(y)
	co := int(int8(coByte << shift))
	cg := int(int8(cgByte << shift))
	return nsClampLUT[uint(yy+co-cg)&1023],
		nsClampLUT[uint(yy+cg)&1023],
		nsClampLUT[uint(yy-co-cg)&1023],
		a
}

func fillAlphaTestPlane(rng *rand.Rand, p []byte, phase int) {
	ext := [...]byte{0x00, 0x7F, 0x80, 0xFF}
	for i := range p {
		if (i+phase)%7 < 3 {
			p[i] = ext[(i+phase)%4]
		} else {
			p[i] = byte(rng.Intn(256))
		}
	}
}

func checkAlphaSIMDPrefix(t *testing.T, name string, got, want []byte, vecBytes int) {
	t.Helper()
	if !bytes.Equal(got[:vecBytes], want[:vecBytes]) {
		for i := 0; i < vecBytes; i++ {
			if got[i] != want[i] {
				t.Fatalf("%s: byte %d got %#x want %#x", name, i, got[i], want[i])
			}
		}
	}
	for i := vecBytes; i < len(got); i++ {
		if got[i] != 0xCC {
			t.Fatalf("%s: wrote past SIMD prefix at byte %d (prefix bytes %d)", name, i, vecBytes)
		}
	}
}

// TestYCoCgAlphaAndPlanarRGBARowSIMDMatchesReference checks all four new
// alpha kernels word-for-word against the scalar formula for every width
// 1..129, all shift values 0..6, extreme byte values, and random data.
func TestYCoCgAlphaAndPlanarRGBARowSIMDMatchesReference(t *testing.T) {
	if !useSIMD {
		t.Skip("SIMD not available")
	}
	rng := rand.New(rand.NewSource(20261229))
	const guard = 64
	for _, mode := range []string{"extremes", "random"} {
		for w := 1; w <= 129; w++ {
			n16 := w >> 4
			vecEnd := n16 << 4
			vecBytes := vecEnd * 4
			cw := (w + 1) >> 1
			y0 := make([]byte, w)
			y1 := make([]byte, w)
			a0 := make([]byte, w)
			a1 := make([]byte, w)
			co420 := make([]byte, cw)
			cg420 := make([]byte, cw)
			co444 := make([]byte, w)
			cg444 := make([]byte, w)
			rRow := make([]byte, w)
			gRow := make([]byte, w)
			bRow := make([]byte, w)
			if mode == "extremes" {
				ext := [...]byte{0x00, 0x7F, 0x80, 0xFF}
				fill := func(p []byte, phase int) {
					for i := range p {
						p[i] = ext[(i+phase)%4]
					}
				}
				fill(y0, 0)
				fill(y1, 1)
				fill(a0, 2)
				fill(a1, 3)
				fill(co420, 1)
				fill(cg420, 3)
				fill(co444, 2)
				fill(cg444, 0)
				fill(rRow, 0)
				fill(gRow, 1)
				fill(bRow, 2)
			} else {
				for _, p := range [][]byte{y0, y1, a0, a1, co420, cg420, co444, cg444, rRow, gRow, bRow} {
					rng.Read(p)
				}
			}

			if n16 > 0 {
				gotRGBA := bytes.Repeat([]byte{0xCC}, w*4+guard)
				wantRGBA := make([]byte, w*4)
				for x := 0; x < vecEnd; x++ {
					wantRGBA[4*x+0] = rRow[x]
					wantRGBA[4*x+1] = gRow[x]
					wantRGBA[4*x+2] = bRow[x]
					wantRGBA[4*x+3] = a0[x]
				}
				planarRGBARowSIMD(&rRow[0], &gRow[0], &bRow[0], &a0[0], &gotRGBA[0], n16)
				checkAlphaSIMDPrefix(t, "planarRGBARowSIMD", gotRGBA, wantRGBA, vecBytes)
			}

			for shift := uint(0); shift <= 6; shift++ {
				shift8 := uint64(8 + shift)
				want0 := make([]byte, w*4)
				want1 := make([]byte, w*4)
				want444 := make([]byte, w*4)
				for x := 0; x < vecEnd; x++ {
					r, g, b, a := ycocgAlphaTestPixel(y0[x], co420[x>>1], cg420[x>>1], a0[x], shift)
					want0[4*x+0], want0[4*x+1], want0[4*x+2], want0[4*x+3] = r, g, b, a
					r, g, b, a = ycocgAlphaTestPixel(y1[x], co420[x>>1], cg420[x>>1], a1[x], shift)
					want1[4*x+0], want1[4*x+1], want1[4*x+2], want1[4*x+3] = r, g, b, a
					r, g, b, a = ycocgAlphaTestPixel(y0[x], co444[x], cg444[x], a0[x], shift)
					want444[4*x+0], want444[4*x+1], want444[4*x+2], want444[4*x+3] = r, g, b, a
				}
				if n16 == 0 {
					continue
				}

				got420 := bytes.Repeat([]byte{0xCC}, w*4+guard)
				yCoCg420RowAlphaSIMD(&y0[0], &co420[0], &cg420[0], &a0[0], &got420[0], n16, shift8)
				checkAlphaSIMDPrefix(t, "yCoCg420RowAlphaSIMD", got420, want0, vecBytes)

				got0 := bytes.Repeat([]byte{0xCC}, w*4+guard)
				got1 := bytes.Repeat([]byte{0xCC}, w*4+guard)
				yCoCg420Row2AlphaSIMD(&y0[0], &y1[0], &co420[0], &cg420[0], &a0[0], &a1[0], &got0[0], &got1[0], n16, shift8)
				checkAlphaSIMDPrefix(t, "yCoCg420Row2AlphaSIMD row0", got0, want0, vecBytes)
				checkAlphaSIMDPrefix(t, "yCoCg420Row2AlphaSIMD row1", got1, want1, vecBytes)

				got444 := bytes.Repeat([]byte{0xCC}, w*4+guard)
				yCoCg444RowAlphaSIMD(&y0[0], &co444[0], &cg444[0], &a0[0], &got444[0], n16, shift8)
				checkAlphaSIMDPrefix(t, "yCoCg444RowAlphaSIMD", got444, want444, vecBytes)
			}
		}
	}
}

// TestYCoCgAlphaKernelsExhaustiveByteValues sweeps every byte value 0..255
// through each of Y, Co, Cg, and A across all shifts 0..6.
func TestYCoCgAlphaKernelsExhaustiveByteValues(t *testing.T) {
	if !useSIMD {
		t.Skip("SIMD not available")
	}
	const n = 512 // 512 pixels -> 256 4:2:0 chroma samples, covering every byte value
	const n16 = n / 16
	ext := [...]byte{0x00, 0x7F, 0x80, 0xFF}
	rng := rand.New(rand.NewSource(424242))
	y := make([]byte, n)
	a := make([]byte, n)
	co420 := make([]byte, n/2)
	cg420 := make([]byte, n/2)
	co444 := make([]byte, n)
	cg444 := make([]byte, n)
	for shift := uint(0); shift <= 6; shift++ {
		shift8 := uint64(8 + shift)
		// Each sweep runs every byte value 0..255 through one channel while
		// the other channels cover extremes / complementary values.
		for sweep := 0; sweep < 6; sweep++ {
			switch sweep {
			case 0: // Y and A sweeps (all 0..255 values in both channels)
				for i := 0; i < n; i++ {
					y[i] = byte(i)
					a[i] = byte(255 - i)
					co444[i] = ext[(i+1)%4]
					cg444[i] = ext[(i+3)%4]
				}
				for i := range co420 {
					co420[i] = ext[(i+1)%4]
					cg420[i] = ext[(i+3)%4]
				}
			case 1: // Co sweep
				for i := 0; i < n; i++ {
					y[i] = ext[i%4]
					a[i] = ext[(i*3)%4]
					co444[i] = byte(i)
					cg444[i] = byte(255 - i)
				}
				for i := range co420 {
					co420[i] = byte(i)
					cg420[i] = byte(255 - i)
				}
			case 2: // Cg sweep
				for i := 0; i < n; i++ {
					y[i] = ext[(i*3)%4]
					a[i] = ext[(i+1)%4]
					cg444[i] = byte(i)
					co444[i] = byte(255 - i)
				}
				for i := range cg420 {
					cg420[i] = byte(i)
					co420[i] = byte(255 - i)
				}
			case 3: // A sweep
				for i := 0; i < n; i++ {
					a[i] = byte(i)
					y[i] = ext[(i+2)%4]
					co444[i] = byte(i * 37)
					cg444[i] = byte(i * 91)
				}
				for i := range co420 {
					co420[i] = byte(i * 37)
					cg420[i] = byte(i * 91)
				}
			case 4: // all channels sweeping together
				for i := 0; i < n; i++ {
					y[i] = byte(i)
					a[i] = byte(i * 71)
					co444[i] = byte(i * 29)
					cg444[i] = byte(i * 53)
				}
				for i := range co420 {
					co420[i] = byte(i * 29)
					cg420[i] = byte(i * 53)
				}
			case 5: // random fuzz
				rng.Read(y)
				rng.Read(a)
				rng.Read(co420)
				rng.Read(cg420)
				rng.Read(co444)
				rng.Read(cg444)
			}
			want420 := make([]byte, n*4)
			want444 := make([]byte, n*4)
			for x := 0; x < n; x++ {
				r, g, b, al := ycocgAlphaTestPixel(y[x], co444[x], cg444[x], a[x], shift)
				want444[4*x+0], want444[4*x+1], want444[4*x+2], want444[4*x+3] = r, g, b, al
				r, g, b, al = ycocgAlphaTestPixel(y[x], co420[x>>1], cg420[x>>1], a[x], shift)
				want420[4*x+0], want420[4*x+1], want420[4*x+2], want420[4*x+3] = r, g, b, al
			}
			got420 := make([]byte, n*4)
			yCoCg420RowAlphaSIMD(&y[0], &co420[0], &cg420[0], &a[0], &got420[0], n16, shift8)
			if !bytes.Equal(got420, want420) {
				t.Fatalf("420RowAlpha sweep=%d shift=%d mismatch", sweep, shift)
			}
			got444 := make([]byte, n*4)
			yCoCg444RowAlphaSIMD(&y[0], &co444[0], &cg444[0], &a[0], &got444[0], n16, shift8)
			if !bytes.Equal(got444, want444) {
				t.Fatalf("444RowAlpha sweep=%d shift=%d mismatch", sweep, shift)
			}
			// Row2 must agree with two single-row conversions.
			got0 := make([]byte, n*4)
			got1 := make([]byte, n*4)
			yCoCg420Row2AlphaSIMD(&y[0], &y[0], &co420[0], &cg420[0], &a[0], &a[0], &got0[0], &got1[0], n16, shift8)
			if !bytes.Equal(got0, want420) || !bytes.Equal(got1, want420) {
				t.Fatalf("420Row2Alpha sweep=%d shift=%d mismatch", sweep, shift)
			}
		}
	}
}

func TestAlphaSIMDKernelZeroAndNegativeCountNoop(t *testing.T) {
	if !useSIMD {
		t.Skip("SIMD not available")
	}
	sentinel := bytes.Repeat([]byte{0xCC}, 64)
	dst := bytes.Clone(sentinel)
	buf := make([]byte, 64)
	for _, n := range []int{0, -1, -16} {
		yCoCg420RowAlphaSIMD(&buf[0], &buf[0], &buf[0], &buf[0], &dst[0], n, 8)
		yCoCg420Row2AlphaSIMD(&buf[0], &buf[0], &buf[0], &buf[0], &buf[0], &buf[0], &dst[0], &dst[0], n, 8)
		yCoCg444RowAlphaSIMD(&buf[0], &buf[0], &buf[0], &buf[0], &dst[0], n, 8)
		planarRGBARowSIMD(&buf[0], &buf[0], &buf[0], &buf[0], &dst[0], n)
		if !bytes.Equal(dst, sentinel) {
			t.Fatalf("alpha SIMD kernel mutated dst for count=%d", n)
		}
	}
}

func makeRawPlanarStream(header byte, planes ...[]byte) []byte {
	n := 1
	for _, p := range planes {
		n += len(p)
	}
	out := make([]byte, 0, n)
	out = append(out, header)
	for _, p := range planes {
		out = append(out, p...)
	}
	return out
}

func planarAlphaRef(mode int, w, h int, shift uint, cs, vFlip bool, planes [4][]byte, dst []byte, dstStride int) {
	cw := w
	if cs {
		cw = (w + 1) / 2
	}
	for y := 0; y < h; y++ {
		dstY := y
		if vFlip {
			dstY = h - 1 - y
		}
		out := dst[dstY*dstStride : dstY*dstStride+w*4]
		for x := 0; x < w; x++ {
			idx := y*w + x
			if mode == 0 {
				out[4*x+0] = planes[1][idx]
				out[4*x+1] = planes[2][idx]
				out[4*x+2] = planes[3][idx]
				out[4*x+3] = planes[0][idx]
				continue
			}
			var coB, cgB byte
			if cs {
				ci := (y>>1)*cw + (x >> 1)
				coB, cgB = planes[2][ci], planes[3][ci]
			} else {
				coB, cgB = planes[2][idx], planes[3][idx]
			}
			r, g, b, a := ycocgAlphaTestPixel(planes[1][idx], coB, cgB, planes[0][idx], shift)
			out[4*x+0], out[4*x+1], out[4*x+2], out[4*x+3] = r, g, b, a
		}
	}
}

func checkPaddedRows(t *testing.T, name string, dst []byte, dstStride, w, h, pad int, sentinel byte) {
	t.Helper()
	for y := 0; y < h; y++ {
		for x := w * 4; x < dstStride; x++ {
			if dst[y*dstStride+x] != sentinel {
				t.Fatalf("%s: clobbered stride padding row %d off %d", name, y, x)
			}
		}
	}
}

// TestPlanarAlphaDecodeSIMDMatchesReference exercises Planar CLL=0 alpha and
// AYCoCg CS/CS0 alpha decode end-to-end, including odd widths/heights, every
// color-loss level, padded source/destination strides, and vFlip.
func TestPlanarAlphaDecodeSIMDMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewSource(8080))
	widths := []int{1, 2, 3, 7, 8, 15, 16, 17, 31, 32, 33, 63, 64, 65, 127, 128, 129}
	heights := []int{1, 2, 3, 4, 5, 17}
	for _, w := range widths {
		for _, h := range heights {
			cw, ch := (w+1)/2, (h+1)/2
			aLen := w * h
			var planes444 [4][]byte
			for i := range planes444 {
				planes444[i] = make([]byte, aLen)
				fillAlphaTestPlane(rng, planes444[i], i)
			}
			// Planes for AYCoCg alpha: A, Y, Co, Cg.
			planesCS := [4][]byte{
				planes444[0],
				planes444[1],
				make([]byte, cw*ch),
				make([]byte, cw*ch),
			}
			fillAlphaTestPlane(rng, planesCS[2], 11)
			fillAlphaTestPlane(rng, planesCS[3], 12)

			for _, vFlip := range []bool{false, true} {
				pad := 4 + (w % 7)
				dstStride := w*4 + pad
				const sentinel = byte(0xA5)
				got := bytes.Repeat([]byte{sentinel}, h*dstStride)
				want := bytes.Repeat([]byte{sentinel}, h*dstStride)

				// CLL=0 raw A/R/G/B planes.
				src := makeRawPlanarStream(0, planes444[:]...)
				planarAlphaRef(0, w, h, 0, false, vFlip, planes444, want, dstStride)
				if err := DecodePlanarInto(got, dstStride, src, w, h, vFlip); err != nil {
					t.Fatalf("CLL0 alpha w=%d h=%d vFlip=%v: %v", w, h, vFlip, err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("CLL0 alpha mismatch w=%d h=%d vFlip=%v", w, h, vFlip)
				}
				checkPaddedRows(t, "CLL0 alpha", got, dstStride, w, h, pad, sentinel)

				// AYCoCg alpha, both CS and 4:4:4, all CLL 1..7.
				for cll := 1; cll <= 7; cll++ {
					shift := uint(cll - 1)
					for _, cs := range []bool{false, true} {
						header := byte(cll)
						if cs {
							header |= PlanarFlagCS
						}
						var src []byte
						ps := planes444
						if cs {
							src = makeRawPlanarStream(header, planesCS[:]...)
							ps = planesCS
						} else {
							src = makeRawPlanarStream(header, planes444[:]...)
						}
						clear(want)
						for i := range want {
							want[i] = sentinel
						}
						planarAlphaRef(1, w, h, shift, cs, vFlip, ps, want, dstStride)
						for i := range got {
							got[i] = sentinel
						}
						if err := DecodePlanarInto(got, dstStride, src, w, h, vFlip); err != nil {
							t.Fatalf("AYCoCg alpha w=%d h=%d cll=%d cs=%v vFlip=%v: %v", w, h, cll, cs, vFlip, err)
						}
						if !bytes.Equal(got, want) {
							t.Fatalf("AYCoCg alpha mismatch w=%d h=%d cll=%d cs=%v vFlip=%v", w, h, cll, cs, vFlip)
						}
						checkPaddedRows(t, "AYCoCg alpha", got, dstStride, w, h, pad, sentinel)
					}
				}
			}
		}
	}
}

func makeRawNSCodecStream(colorLoss byte, subsampling bool, planes [4][]byte) []byte {
	n := 20
	for _, p := range planes {
		n += len(p)
	}
	out := make([]byte, 0, n)
	hdr := make([]byte, 20)
	for i, p := range planes {
		binary.LittleEndian.PutUint32(hdr[4*i:], uint32(len(p)))
	}
	hdr[16] = colorLoss
	if subsampling {
		hdr[17] = 1
	}
	out = append(out, hdr...)
	for _, p := range planes {
		out = append(out, p...)
	}
	return out
}

func nscodecAlphaRef(w, h int, shift uint, subsampling bool, planes [4][]byte, dst []byte, dstStride int, vFlip bool) {
	yStride, cStride := w, w
	if subsampling {
		yStride = roundUpToMultiple(w, 8)
		cStride = yStride / 2
	}
	for y := 0; y < h; y++ {
		dstY := y
		if vFlip {
			dstY = h - 1 - y
		}
		out := dst[dstY*dstStride : dstY*dstStride+w*4]
		for x := 0; x < w; x++ {
			var coB, cgB byte
			if subsampling {
				ci := (y>>1)*cStride + (x >> 1)
				coB = planes[1][ci]
				cgB = planes[2][ci]
			} else {
				ci := y*w + x
				coB = planes[1][ci]
				cgB = planes[2][ci]
			}
			r, g, b, a := ycocgAlphaTestPixel(planes[0][y*yStride+x], coB, cgB, planes[3][y*w+x], shift)
			out[4*x+0], out[4*x+1], out[4*x+2], out[4*x+3] = r, g, b, a
		}
	}
}

// TestNSCodecAlphaDecodeSIMDMatchesReference exercises NSCodec 4:2:0 and
// 4:4:4 alpha decode end-to-end including padded luma rows, odd sizes, every
// color-loss level, padded destination strides, and vFlip.
func TestNSCodecAlphaDecodeSIMDMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewSource(9090))
	widths := []int{1, 2, 3, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65, 127, 128, 129}
	heights := []int{1, 2, 3, 4, 5, 17}
	for _, w := range widths {
		for _, h := range heights {
			rw := roundUpToMultiple(w, 8)
			rh := roundUpToMultiple(h, 2)
			planes444 := [4][]byte{
				make([]byte, w*h),
				make([]byte, w*h),
				make([]byte, w*h),
				make([]byte, w*h),
			}
			for i := range planes444 {
				fillAlphaTestPlane(rng, planes444[i], i)
			}
			planesCS := [4][]byte{
				make([]byte, rw*h),
				make([]byte, (rw/2)*(rh/2)),
				make([]byte, (rw/2)*(rh/2)),
				make([]byte, w*h),
			}
			for i := range planesCS {
				fillAlphaTestPlane(rng, planesCS[i], i+7)
			}
			for _, vFlip := range []bool{false, true} {
				pad := 4 + (w % 7)
				dstStride := w*4 + pad
				const sentinel = byte(0x5A)
				for cll := 1; cll <= 7; cll++ {
					shift := uint(cll - 1)
					for _, subsampling := range []bool{false, true} {
						planes := planes444
						if subsampling {
							planes = planesCS
						}
						src := makeRawNSCodecStream(byte(cll), subsampling, planes)
						got := bytes.Repeat([]byte{sentinel}, h*dstStride)
						want := bytes.Repeat([]byte{sentinel}, h*dstStride)
						nscodecAlphaRef(w, h, shift, subsampling, planes, want, dstStride, vFlip)
						if err := DecodeNSCodecInto(got, dstStride, src, w, h, vFlip); err != nil {
							t.Fatalf("NSCodec alpha w=%d h=%d cll=%d sub=%v vFlip=%v: %v", w, h, cll, subsampling, vFlip, err)
						}
						if !bytes.Equal(got, want) {
							t.Fatalf("NSCodec alpha mismatch w=%d h=%d cll=%d sub=%v vFlip=%v", w, h, cll, subsampling, vFlip)
						}
						checkPaddedRows(t, "NSCodec alpha", got, dstStride, w, h, pad, sentinel)
					}
				}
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
