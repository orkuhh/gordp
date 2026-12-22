package clear

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"testing"
)

// The example vectors below come from FreeRDP's
// libfreerdp/codec/test/TestFreeRDPCodecClear.c (Apache-2.0), which takes
// them from MS-RDPEGFX 4.1.1.1. FreeRDP passes sizeof() of each C string,
// so its input carries a trailing NUL byte; the tests decode both forms.

// example1 is a glyph hit on glyph 0x0011, an 8×9 bitmap.
const example1 = "\x03\xc3\x11\x00"

// example2 is a 78×17 bitmap with one RLEX subcodec rectangle.
const example2 = "\x00\x0d\x00\x00\x00\x00\x00\x00\x00\x00\x82\x00\x00\x00\x00\x00" +
	"\x00\x00\x4e\x00\x11\x00\x75\x00\x00\x00\x02\x0e\xff\xff\xff\x00" +
	"\x00\x00\xdb\xff\xff\x00\x3a\x90\xff\xb6\x66\x66\xb6\xff\xb6\x66" +
	"\x00\x90\xdb\xff\x00\x00\x3a\xdb\x90\x3a\x3a\x90\xdb\x66\x00\x00" +
	"\xff\xff\xb6\x64\x64\x64\x11\x04\x11\x4c\x11\x4c\x11\x4c\x11\x4c" +
	"\x11\x4c\x00\x47\x13\x00\x01\x01\x04\x00\x01\x00\x00\x47\x16\x00" +
	"\x11\x02\x00\x47\x29\x00\x11\x01\x00\x49\x0a\x00\x01\x00\x04\x00" +
	"\x01\x00\x00\x4a\x0a\x00\x09\x00\x01\x00\x00\x47\x05\x00\x01\x01" +
	"\x1c\x00\x01\x00\x11\x4c\x11\x4c\x11\x4c\x00\x47\x0d\x4d\x00\x4d"

// example3 is a 64×24 bitmap with a residual layer and a bands layer.
const example3 = "\x00\xdf\x0e\x00\x00\x00\x8b\x00\x00\x00\x00\x00\x00\x00\xfe\xfe" +
	"\xfe\xff\x80\x05\xff\xff\xff\x40\xfe\xfe\xfe\x40\x00\x00\x3f\x00" +
	"\x03\x00\x0b\x00\xfe\xfe\xfe\xc5\xd0\xc6\xd0\xc7\xd0\x68\xd4\x69" +
	"\xd4\x6a\xd4\x6b\xd4\x6c\xd4\x6d\xd4\x1a\xd4\x1a\xd4\xa6\xd0\x6e" +
	"\xd4\x6f\xd4\x70\xd4\x71\xd4\x72\xd4\x73\xd4\x74\xd4\x21\xd4\x22" +
	"\xd4\x23\xd4\x24\xd4\x25\xd4\xd9\xd0\xda\xd0\xdb\xd0\xc5\xd0\xc5" +
	"\xd0\xdc\xd0\xc2\xd0\x21\xd4\x22\xd4\x23\xd4\x24\xd4\x25\xd4\xc9" +
	"\xd0\xca\xd0\x5a\xd4\x2b\xd1\x28\xd1\x2c\xd1\x75\xd4\x27\xd4\x28" +
	"\xd4\x29\xd4\x2a\xd4\x1a\xd4\x1a\xd4\x1a\xd4\xb7\xd0\xb8\xd0\xb9" +
	"\xd0\xba\xd0\xbb\xd0\xbc\xd0\xbd\xd0\xbe\xd0\xbf\xd0\xc0\xd0\xc1" +
	"\xd0\xc2\xd0\xc3\xd0\xc4\xd0"

// example4 is a 7×15 bitmap with a glyph index and a bands layer.
const example4 = "\x01\x0b\x78\x00\x00\x00\x00\x00\x46\x00\x00\x00\x00\x00\x00\x00" +
	"\x00\x00\x06\x00\x00\x00\x0e\x00\x00\x00\x00\x00\x0f\xff\xff\xff" +
	"\xff\xff\xff\xff\xff\xff\xb6\xff\xff\xff\xff\xff\xff\xff\xff\xff" +
	"\xb6\x66\xff\xff\xff\xff\xff\xff\xff\xb6\x66\xdb\x90\x3a\xff\xff" +
	"\xb6\xff\xff\xff\xff\xff\xff\xff\xff\xff\x46\x91\x47\x91\x48\x91" +
	"\x49\x91\x4a\x91\x1b\x91"

type vector struct {
	name          string
	data          string
	width, height int
}

var vectors = []vector{
	{"example2", example2, 78, 17},
	{"example3", example3, 64, 24},
	{"example4", example4, 7, 15},
}

func newImage(w, h int, fill byte) []byte {
	return bytes.Repeat([]byte{fill}, w*h*4)
}

func pixelAt(img []byte, stride, x, y int) [4]byte {
	o := y*stride + x*4
	return [4]byte(img[o : o+4])
}

// TestFreeRDPExamples mirrors test_ClearDecompressExample: each example
// decodes with a new decoder into a zeroed image.
func TestFreeRDPExamples(t *testing.T) {
	for _, v := range vectors {
		for _, nul := range []bool{true, false} {
			src := []byte(v.data)
			if nul {
				src = append(src, 0)
			}
			img := newImage(v.width, v.height, 0)
			if err := NewDecoder().Decode(src, v.width, v.height, img, v.width*4); err != nil {
				t.Errorf("%s (trailing NUL %v): %v", v.name, nul, err)
			}
		}
	}
}

// TestExample1GlyphHit fills glyph 0x0011 first, which FreeRDP's test
// skips, then decodes example 1 into a blank image.
func TestExample1GlyphHit(t *testing.T) {
	const w, h = 8, 9
	d := NewDecoder()
	fill := []byte{flagGlyphIndex, 0xc2, 0x11, 0x00}
	fill = binary.LittleEndian.AppendUint32(fill, 4) // residual
	fill = binary.LittleEndian.AppendUint32(fill, 0)
	fill = binary.LittleEndian.AppendUint32(fill, 0)
	fill = append(fill, 0x10, 0x20, 0x30, w*h) // B, G, R, run
	img := newImage(w, h, 0)
	if err := d.Decode(fill, w, h, img, w*4); err != nil {
		t.Fatalf("glyph fill: %v", err)
	}
	for _, nul := range []bool{false, true} {
		src := []byte(example1)
		if nul {
			src = append(src, 0)
		}
		img := newImage(w, h, 0)
		if err := d.Decode(src, w, h, img, w*4); err != nil {
			t.Fatalf("example1 (trailing NUL %v): %v", nul, err)
		}
		for y := range h {
			for x := range w {
				if got := pixelAt(img, w*4, x, y); got != [4]byte{0x30, 0x20, 0x10, 0xff} {
					t.Fatalf("pixel %d,%d = %x", x, y, got)
				}
			}
		}
		d.seqNumber = 0xc3 // replay the same hit
	}

	// A hit on an empty glyph slot fails.
	if err := NewDecoder().Decode([]byte(example1), w, h, newImage(w, h, 0), w*4); err == nil {
		t.Error("glyph hit on an empty cache succeeded")
	}
}

// TestExample4FirstColumn checks the short V-bar of example 4's first
// column, stored as B, G, R triples.
func TestExample4FirstColumn(t *testing.T) {
	const w, h = 7, 15
	img := newImage(w, h, 0)
	if err := NewDecoder().Decode([]byte(example4), w, h, img, w*4); err != nil {
		t.Fatal(err)
	}
	col := []byte(example4)[29 : 29+45]
	for y := range h {
		want := [4]byte{col[y*3+2], col[y*3+1], col[y*3], 0xff}
		if got := pixelAt(img, w*4, 0, y); got != want {
			t.Errorf("pixel 0,%d = %x, want %x", y, got, want)
		}
	}
}

// TestExample3Residual checks a residual pixel no band covers: the band
// spans rows 0 to 11, the residual's last 64 pixels are fe fe fe.
func TestExample3Residual(t *testing.T) {
	const w, h = 64, 24
	img := newImage(w, h, 0)
	if err := NewDecoder().Decode([]byte(example3), w, h, img, w*4); err != nil {
		t.Fatal(err)
	}
	if got := pixelAt(img, w*4, 5, 23); got != [4]byte{0xfe, 0xfe, 0xfe, 0xff} {
		t.Errorf("pixel 5,23 = %x", got)
	}
	if got := pixelAt(img, w*4, 5, 22); got != [4]byte{0xff, 0xff, 0xff, 0xff} {
		t.Errorf("pixel 5,22 = %x", got)
	}
}

func TestSequenceNumber(t *testing.T) {
	d := NewDecoder()
	img := newImage(78, 17, 0)
	if err := d.Decode([]byte(example2), 78, 17, img, 78*4); err != nil {
		t.Fatal(err)
	}
	if err := d.Decode([]byte(example2), 78, 17, img, 78*4); err == nil {
		t.Error("repeated sequence number accepted")
	}
}

func TestSequenceNumberWrapAround(t *testing.T) {
	const w, h = 1, 1
	d := NewDecoder()
	img := newImage(w, h, 0)
	pkt := func(seq byte) []byte {
		return composition(0, seq, []byte{0, 0, 0, 1}, nil, nil)
	}
	if err := d.Decode(pkt(255), w, h, img, w*4); err != nil {
		t.Fatalf("seq 255: %v", err)
	}
	if err := d.Decode(pkt(5), w, h, img, w*4); err == nil {
		t.Fatal("after wrap to 0, out-of-order seq 5 was accepted")
	}
	if err := d.Decode(pkt(0), w, h, img, w*4); err != nil {
		t.Fatalf("seq 0: %v", err)
	}
	if err := d.Decode(pkt(1), w, h, img, w*4); err != nil {
		t.Fatalf("seq 1: %v", err)
	}
}

func TestSubcodecEmptyRectAndNSCodecError(t *testing.T) {
	const w, h = 2, 2
	for _, tc := range []struct {
		name string
		x, y int
		rw   int
		rh   int
		id   byte
		data []byte
		want bool
	}{
		{"edge empty uncompressed", w, h, 0, 0, subcodecUncompressed, nil, true},
		{"edge empty nscodec", w, h, 0, 0, subcodecNSCodec, nil, true},
		{"edge empty rlex", w, h, 0, 0, subcodecRLEX, nil, true},
		{"empty uncompressed with bytes", 0, 0, 0, 0, subcodecUncompressed, []byte{1, 2, 3}, false},
		{"empty unknown id", 0, 0, 0, 0, 99, nil, false},
		{"outside start", w + 1, 0, 0, 0, subcodecUncompressed, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := composition(0, 0, nil, nil, subcodecRect(tc.x, tc.y, tc.rw, tc.rh, tc.id, tc.data))
			img := newImage(w, h, 0)
			err := NewDecoder().Decode(src, w, h, img, w*4)
			if (err == nil) != tc.want {
				t.Fatalf("err = %v, wantOK = %v", err, tc.want)
			}
		})
	}

	// Bad NSCodec payload wraps underlying error.
	badNS := composition(0, 0, nil, nil, subcodecRect(0, 0, 2, 2, subcodecNSCodec, []byte{1, 2, 3}))
	if err := NewDecoder().Decode(badNS, w, h, newImage(w, h, 0), w*4); err == nil {
		t.Fatal("bad NSCodec succeeded")
	} else if !bytes.Contains([]byte(err.Error()), []byte("nscodec:")) {
		t.Fatalf("expected wrapped nscodec error, got %q", err)
	}
}

func TestLayerConfinement(t *testing.T) {
	const w, h = 2, 1
	// Residual declares 4 bytes with runLength escape 0xFF; subsequent band bytes MUST NOT be read.
	res := []byte{0, 0, 0, 0xFF}
	band := []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	if err := NewDecoder().Decode(composition(0, 0, res, band, nil), w, h, newImage(w, h, 0), w*4); err == nil {
		t.Fatal("residual escape escaped its byteCount")
	}

	// Bands declares 11 bytes (header only, no vbar bytes); subsequent subcodec bytes MUST NOT be read.
	sub := subcodecRect(0, 0, 1, 1, subcodecUncompressed, []byte{1, 2, 3})
	if err := NewDecoder().Decode(composition(0, 0, nil, band, sub), w, h, newImage(w, h, 0), w*4); err == nil {
		t.Fatal("bands layer escaped its byteCount")
	}

	// Subcodecs declares only header length (13 bytes) while trailing bytes lie outside byteCount.
	pkt := []byte{0, 0}
	pkt = binary.LittleEndian.AppendUint32(pkt, 0)
	pkt = binary.LittleEndian.AppendUint32(pkt, 0)
	pkt = binary.LittleEndian.AppendUint32(pkt, subcodecHeaderLen)
	pkt = append(pkt, 0, 0, 0, 0, 1, 0, 1, 0, 3, 0, 0, 0, subcodecUncompressed)
	pkt = append(pkt, 1, 2, 3) // outside subcodecByteCount
	if err := NewDecoder().Decode(pkt, w, h, newImage(w, h, 0), w*4); err == nil {
		t.Fatal("subcodecs layer escaped its byteCount")
	}
}

// composition builds a stream with the given layers.
func composition(flags, seq byte, residual, bands, subcodec []byte) []byte {
	b := []byte{flags, seq}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(residual)))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(bands)))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(subcodec)))
	b = append(b, residual...)
	b = append(b, bands...)
	return append(b, subcodec...)
}

func subcodecRect(x, y, w, h int, id byte, data []byte) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(x))
	b = binary.LittleEndian.AppendUint16(b, uint16(y))
	b = binary.LittleEndian.AppendUint16(b, uint16(w))
	b = binary.LittleEndian.AppendUint16(b, uint16(h))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(data)))
	b = append(b, id)
	return append(b, data...)
}

// TestUncompressedSubcodecComposes checks that a subcodec rectangle only
// replaces its own pixels.
func TestUncompressedSubcodecComposes(t *testing.T) {
	const w, h = 4, 4
	raw := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12} // 2×2 B,G,R
	src := composition(0, 0, nil, nil, subcodecRect(1, 1, 2, 2, subcodecUncompressed, raw))
	img := newImage(w, h, 0xaa)
	if err := NewDecoder().Decode(src, w, h, img, w*4); err != nil {
		t.Fatal(err)
	}
	for y := range h {
		for x := range w {
			want := [4]byte{0xaa, 0xaa, 0xaa, 0xaa}
			if x >= 1 && x <= 2 && y >= 1 && y <= 2 {
				o := ((y-1)*2 + x - 1) * 3
				want = [4]byte{raw[o+2], raw[o+1], raw[o], 0xff}
			}
			if got := pixelAt(img, w*4, x, y); got != want {
				t.Errorf("pixel %d,%d = %x, want %x", x, y, got, want)
			}
		}
	}
}

func TestRLEXSubcodec(t *testing.T) {
	const w, h = 4, 1
	// Two colors (1 bit per index); stop index 1, suite depth 1, run 2:
	// color 0 twice, then colors 0 and 1.
	data := []byte{2, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x03, 2}
	src := composition(0, 0, nil, nil, subcodecRect(0, 0, w, h, subcodecRLEX, data))
	img := newImage(w, h, 0)
	if err := NewDecoder().Decode(src, w, h, img, w*4); err != nil {
		t.Fatal(err)
	}
	c0, c1 := [4]byte{3, 2, 1, 0xff}, [4]byte{6, 5, 4, 0xff}
	for x, want := range [][4]byte{c0, c0, c0, c1} {
		if got := pixelAt(img, w*4, x, 0); got != want {
			t.Errorf("pixel %d = %x, want %x", x, got, want)
		}
	}
}

func TestNSCodecSubcodec(t *testing.T) {
	const w, h = 2, 2
	// Raw luma planes, zero chroma, no alpha plane (opaque): gray pixels.
	var ns []byte
	for _, n := range []uint32{4, 4, 4, 0} {
		ns = binary.LittleEndian.AppendUint32(ns, n)
	}
	ns = append(ns, 1, 0, 0, 0)             // color loss 1, no subsampling, reserved
	ns = append(ns, 10, 20, 30, 40)         // Y
	ns = append(ns, 0, 0, 0, 0, 0, 0, 0, 0) // Co, Cg
	src := composition(0, 0, nil, nil, subcodecRect(0, 0, w, h, subcodecNSCodec, ns))
	img := newImage(w, h, 0)
	if err := NewDecoder().Decode(src, w, h, img, w*4); err != nil {
		t.Fatal(err)
	}
	for i, v := range []byte{10, 20, 30, 40} {
		if got := pixelAt(img, w*4, i%2, i/2); got != [4]byte{v, v, v, 0xff} {
			t.Errorf("pixel %d = %x", i, got)
		}
	}
}

// TestBandsAndVBarCaches decodes a band built from a short V-bar miss and
// a V-bar hit, then a second bitmap reusing the short V-bar from the cache.
func TestBandsAndVBarCaches(t *testing.T) {
	const w, h = 2, 3
	bkg := []byte{0x11, 0x22, 0x33} // B, G, R
	band := func(vbars ...byte) []byte {
		b := []byte{0, 0, 1, 0, 0, 0, 2, 0} // x 0..1, y 0..2
		b = append(b, bkg...)
		return append(b, vbars...)
	}
	back := [4]byte{0x33, 0x22, 0x11, 0xff}
	px := [4]byte{0x99, 0x88, 0x77, 0xff}

	d := NewDecoder()
	// Column 0: short V-bar miss, yOn 1, yOff 2, one pixel. Column 1:
	// V-bar hit on entry 0, the bar column 0 just stored.
	first := composition(0, 0, nil, band(0x01, 0x02, 0x77, 0x88, 0x99, 0x00, 0x80), nil)
	img := newImage(w, h, 0)
	if err := d.Decode(first, w, h, img, w*4); err != nil {
		t.Fatal(err)
	}
	for x := range w {
		for y, want := range [][4]byte{back, px, back} {
			if got := pixelAt(img, w*4, x, y); got != want {
				t.Errorf("first: pixel %d,%d = %x, want %x", x, y, got, want)
			}
		}
	}

	// Both columns: short V-bar hit on entry 0 placed at yOn 0.
	second := composition(0, 1, nil, band(0x00, 0x40, 0x00, 0x00, 0x40, 0x00), nil)
	img = newImage(w, h, 0)
	if err := d.Decode(second, w, h, img, w*4); err != nil {
		t.Fatal(err)
	}
	for x := range w {
		for y, want := range [][4]byte{px, back, back} {
			if got := pixelAt(img, w*4, x, y); got != want {
				t.Errorf("second: pixel %d,%d = %x, want %x", x, y, got, want)
			}
		}
	}
	if d.vBarCursor != 3 || d.shortCursor != 1 {
		t.Errorf("cursors = %d, %d; want 3, 1", d.vBarCursor, d.shortCursor)
	}

	// A cache reset rewinds the cursors.
	third := composition(flagCacheReset, 2, nil, band(0x00, 0x80, 0x00, 0x80), nil)
	if err := d.Decode(third, w, h, img, w*4); err != nil {
		t.Fatal(err)
	}
	if d.vBarCursor != 0 || d.shortCursor != 0 {
		t.Errorf("cursors after reset = %d, %d; want 0, 0", d.vBarCursor, d.shortCursor)
	}
}

// TestVBarHitMismatchFlushAlias ensures batchHasHit is set when a
// height-mismatched VBAR_CACHE_HIT is appended after flushing an earlier entry,
// so a following update that wraps vBarCursor onto that slot flushes it first.
func TestVBarHitMismatchFlushAlias(t *testing.T) {
	const w, h = 3, 3
	d := NewDecoder()
	img := newImage(w, h, 0)

	// Populate vBars[0] with height 2 (orig0, orig1).
	seedBand := []byte{
		0, 0, 0, 0, 0, 0, 1, 0, // x 0..0, y 0..1
		0x00, 0x00, 0x00, // bg B, G, R
		0x00, 0x02, // SHORT_VBAR_CACHE_MISS yOn=0, yOff=2
		0x11, 0x22, 0x33, // pixel 0 (B, G, R)
		0x44, 0x55, 0x66, // pixel 1 (B, G, R)
	}
	if err := d.Decode(composition(0, 0, nil, seedBand, nil), w, h, img, w*4); err != nil {
		t.Fatalf("seed decode: %v", err)
	}

	// Position cursor so column 0 writes vBarStorageSize-1 and wraps onto slot 0.
	d.vBarCursor = vBarStorageSize - 1
	band := []byte{
		0, 0, 2, 0, 0, 0, 2, 0, // x 0..2, y 0..2 (height 3 != vBars[0].count 2)
		0xaa, 0xbb, 0xcc, // bg B, G, R
		// col 0: buffered entry (writes vBars[vBarStorageSize-1], wraps vBarCursor to 0)
		0x00, 0x01, 0x01, 0x02, 0x03,
		// col 1: VBAR_CACHE_HIT on slot 0 (count 2 != 3 triggers flush of col 0)
		0x00, 0x80,
		// col 2: SHORT_VBAR_CACHE_MISS overwriting vBars[0]
		0x00, 0x01, 0xd1, 0xd2, 0xd3,
	}
	img = newImage(w, h, 0)
	if err := d.Decode(composition(0, 1, nil, band, nil), w, h, img, w*4); err != nil {
		t.Fatalf("alias band decode: %v", err)
	}

	wantCol0 := [][4]byte{{0x03, 0x02, 0x01, 0xff}, {0xcc, 0xbb, 0xaa, 0xff}, {0xcc, 0xbb, 0xaa, 0xff}}
	wantCol1 := [][4]byte{{0x33, 0x22, 0x11, 0xff}, {0x66, 0x55, 0x44, 0xff}, {0x00, 0x00, 0x00, 0xff}}
	wantCol2 := [][4]byte{{0xd3, 0xd2, 0xd1, 0xff}, {0xcc, 0xbb, 0xaa, 0xff}, {0xcc, 0xbb, 0xaa, 0xff}}
	for x, col := range [][][4]byte{wantCol0, wantCol1, wantCol2} {
		for y, want := range col {
			if got := pixelAt(img, w*4, x, y); got != want {
				t.Errorf("pixel %d,%d = %x, want %x", x, y, got, want)
			}
		}
	}
}

func TestBadArguments(t *testing.T) {
	d := NewDecoder()
	src := []byte(example2)
	for _, c := range []struct{ w, h, stride, size int }{
		{0, 17, 0, 0},
		{78, 0, 312, 0},
		{78, 17, 311, 78 * 17 * 4},
		{78, 17, 312, 78*17*4 - 1},
		{0x10000, 1, 0x40000, 0x40000},
	} {
		if err := d.Decode(src, c.w, c.h, make([]byte, c.size), c.stride); err == nil {
			t.Errorf("%+v accepted", c)
		}
	}
	var zero Decoder
	if err := zero.Decode(src, 78, 17, make([]byte, 78*17*4), 78*4); err == nil {
		t.Error("zero Decoder accepted")
	}
}

// TestNoPanic feeds truncated prefixes and randomly corrupted copies of
// every vector, to fresh and to shared decoders.
func TestNoPanic(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	all := append([]vector{{"example1", example1, 8, 9}}, vectors...)
	shared := NewDecoder()
	try := func(d *Decoder, src []byte, w, h int) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panic on %x (%dx%d): %v", src, w, h, r)
			}
		}()
		stride := w*4 + rng.IntN(2)*4
		_ = d.Decode(src, w, h, make([]byte, (h-1)*stride+w*4), stride)
	}
	for _, v := range all {
		data := []byte(v.data)
		for n := range len(data) + 1 {
			try(NewDecoder(), data[:n], v.width, v.height)
		}
		for range 3000 {
			src := bytes.Clone(data)
			for range 1 + rng.IntN(8) {
				src[rng.IntN(len(src))] = byte(rng.Uint32())
			}
			if rng.IntN(4) == 0 {
				src = src[:rng.IntN(len(src)+1)]
			}
			d := NewDecoder()
			if rng.IntN(2) == 0 {
				d = shared
				shared.seqNumber = 0
			}
			w, h := v.width, v.height
			if rng.IntN(4) == 0 {
				w, h = 1+rng.IntN(80), 1+rng.IntN(60)
			}
			try(d, src, w, h)
		}
	}
	for range 3000 {
		src := make([]byte, rng.IntN(200))
		for i := range src {
			src[i] = byte(rng.Uint32())
		}
		if len(src) > 1 {
			src[1] = 0
		}
		shared.seqNumber = 0
		try(shared, src, 1+rng.IntN(64), 1+rng.IntN(64))
	}
}

// FuzzDecode checks that no input makes Decode panic.
func FuzzDecode(f *testing.F) {
	for _, v := range vectors {
		f.Add([]byte(v.data), uint16(v.width), uint16(v.height))
	}
	f.Add([]byte(example1), uint16(8), uint16(9))
	f.Fuzz(func(t *testing.T, src []byte, w, h uint16) {
		width, height := int(w%300)+1, int(h%300)+1
		img := make([]byte, width*height*4)
		_ = NewDecoder().Decode(src, width, height, img, width*4)
	})
}
