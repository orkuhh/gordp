package codec

import (
	"bytes"
	"math/rand"
	"testing"
)

// ---- a test encoder, written from [MS-RDPEGDI] 3.1.9 and FreeRDP's
// planar encoder, used to make streams with every feature combination ----

// planarDeltaEncode turns a plane into its RLE input form: the first row as
// is, every later row as sign-magnitude differences to the row above,
// truncated to 8 bits (FreeRDP freerdp_bitmap_planar_delta_encode_plane).
func planarDeltaEncode(p []byte, w, h int) []byte {
	out := make([]byte, len(p))
	copy(out, p[:w])
	for y := 1; y < h; y++ {
		for x := range w {
			d := int8(int(p[y*w+x]) - int(p[(y-1)*w+x]))
			if d >= 0 {
				out[y*w+x] = byte(d) << 1
			} else {
				out[y*w+x] = byte((-int(d))<<1 - 1)
			}
		}
	}
	return out
}

// planarRLEEncode RLE-encodes a plane. Runs of equal values (of at least 3,
// as the spec asks) become RUN segments, using the extended run lengths for
// long runs; everything else is RAW.
func planarRLEEncode(p []byte, w, h int) []byte {
	d := planarDeltaEncode(p, w, h)
	var out []byte
	for y := range h {
		row := d[y*w : (y+1)*w]
		x := 0
		var raw []byte
		flushRaw := func(run int) {
			for len(raw) > 15 {
				out = append(out, 15<<4)
				out = append(out, raw[:15]...)
				raw = raw[15:]
			}
			// A short run rides along in the control byte with the raw
			// bytes (run lengths 3..15).
			out = append(out, byte(len(raw))<<4|byte(run))
			out = append(out, raw...)
			raw = raw[:0]
		}
		for x < w {
			// The value a run repeats is the last raw value, or 0 at the
			// start of a row.
			var last byte
			if len(raw) > 0 {
				last = raw[len(raw)-1]
			} else if x > 0 {
				last = row[x-1]
			}
			n := 0
			for x+n < w && row[x+n] == last {
				n++
			}
			// Only use a run when "last" is what the decoder will repeat:
			// right after raw bytes in this segment, or at the row start
			// (value 0).
			if n >= 3 && (len(raw) > 0 || x == 0) {
				for n > 0 {
					switch {
					case n >= 32:
						r := min(n-32, 15)
						if len(raw) > 0 {
							flushRaw(0)
						}
						out = append(out, byte(r)<<4|2)
						x += r + 32
						n -= r + 32
					case n >= 16:
						r := min(n-16, 15)
						if len(raw) > 0 {
							flushRaw(0)
						}
						out = append(out, byte(r)<<4|1)
						x += r + 16
						n -= r + 16
					case n >= 3:
						flushRaw(n)
						x += n
						n = 0
					default:
						raw = append(raw, row[x:x+n]...)
						x += n
						n = 0
					}
				}
				continue
			}
			raw = append(raw, row[x])
			x++
		}
		if len(raw) > 0 {
			flushRaw(0)
		}
	}
	return out
}

type planarTestOpts struct {
	rle, alpha, cs bool
	cll            int
	pad            bool
}

// planarEncode builds a planar stream for rgba (R,G,B,A, rows in stream
// order). For YCoCg it applies the forward transform of [MS-RDPEGDI]
// 3.1.9.1.2 (lifting form), colour loss reduction, and 2×2 averaging for
// chroma subsampling. Without an alpha plane it exchanges R and B first, the
// way Microsoft servers do for 24 bpp sources.
func planarEncode(rgba []byte, w, h int, o planarTestOpts) []byte {
	n := w * h
	pa, p0, p1, p2 := make([]byte, n), make([]byte, n), make([]byte, n), make([]byte, n)
	co9, cg9 := make([]int, n), make([]int, n)
	for i := range n {
		r, g, b := int(rgba[4*i]), int(rgba[4*i+1]), int(rgba[4*i+2])
		pa[i] = rgba[4*i+3]
		if o.cll == 0 {
			p0[i], p1[i], p2[i] = byte(r), byte(g), byte(b)
			continue
		}
		if !o.alpha {
			r, b = b, r
		}
		co := r - b
		t := b + co>>1
		cg := g - t
		p0[i] = byte(t + cg>>1)
		co9[i], cg9[i] = co, cg
	}
	cw, ch := w, h
	if o.cll != 0 {
		if o.cs {
			cw, ch = (w+1)/2, (h+1)/2
		}
		p1, p2 = make([]byte, cw*ch), make([]byte, cw*ch)
		for cy := range ch {
			for cx := range cw {
				var sco, scg, k int
				for dy := range 2 {
					for dx := range 2 {
						x, y := cx*2+dx, cy*2+dy
						if !o.cs {
							x, y = cx, cy
						}
						if x < w && y < h {
							sco += co9[y*w+x]
							scg += cg9[y*w+x]
							k++
						}
						if !o.cs {
							break
						}
					}
					if !o.cs {
						break
					}
				}
				p1[cy*cw+cx] = byte((sco / k) >> o.cll)
				p2[cy*cw+cx] = byte((scg / k) >> o.cll)
			}
		}
	}
	hdr := byte(o.cll)
	if o.cs {
		hdr |= PlanarFlagCS
	}
	if o.rle {
		hdr |= PlanarFlagRLE
	}
	if !o.alpha {
		hdr |= PlanarFlagNoAlpha
	}
	out := []byte{hdr}
	add := func(p []byte, pw, ph int) {
		if o.rle {
			out = append(out, planarRLEEncode(p, pw, ph)...)
		} else {
			out = append(out, p...)
		}
	}
	if o.alpha {
		add(pa, w, h)
	}
	add(p0, w, h)
	add(p1, cw, ch)
	add(p2, cw, ch)
	if o.pad && !o.rle {
		out = append(out, 0)
	}
	return out
}

func randomImage(rng *rand.Rand, w, h int, smooth bool) []byte {
	p := make([]byte, w*h*4)
	if !smooth {
		rng.Read(p)
		return p
	}
	// Mostly flat areas with some noise, so runs and small deltas occur.
	for y := range h {
		for x := range w {
			i := (y*w + x) * 4
			p[i] = byte(x * 255 / max(w-1, 1))
			p[i+1] = byte(y * 255 / max(h-1, 1))
			p[i+2] = byte((x / 5 * 40) ^ (y / 3 * 17))
			p[i+3] = byte(255 - x)
			if rng.Intn(8) == 0 {
				p[i+rng.Intn(4)] = byte(rng.Intn(256))
			}
		}
	}
	return p
}

// ---- basic behaviour ----

func TestDecodePlanar_BadArguments(t *testing.T) {
	for _, tc := range []struct {
		src  []byte
		w, h int
	}{
		{nil, 4, 4},
		{[]byte{}, 4, 4},
		{[]byte{PlanarFlagNoAlpha, 1, 2, 3}, 0, 1},
		{[]byte{PlanarFlagNoAlpha, 1, 2, 3}, 1, 0},
		{[]byte{PlanarFlagNoAlpha, 1, 2, 3}, -1, -1},
		{[]byte{PlanarFlagNoAlpha, 1, 2, 3}, 1 << 20, 1 << 20},
		{[]byte{PlanarFlagNoAlpha | PlanarFlagCS, 1, 2, 3}, 1, 1}, // CS without CLL
		{[]byte{PlanarFlagNoAlpha, 1, 2}, 1, 1},                   // short raw
		{[]byte{PlanarFlagNoAlpha | PlanarFlagRLE, 0x10, 1}, 1, 1},
	} {
		if out, err := DecodePlanar(tc.src, tc.w, tc.h); err == nil {
			t.Errorf("DecodePlanar(%x, %d, %d) = %x, want error", tc.src, tc.w, tc.h, out)
		}
		if out := DecompressPlanar(tc.src, tc.w, tc.h); out != nil {
			t.Errorf("DecompressPlanar(%x, %d, %d) = %x, want nil", tc.src, tc.w, tc.h, out)
		}
	}
}

func TestDecodePlanar_RawOrientationAndAlpha(t *testing.T) {
	// 2×2, raw with alpha. Stream rows: row0 = (A0,R0..), row1.
	src := []byte{
		0,              // header: ARGB, raw, alpha plane present
		10, 11, 12, 13, // A
		20, 21, 22, 23, // R
		30, 31, 32, 33, // G
		40, 41, 42, 43, // B
		0x00, // pad byte (ignored)
	}
	got, err := DecodePlanar(src, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{
		20, 30, 40, 10, 21, 31, 41, 11,
		22, 32, 42, 12, 23, 33, 43, 13,
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("DecodePlanar = %v, want %v", got, want)
	}
	// Bitmap updates are bottom-up: DecompressPlanar flips the rows.
	flipped := []byte{
		22, 32, 42, 12, 23, 33, 43, 13,
		20, 30, 40, 10, 21, 31, 41, 11,
	}
	if got := DecompressPlanar(src, 2, 2); !bytes.Equal(got, flipped) {
		t.Fatalf("DecompressPlanar = %v, want %v", got, flipped)
	}
	// Without the pad byte it decodes the same.
	if got, err := DecodePlanar(src[:len(src)-1], 2, 2); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("without pad: %v, %v", got, err)
	}
	// One byte short is an error.
	if _, err := DecodePlanar(src[:len(src)-2], 2, 2); err == nil {
		t.Fatal("short raw: no error")
	}
}

func TestDecodePlanar_RawNoAlpha(t *testing.T) {
	src := []byte{PlanarFlagNoAlpha, 0xFF, 0x80, 0x40}
	got, err := DecodePlanar(src, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{0xFF, 0x80, 0x40, 0xFF}; !bytes.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestPlanarRLEPlane(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  []byte
		w, h int
		want []byte
	}{
		{"raw", []byte{0x40, 0x11, 0x22, 0x33, 0x44}, 4, 1, []byte{0x11, 0x22, 0x33, 0x44}},
		{"raw+run", []byte{0x24, 0xAA, 0xBB}, 6, 1, []byte{0xAA, 0xBB, 0xBB, 0xBB, 0xBB, 0xBB}},
		{"run at row start repeats 0", []byte{0x03, 0x10, 0x05}, 4, 1, []byte{0, 0, 0, 5}},
		{"extended run 16", []byte{0x10, 0x07, 0x01}, 17, 1, append([]byte{7}, bytes.Repeat([]byte{7}, 16)...)},
		{"extended run 16+3", []byte{0x10, 0x07, 0x31}, 20, 1, bytes.Repeat([]byte{7}, 20)},
		{"extended run 32+15", []byte{0x10, 0x09, 0xF2}, 48, 1, bytes.Repeat([]byte{9}, 48)},
		{
			// Second row: deltas +2 (4), -3 (5), then a run of 3 more
			// pixels repeating the last delta (-3) per column.
			"delta row",
			[]byte{0x50, 10, 20, 30, 40, 50, 0x23, 4, 5},
			5, 2,
			[]byte{10, 20, 30, 40, 50, 12, 17, 27, 37, 47},
		},
		{
			// Deltas wrap modulo 256: 255 -> 0 is +1 (wraps), 0 -> 255
			// encoded as -1.
			"delta wraps",
			[]byte{0x20, 255, 0, 0x20, 2, 1},
			2, 2,
			[]byte{255, 0, 0, 255},
		},
		{
			// A zero run on a delta row copies the row above.
			"delta run copies row above",
			[]byte{0x30, 1, 2, 3, 0x03},
			3, 2,
			[]byte{1, 2, 3, 1, 2, 3},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, err := planarSkipPlaneRLE(tc.src, tc.w, tc.h)
			if err != nil || n != len(tc.src) {
				t.Fatalf("skip = %d, %v; want %d", n, err, len(tc.src))
			}
			dst := make([]byte, tc.w*tc.h)
			n, err = planarDecodePlaneRLE(tc.src, dst, tc.w, tc.h)
			if err != nil || n != len(tc.src) {
				t.Fatalf("decode = %d, %v; want %d", n, err, len(tc.src))
			}
			if !bytes.Equal(dst, tc.want) {
				t.Fatalf("got %v want %v", dst, tc.want)
			}
		})
	}
}

// planarSkipPlaneRLE returns the number of bytes one RLE plane of w×h
// occupies, checking that every scanline is exactly w pixels and that the
// data is all there (FreeRDP planar_skip_plane_rle).
func planarSkipPlaneRLE(src []byte, w, h int) (int, error) {
	pos := 0
	for range h {
		for x := 0; x < w; {
			if pos >= len(src) {
				return 0, errPlanarShort
			}
			ctrl := planarCtrlLUT[src[pos]]
			pos++
			run, raw := int(ctrl.run), int(ctrl.raw)
			x += raw + run
			if x > w {
				return 0, errPlanarTooMany
			}
			if len(src)-pos < raw {
				return 0, errPlanarShort
			}
			pos += raw
		}
	}
	return pos, nil
}

func TestPlanarRLEPlaneErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  []byte
		w, h int
	}{
		{"no data", nil, 1, 1},
		{"missing raw bytes", []byte{0x40}, 4, 1},
		{"too many pixels", []byte{0x50, 1, 2, 3, 4, 5}, 4, 1},
		{"run too long", []byte{0x01}, 4, 1},
		{"missing row", []byte{0x10, 1}, 1, 2},
		{"only empty control bytes", []byte{0x00, 0x00, 0x00}, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := planarSkipPlaneRLE(tc.src, tc.w, tc.h); err == nil {
				t.Error("skip: no error")
			}
			if _, err := planarDecodePlaneRLE(tc.src, make([]byte, tc.w*tc.h), tc.w, tc.h); err == nil {
				t.Error("decode: no error")
			}
		})
	}
}

func TestDecodePlanar_YCoCgKnownValues(t *testing.T) {
	// 1×1, CLL 1, raw, alpha plane present (no R/B swap).
	// R=200,G=100,B=50: Co=150, t=125, Cg=-25, Y=112.
	// Stored: Co>>1=75, Cg>>1=-13 (0xF3).
	// Decode: co=75, cg=-13: R=112+75+13=200, G=99, B=112-75+13=50.
	src := []byte{1, 0x80, 112, 75, 0xF3}
	got, err := DecodePlanar(src, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{200, 99, 50, 0x80}; !bytes.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	// The same planes without alpha decode with R and B exchanged.
	src = []byte{1 | PlanarFlagNoAlpha, 112, 75, 0xF3}
	got, err = DecodePlanar(src, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{50, 99, 200, 0xFF}; !bytes.Equal(got, want) {
		t.Fatalf("no alpha: got %v want %v", got, want)
	}
	// Clamping: R = Y+co saturates at 255 and at 0.
	got, _ = DecodePlanar([]byte{1, 0xFF, 255, 127, 0}, 1, 1)
	if want := []byte{255, 255, 128, 255}; !bytes.Equal(got, want) {
		t.Fatalf("clamp high: got %v want %v", got, want)
	}
	got, _ = DecodePlanar([]byte{1, 0xFF, 0, 0x80, 0}, 1, 1)
	if want := []byte{0, 0, 128, 255}; !bytes.Equal(got, want) {
		t.Fatalf("clamp low: got %v want %v", got, want)
	}
}

func TestDecodePlanar_ChromaSubsamplingExpansion(t *testing.T) {
	// 3×3, CLL 1, CS, raw, no alpha: chroma planes are 2×2, each value
	// covering a 2×2 block (1×2, 2×1, 1×1 at the odd edges).
	const w, h = 3, 3
	luma := []byte{100, 100, 100, 100, 100, 100, 100, 100, 100}
	co := []byte{10, 20, 30, 40}
	cg := []byte{0, 0, 0, 0}
	src := append([]byte{1 | PlanarFlagCS | PlanarFlagNoAlpha}, luma...)
	src = append(src, co...)
	src = append(src, cg...)
	got, err := DecodePlanar(src, w, h)
	if err != nil {
		t.Fatal(err)
	}
	// With Cg=0 and no alpha (R/B swapped): R = Y - co, B = Y + co.
	wantCo := []int{10, 10, 20, 10, 10, 20, 30, 30, 40}
	for i, c := range wantCo {
		if got[4*i] != byte(100-c) || got[4*i+1] != 100 || got[4*i+2] != byte(100+c) || got[4*i+3] != 255 {
			t.Fatalf("pixel %d: %v, want co %d", i, got[4*i:4*i+4], c)
		}
	}
	// One chroma byte short is an error.
	if _, err := DecodePlanar(src[:len(src)-1], w, h); err == nil {
		t.Fatal("short subsampled raw: no error")
	}
}

// ---- round trips through the test encoder ----

func TestDecodePlanar_RoundTripLossless(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, sz := range [][2]int{{1, 1}, {1, 7}, {7, 1}, {13, 9}, {64, 64}, {100, 3}} {
		for _, smooth := range []bool{false, true} {
			for _, o := range []planarTestOpts{
				{rle: false, alpha: false},
				{rle: false, alpha: true},
				{rle: false, alpha: true, pad: true},
				{rle: true, alpha: false},
				{rle: true, alpha: true},
			} {
				w, h := sz[0], sz[1]
				img := randomImage(rng, w, h, smooth)
				enc := planarEncode(img, w, h, o)
				got, err := DecodePlanar(enc, w, h)
				if err != nil {
					t.Fatalf("%dx%d %+v: %v", w, h, o, err)
				}
				want := append([]byte(nil), img...)
				if !o.alpha {
					for i := 3; i < len(want); i += 4 {
						want[i] = 255
					}
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("%dx%d smooth=%v %+v: mismatch", w, h, smooth, o)
				}
				if bot := DecompressPlanar(enc, w, h); !bytes.Equal(bot, flipRowsRGBA(want, w, h)) {
					t.Fatalf("%dx%d %+v: DecompressPlanar mismatch", w, h, o)
				}
			}
		}
	}
}

func TestDecodePlanar_RoundTripYCoCg(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for _, sz := range [][2]int{{1, 1}, {2, 2}, {3, 5}, {16, 16}, {33, 17}} {
		for cll := 1; cll <= 7; cll++ {
			for _, o := range []planarTestOpts{
				{cll: cll},
				{cll: cll, alpha: true},
				{cll: cll, rle: true},
				{cll: cll, rle: true, alpha: true},
				{cll: cll, cs: true},
				{cll: cll, cs: true, rle: true, alpha: true},
			} {
				w, h := sz[0], sz[1]
				img := randomImage(rng, w, h, true)
				if o.cs {
					// Make every 2×2 block one colour so subsampling is
					// exact (luma would be anyway).
					for y := range h {
						for x := range w {
							i, j := (y*w+x)*4, ((y&^1)*w+(x&^1))*4
							copy(img[i:i+3], img[j:j+3])
						}
					}
				}
				enc := planarEncode(img, w, h, o)
				got, err := DecodePlanar(enc, w, h)
				if err != nil {
					t.Fatalf("%dx%d %+v: %v", w, h, o, err)
				}
				// Colour loss drops the low cll bits of Co and Cg, so a
				// channel may be off by up to 2^cll plus lifting rounding.
				tol := 1<<cll + 2
				for i := range w * h {
					for c := range 3 {
						d := int(got[4*i+c]) - int(img[4*i+c])
						if d < -tol || d > tol {
							t.Fatalf("%dx%d %+v: pixel %d channel %d: got %d want %d", w, h, o, i, c, got[4*i+c], img[4*i+c])
						}
					}
					wantA := byte(255)
					if o.alpha {
						wantA = img[4*i+3]
					}
					if got[4*i+3] != wantA {
						t.Fatalf("%dx%d %+v: pixel %d alpha %d want %d", w, h, o, i, got[4*i+3], wantA)
					}
				}
			}
		}
	}
}

// ---- robustness ----

func TestDecodePlanar_TruncatedNeverPanics(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	const w, h = 19, 11
	img := randomImage(rng, w, h, true)
	for _, o := range []planarTestOpts{
		{rle: true}, {rle: true, alpha: true}, {alpha: true},
		{cll: 3, cs: true, rle: true, alpha: true}, {cll: 2, cs: true},
	} {
		enc := planarEncode(img, w, h, o)
		if _, err := DecodePlanar(enc, w, h); err != nil {
			t.Fatalf("%+v: full stream: %v", o, err)
		}
		for n := range len(enc) {
			if out, err := DecodePlanar(enc[:n], w, h); err == nil {
				t.Fatalf("%+v: prefix %d of %d decoded to %d bytes, want error", o, n, len(enc), len(out))
			}
			if DecompressPlanar(enc[:n], w, h) != nil {
				t.Fatalf("%+v: DecompressPlanar prefix %d not nil", o, n)
			}
		}
		// Wrong sizes must not panic either.
		for _, s := range [][2]int{{w + 1, h}, {w, h + 1}, {w - 1, h}, {1, 1}, {200, 200}} {
			_, _ = DecodePlanar(enc, s[0], s[1])
		}
	}
}

func TestDecodePlanar_RandomBytesNeverPanic(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	for range 20000 {
		n := rng.Intn(300)
		src := make([]byte, n)
		rng.Read(src)
		if n > 0 && rng.Intn(2) == 0 {
			src[0] &^= PlanarReservedMask
		}
		w, h := 1+rng.Intn(40), 1+rng.Intn(40)
		out, err := DecodePlanar(src, w, h)
		if err == nil && len(out) != w*h*4 {
			t.Fatalf("output %d bytes for %dx%d", len(out), w, h)
		}
		_ = DecompressPlanar(src, w, h)
		_ = ProcessBitmap(src, w, h, 32, true, w*4, true)
	}
}

func FuzzDecodePlanar(f *testing.F) {
	f.Add([]byte{PlanarFlagNoAlpha | PlanarFlagRLE, 0x10, 1, 0x10, 2, 0x10, 3}, 1, 1)
	f.Add([]byte{1 | PlanarFlagCS, 0, 1, 2, 3}, 1, 1)
	f.Fuzz(func(t *testing.T, src []byte, w, h int) {
		if w > 256 || h > 256 {
			return
		}
		out, err := DecodePlanar(src, w, h)
		if err == nil && len(out) != w*h*4 {
			t.Fatalf("output %d bytes for %dx%d", len(out), w, h)
		}
	})
}
