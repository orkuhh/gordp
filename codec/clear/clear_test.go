package clear

import (
	"bytes"
	"encoding/binary"
	"fmt"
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

func bgrPx(b, g, r byte) uint32 {
	return uint32(r) | uint32(g)<<8 | uint32(b)<<16 | 0xFF000000
}

func testBandHeader(xStart, xEnd, yStart, yEnd int, bgB, bgG, bgR byte) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(xStart))
	b = binary.LittleEndian.AppendUint16(b, uint16(xEnd))
	b = binary.LittleEndian.AppendUint16(b, uint16(yStart))
	b = binary.LittleEndian.AppendUint16(b, uint16(yEnd))
	return append(b, bgB, bgG, bgR)
}

func testBand(xStart, xEnd, yStart, yEnd int, bgB, bgG, bgR byte, cols ...[]byte) []byte {
	b := testBandHeader(xStart, xEnd, yStart, yEnd, bgB, bgG, bgR)
	for _, col := range cols {
		b = append(b, col...)
	}
	return b
}

func testShortMiss(yOn int, pixels ...byte) []byte {
	hdr := uint16(yOn) | uint16(yOn+len(pixels)/3)<<8
	b := binary.LittleEndian.AppendUint16(nil, hdr)
	return append(b, pixels...)
}

func testShortHit(index, yOn int) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(0x4000|index))
	return append(b, byte(yOn))
}

func testVBarHit(index int) []byte {
	return binary.LittleEndian.AppendUint16(nil, uint16(0x8000|index))
}

func decodeTestBands(t *testing.T, d *Decoder, flags, seq byte, w, h int, band []byte) []byte {
	t.Helper()
	img := newImage(w, h, 0)
	if err := d.Decode(composition(flags, seq, nil, band, nil), w, h, img, w*4); err != nil {
		t.Fatalf("decode bands (flags %#x, seq %d): %v", flags, seq, err)
	}
	return img
}

func checkTestColumn(t *testing.T, img []byte, stride, x int, want [][4]byte) {
	t.Helper()
	for y, w := range want {
		if got := pixelAt(img, stride, x, y); got != w {
			t.Errorf("pixel %d,%d = %x, want %x", x, y, got, w)
		}
	}
}

// TestLazyVBarPageAllocation checks that NewDecoder touches no V-bar storage
// and that one small bands update allocates only the pages it writes.
func TestLazyVBarPageAllocation(t *testing.T) {
	d := NewDecoder()
	for i, p := range d.vBars {
		if p != nil {
			t.Fatalf("vBars page %d eagerly allocated", i)
		}
	}
	for i, p := range d.shortVBars {
		if p != nil {
			t.Fatalf("shortVBars page %d eagerly allocated", i)
		}
	}

	const w, h = 1, 3
	band := testBand(0, 0, 0, 2, 0x10, 0x20, 0x30,
		testShortMiss(0, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09))
	img := decodeTestBands(t, d, 0, 0, w, h, band)
	checkTestColumn(t, img, w*4, 0, [][4]byte{
		{0x03, 0x02, 0x01, 0xFF},
		{0x06, 0x05, 0x04, 0xFF},
		{0x09, 0x08, 0x07, 0xFF},
	})
	for i, p := range d.vBars {
		if (i == 0) != (p != nil) {
			t.Errorf("vBars page %d allocated = %v", i, p != nil)
		}
	}
	for i, p := range d.shortVBars {
		if (i == 0) != (p != nil) {
			t.Errorf("shortVBars page %d allocated = %v", i, p != nil)
		}
	}
	if d.vBarCursor != 1 || d.shortCursor != 1 {
		t.Fatalf("cursors = %d, %d; want 1, 1", d.vBarCursor, d.shortCursor)
	}
	vSlot := &d.vBars[0][0]
	if vSlot.count != 3 || vSlot.size != 3 {
		t.Errorf("vBar slot count, size = %d, %d; want 3, 3", vSlot.count, vSlot.size)
	}
	for y, want := range []uint32{bgrPx(1, 2, 3), bgrPx(4, 5, 6), bgrPx(7, 8, 9)} {
		if vSlot.rgba[y] != want {
			t.Errorf("vBar slot pixel %d = %#x, want %#x", y, vSlot.rgba[y], want)
		}
	}
	sSlot := &d.shortVBars[0][0]
	if sSlot.count != 3 || sSlot.size != 3 {
		t.Errorf("short slot count, size = %d, %d; want 3, 3", sSlot.count, sSlot.size)
	}
	for y, want := range []uint32{bgrPx(1, 2, 3), bgrPx(4, 5, 6), bgrPx(7, 8, 9)} {
		if sSlot.rgba[y] != want {
			t.Errorf("short slot pixel %d = %#x, want %#x", y, sSlot.rgba[y], want)
		}
	}
}

// TestVBarPagesBoundaryAndWrap crosses page index 255 -> 256 and the
// 32767 -> 0 ring wraparound, then reads both slots back through cache hits.
func TestVBarPagesBoundaryAndWrap(t *testing.T) {
	const w, h = 2, 3
	c0 := []byte{0x11, 0x22, 0x33, 0x11, 0x22, 0x33, 0x11, 0x22, 0x33}
	c1 := []byte{0x44, 0x55, 0x66, 0x44, 0x55, 0x66, 0x44, 0x55, 0x66}
	c0px := [][4]byte{{0x33, 0x22, 0x11, 0xFF}, {0x33, 0x22, 0x11, 0xFF}, {0x33, 0x22, 0x11, 0xFF}}
	c1px := [][4]byte{{0x66, 0x55, 0x44, 0xFF}, {0x66, 0x55, 0x44, 0xFF}, {0x66, 0x55, 0x44, 0xFF}}

	t.Run("255 to 256", func(t *testing.T) {
		d := NewDecoder()
		d.vBarCursor = 255
		band := testBand(0, 1, 0, 2, 0, 0, 0, testShortMiss(0, c0...), testShortMiss(0, c1...))
		img := decodeTestBands(t, d, 0, 0, w, h, band)
		checkTestColumn(t, img, w*4, 0, c0px)
		checkTestColumn(t, img, w*4, 1, c1px)
		if d.vBars[0] == nil || d.vBars[1] == nil || d.vBars[2] != nil {
			t.Fatalf("pages 0,1,2 allocated = %v,%v,%v; want true,true,false",
				d.vBars[0] != nil, d.vBars[1] != nil, d.vBars[2] != nil)
		}
		if d.vBarCursor != 257 {
			t.Fatalf("vBarCursor = %d, want 257", d.vBarCursor)
		}
		if got := d.vBars[0][255].rgba[0]; got != bgrPx(0x11, 0x22, 0x33) {
			t.Errorf("slot 255 = %#x", got)
		}
		if got := d.vBars[1][0].rgba[0]; got != bgrPx(0x44, 0x55, 0x66) {
			t.Errorf("slot 256 = %#x", got)
		}

		hit := testBand(0, 1, 0, 2, 0x99, 0x88, 0x77, testVBarHit(255), testVBarHit(256))
		img = decodeTestBands(t, d, 0, 1, w, h, hit)
		checkTestColumn(t, img, w*4, 0, c0px)
		checkTestColumn(t, img, w*4, 1, c1px)
	})

	t.Run("32767 to 0", func(t *testing.T) {
		c2 := []byte{0x71, 0x72, 0x73, 0x71, 0x72, 0x73, 0x71, 0x72, 0x73}
		c3 := []byte{0x81, 0x82, 0x83, 0x81, 0x82, 0x83, 0x81, 0x82, 0x83}
		c2px := [][4]byte{{0x73, 0x72, 0x71, 0xFF}, {0x73, 0x72, 0x71, 0xFF}, {0x73, 0x72, 0x71, 0xFF}}
		c3px := [][4]byte{{0x83, 0x82, 0x81, 0xFF}, {0x83, 0x82, 0x81, 0xFF}, {0x83, 0x82, 0x81, 0xFF}}
		d := NewDecoder()
		d.vBarCursor = vBarStorageSize - 1
		band := testBand(0, 1, 0, 2, 0, 0, 0, testShortMiss(0, c2...), testShortMiss(0, c3...))
		img := decodeTestBands(t, d, 0, 0, w, h, band)
		checkTestColumn(t, img, w*4, 0, c2px)
		checkTestColumn(t, img, w*4, 1, c3px)
		if d.vBarCursor != 1 {
			t.Fatalf("vBarCursor = %d, want 1", d.vBarCursor)
		}
		if d.vBars[vBarPageCount-1] == nil || d.vBars[0] == nil {
			t.Fatal("wraparound pages not allocated")
		}
		for i := 1; i < vBarPageCount-1; i++ {
			if d.vBars[i] != nil {
				t.Errorf("vBars page %d unexpectedly allocated", i)
			}
		}
		if got := d.vBars[vBarPageCount-1][vBarPageSize-1].rgba[0]; got != bgrPx(0x71, 0x72, 0x73) {
			t.Errorf("slot 32767 = %#x", got)
		}
		if got := d.vBars[0][0].rgba[0]; got != bgrPx(0x81, 0x82, 0x83) {
			t.Errorf("slot 0 = %#x", got)
		}

		hit := testBand(0, 1, 0, 2, 0x99, 0x88, 0x77, testVBarHit(vBarStorageSize-1), testVBarHit(0))
		img = decodeTestBands(t, d, 0, 1, w, h, hit)
		checkTestColumn(t, img, w*4, 0, c2px)
		checkTestColumn(t, img, w*4, 1, c3px)
	})
}

// TestShortVBarPagesBoundaryAndWrap crosses the short V-bar ring 16383 -> 0
// boundary and reads the slots back through short V-bar cache hits.
func TestShortVBarPagesBoundaryAndWrap(t *testing.T) {
	const w, h = 2, 3
	c0 := []byte{0x11, 0x22, 0x33, 0x11, 0x22, 0x33, 0x11, 0x22, 0x33}
	c1 := []byte{0x44, 0x55, 0x66, 0x44, 0x55, 0x66, 0x44, 0x55, 0x66}
	c0px := [][4]byte{{0x33, 0x22, 0x11, 0xFF}, {0x33, 0x22, 0x11, 0xFF}, {0x33, 0x22, 0x11, 0xFF}}
	c1px := [][4]byte{{0x66, 0x55, 0x44, 0xFF}, {0x66, 0x55, 0x44, 0xFF}, {0x66, 0x55, 0x44, 0xFF}}

	d := NewDecoder()
	d.shortCursor = shortVBarSize - 1
	band := testBand(0, 1, 0, 2, 0, 0, 0, testShortMiss(0, c0...), testShortMiss(0, c1...))
	img := decodeTestBands(t, d, 0, 0, w, h, band)
	checkTestColumn(t, img, w*4, 0, c0px)
	checkTestColumn(t, img, w*4, 1, c1px)
	if d.shortCursor != 1 || d.vBarCursor != 2 {
		t.Fatalf("cursors = %d, %d; want 1, 2", d.shortCursor, d.vBarCursor)
	}
	if d.shortVBars[shortVBarPageCount-1] == nil || d.shortVBars[0] == nil {
		t.Fatal("short wraparound pages not allocated")
	}
	for i := 1; i < shortVBarPageCount-1; i++ {
		if d.shortVBars[i] != nil {
			t.Errorf("shortVBars page %d unexpectedly allocated", i)
		}
	}
	if got := d.shortVBars[shortVBarPageCount-1][vBarPageSize-1].rgba[0]; got != bgrPx(0x11, 0x22, 0x33) {
		t.Errorf("short slot 16383 = %#x", got)
	}
	if got := d.shortVBars[0][0].rgba[0]; got != bgrPx(0x44, 0x55, 0x66) {
		t.Errorf("short slot 0 = %#x", got)
	}

	hit := testBand(0, 1, 0, 2, 0xEE, 0xEE, 0xEE, testShortHit(shortVBarSize-1, 0), testShortHit(0, 0))
	img = decodeTestBands(t, d, 0, 1, w, h, hit)
	checkTestColumn(t, img, w*4, 0, c0px)
	checkTestColumn(t, img, w*4, 1, c1px)
	if d.shortCursor != 1 || d.vBarCursor != 4 {
		t.Fatalf("cursors after hits = %d, %d; want 1, 4", d.shortCursor, d.vBarCursor)
	}
}

// TestUnallocatedVBarPagesTreatedAsEmpty checks lookups in never-written
// pages against the zero-initialized V-bar slot semantics.
func TestUnallocatedVBarPagesTreatedAsEmpty(t *testing.T) {
	const w, h = 1, 3
	black := [4]byte{0, 0, 0, 0xFF}

	t.Run("vbar hit is opaque black", func(t *testing.T) {
		d := NewDecoder()
		const idx = 300
		img := decodeTestBands(t, d, 0, 0, w, h,
			testBand(0, 0, 0, 2, 0x10, 0x20, 0x30, testVBarHit(idx)))
		checkTestColumn(t, img, w*4, 0, [][4]byte{black, black, black})
		if d.vBars[idx>>vBarPageShift] == nil {
			t.Fatal("hit page was not allocated for the zero-slot black fill")
		}
		if d.vBars[0] != nil {
			t.Error("untouched vBars page 0 was allocated")
		}
		slot := &d.vBars[idx>>vBarPageShift][idx&vBarPageMask]
		if slot.count != h || slot.size != h {
			t.Errorf("slot count, size = %d, %d; want %d, %d", slot.count, slot.size, h, h)
		}
	})

	t.Run("short hit reads empty slot without allocating page", func(t *testing.T) {
		d := NewDecoder()
		const idx = 5000
		img := decodeTestBands(t, d, 0, 0, w, h,
			testBand(0, 0, 0, 2, 0x10, 0x20, 0x30, testShortHit(idx, 1)))
		bg := [4]byte{0x30, 0x20, 0x10, 0xFF}
		checkTestColumn(t, img, w*4, 0, [][4]byte{bg, bg, bg})
		if d.shortVBars[idx>>vBarPageShift] != nil {
			t.Fatal("read-only short V-bar hit allocated a page")
		}
		if d.vBars[1] != nil {
			t.Fatal("unexpected vBars page allocation")
		}
		if d.shortCursor != 0 || d.vBarCursor != 1 {
			t.Fatalf("cursors = %d, %d; want 0, 1", d.shortCursor, d.vBarCursor)
		}
		if d.vBars[0] == nil {
			t.Fatal("vBar update page not allocated")
		}
		slot := &d.vBars[0][0]
		if slot.count != h || slot.size != h {
			t.Errorf("slot count, size = %d, %d; want %d, %d", slot.count, slot.size, h, h)
		}
		for y := range h {
			if got := slot.rgba[y]; got != bgrPx(0x10, 0x20, 0x30) {
				t.Errorf("slot pixel %d = %#x", y, got)
			}
		}
	})
}

// TestCacheResetSparseAndFullPages checks cache-reset cursor rewinds after
// sparse page writes and after a full ring wraps all pages, preserving
// already-cached slots without reallocating pages.
func TestCacheResetSparseAndFullPages(t *testing.T) {
	const w, h = 1, 1
	cA := []byte{0x11, 0x22, 0x33}
	cB := []byte{0x44, 0x55, 0x66}
	cC := []byte{0x77, 0x88, 0x99}
	cD := []byte{0xAA, 0xBB, 0xCC}
	px := func(c []byte) uint32 { return bgrPx(c[0], c[1], c[2]) }

	t.Run("sparse pages", func(t *testing.T) {
		d := NewDecoder()
		d.vBarCursor = 255
		d.shortCursor = 255
		decodeTestBands(t, d, 0, 0, w, h,
			testBand(0, 0, 0, 0, 0, 0, 0, testShortMiss(0, cA...)))
		d.vBarCursor = vBarStorageSize - 1
		d.shortCursor = shortVBarSize - 1
		decodeTestBands(t, d, 0, 1, w, h,
			testBand(0, 0, 0, 0, 0, 0, 0, testShortMiss(0, cB...)))
		// Both cursors wrapped to 0 naturally; C writes slot 0.
		decodeTestBands(t, d, 0, 2, w, h,
			testBand(0, 0, 0, 0, 0, 0, 0, testShortMiss(0, cC...)))
		if d.vBarCursor != 1 || d.shortCursor != 1 {
			t.Fatalf("cursors = %d, %d; want 1, 1", d.vBarCursor, d.shortCursor)
		}
		vPage0, vPageLast := d.vBars[0], d.vBars[vBarPageCount-1]
		sPage0, sPageLast := d.shortVBars[0], d.shortVBars[shortVBarPageCount-1]
		if vPage0 == nil || vPageLast == nil || sPage0 == nil || sPageLast == nil {
			t.Fatal("sparse boundary pages not allocated")
		}
		for i := 1; i < vBarPageCount-1; i++ {
			if d.vBars[i] != nil {
				t.Fatalf("vBars page %d unexpectedly allocated", i)
			}
		}
		for i := 1; i < shortVBarPageCount-1; i++ {
			if d.shortVBars[i] != nil {
				t.Fatalf("shortVBars page %d unexpectedly allocated", i)
			}
		}
		if got := d.vBars[0][0].rgba[0]; got != px(cC) {
			t.Fatalf("slot 0 before reset = %#x, want %#x", got, px(cC))
		}

		// Cache reset rewinds cursors from 1 to 0; D overwrites slot 0.
		decodeTestBands(t, d, flagCacheReset, 3, w, h,
			testBand(0, 0, 0, 0, 0, 0, 0, testShortMiss(0, cD...)))
		if d.vBarCursor != 1 || d.shortCursor != 1 {
			t.Fatalf("cursors after reset = %d, %d; want 1, 1", d.vBarCursor, d.shortCursor)
		}
		if d.vBars[0] != vPage0 || d.vBars[vBarPageCount-1] != vPageLast ||
			d.shortVBars[0] != sPage0 || d.shortVBars[shortVBarPageCount-1] != sPageLast {
			t.Fatal("cache reset reallocated existing pages")
		}
		for i := 1; i < vBarPageCount-1; i++ {
			if d.vBars[i] != nil {
				t.Fatalf("vBars page %d allocated after reset", i)
			}
		}
		for i := 1; i < shortVBarPageCount-1; i++ {
			if d.shortVBars[i] != nil {
				t.Fatalf("shortVBars page %d allocated after reset", i)
			}
		}
		if got := d.vBars[0][255].rgba[0]; got != px(cA) {
			t.Errorf("slot 255 after reset = %#x, want %#x", got, px(cA))
		}
		if got := d.vBars[vBarPageCount-1][255].rgba[0]; got != px(cB) {
			t.Errorf("slot 32767 after reset = %#x, want %#x", got, px(cB))
		}
		if got := d.vBars[0][0].rgba[0]; got != px(cD) {
			t.Errorf("slot 0 after reset = %#x, want %#x", got, px(cD))
		}
		if got := d.shortVBars[0][255].rgba[0]; got != px(cA) {
			t.Errorf("short slot 255 after reset = %#x, want %#x", got, px(cA))
		}
		if got := d.shortVBars[shortVBarPageCount-1][255].rgba[0]; got != px(cB) {
			t.Errorf("short slot 16383 after reset = %#x, want %#x", got, px(cB))
		}
		if got := d.shortVBars[0][0].rgba[0]; got != px(cD) {
			t.Errorf("short slot 0 after reset = %#x, want %#x", got, px(cD))
		}
	})

	t.Run("full pages", func(t *testing.T) {
		const width = vBarStorageSize
		band := make([]byte, 0, 11+width*5)
		band = append(band, testBandHeader(0, width-1, 0, 0, 0, 0, 0)...)
		for i := range width {
			// SHORT_VBAR_CACHE_MISS: yOn=0, yOff=1, one B,G,R pixel.
			band = append(band, 0x00, 0x01, byte(i), byte(i>>8), 0x5A)
		}
		img := newImage(width, 1, 0)
		d := NewDecoder()
		if err := d.Decode(composition(0, 0, nil, band, nil), width, 1, img, width*4); err != nil {
			t.Fatalf("full ring decode: %v", err)
		}
		for i, p := range d.vBars {
			if p == nil {
				t.Fatalf("vBars page %d not allocated after full ring", i)
			}
		}
		for i, p := range d.shortVBars {
			if p == nil {
				t.Fatalf("shortVBars page %d not allocated after full ring", i)
			}
		}
		if d.vBarCursor != 0 || d.shortCursor != 0 {
			t.Fatalf("cursors after full ring = %d, %d; want 0, 0", d.vBarCursor, d.shortCursor)
		}
		last := bgrPx(0xFF, 0x7F, 0x5A)
		if got := d.vBars[vBarPageCount-1][vBarPageSize-1].rgba[0]; got != last {
			t.Fatalf("slot 32767 = %#x, want %#x", got, last)
		}
		if got := d.vBars[0][0].rgba[0]; got != bgrPx(0x00, 0x00, 0x5A) {
			t.Fatalf("slot 0 = %#x", got)
		}
		if got := d.shortVBars[shortVBarPageCount-1][vBarPageSize-1].rgba[0]; got != last {
			t.Fatalf("short slot 16383 = %#x, want %#x", got, last)
		}

		savedV := d.vBars
		savedS := d.shortVBars
		decodeTestBands(t, d, flagCacheReset, 1, w, h,
			testBand(0, 0, 0, 0, 0, 0, 0, testShortMiss(0, cD...)))
		if d.vBarCursor != 1 || d.shortCursor != 1 {
			t.Fatalf("cursors after reset = %d, %d; want 1, 1", d.vBarCursor, d.shortCursor)
		}
		for i := range savedV {
			if d.vBars[i] != savedV[i] {
				t.Fatalf("vBars page %d reallocated by reset", i)
			}
		}
		for i := range savedS {
			if d.shortVBars[i] != savedS[i] {
				t.Fatalf("shortVBars page %d reallocated by reset", i)
			}
		}
		if got := d.vBars[vBarPageCount-1][vBarPageSize-1].rgba[0]; got != last {
			t.Errorf("slot 32767 after reset = %#x, want %#x", got, last)
		}
		if got := d.vBars[0][0].rgba[0]; got != px(cD) {
			t.Errorf("slot 0 after reset = %#x, want %#x", got, px(cD))
		}
		if got := d.shortVBars[0][0].rgba[0]; got != px(cD) {
			t.Errorf("short slot 0 after reset = %#x, want %#x", got, px(cD))
		}

		img = decodeTestBands(t, d, 0, 2, 1, 1,
			testBand(0, 0, 0, 0, 0, 0, 0, testVBarHit(vBarStorageSize-1)))
		if got := pixelAt(img, 4, 0, 0); got != [4]byte{0x5A, 0x7F, 0xFF, 0xFF} {
			t.Errorf("post-reset hit on slot 32767 = %x", got)
		}
	})
}

// TestGlyphStoreWidths checks glyph writeback clipping and alpha forcing for
// edge widths and padded strides, with non-0xFF alpha bytes in the source.
func TestGlyphStoreWidths(t *testing.T) {
	widths := []int{0, 1, 2, 3, 4, 7, 8, 9, 15, 16, 17, 64}
	const height = 3
	for _, width := range widths {
		t.Run(fmt.Sprintf("width=%d", width), func(t *testing.T) {
			rowBytes := width * 4
			stride := rowBytes + 12
			dst := make([]byte, height*stride)
			for i := range dst {
				dst[i] = 0xA5
			}
			for y := range height {
				for x := range width {
					o := y*stride + x*4
					dst[o] = byte(1 + x*3 + y)
					dst[o+1] = byte(2 + x*5 + y)
					dst[o+2] = byte(3 + x*7 + y)
					dst[o+3] = byte(0x10 + (x+y*width)%0xE0) // never 0xFF
				}
			}

			glyph := glyphEntry{rgba: make([]byte, width*height*4)}
			for i := range glyph.rgba {
				glyph.rgba[i] = 0xCC
			}
			storeGlyph(&glyph, dst, stride, width, height)
			for y := range height {
				for x := range width {
					so := y*stride + x*4
					do := y*rowBytes + x*4
					for k := range 3 {
						if glyph.rgba[do+k] != dst[so+k] {
							t.Fatalf("pixel %d,%d channel %d = %#x, want %#x",
								x, y, k, glyph.rgba[do+k], dst[so+k])
						}
					}
					if glyph.rgba[do+3] != 0xFF {
						t.Fatalf("pixel %d,%d alpha = %#x, want 0xFF", x, y, glyph.rgba[do+3])
					}
				}
				for i := y*stride + rowBytes; i < (y+1)*stride; i++ {
					if dst[i] != 0xA5 {
						t.Fatalf("row %d padding byte %d modified: %#x", y, i, dst[i])
					}
				}
			}

			if width == 0 {
				// Decode rejects zero-width surfaces; the row helper above
				// still covers the empty-row case.
				return
			}

			// End-to-end writeback through Decode with a padded stride and no
			// residual/bands/subcodec layers, so source alpha stays non-0xFF.
			dec := NewDecoder()
			decDst := make([]byte, height*stride)
			copy(decDst, dst)
			before := bytes.Clone(decDst)
			pkt := []byte{flagGlyphIndex, 0}
			pkt = binary.LittleEndian.AppendUint16(pkt, 9)
			pkt = binary.LittleEndian.AppendUint32(pkt, 0)
			pkt = binary.LittleEndian.AppendUint32(pkt, 0)
			pkt = binary.LittleEndian.AppendUint32(pkt, 0)
			if err := dec.Decode(pkt, width, height, decDst, stride); err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if !bytes.Equal(decDst, before) {
				t.Fatal("Decode modified destination with no residual/bands/subcodec layers")
			}
			entry := &dec.glyphs[9]
			if entry.count != width*height {
				t.Fatalf("glyph count = %d, want %d", entry.count, width*height)
			}
			for y := range height {
				for x := range width {
					so := y*stride + x*4
					do := y*rowBytes + x*4
					for k := range 3 {
						if entry.rgba[do+k] != decDst[so+k] {
							t.Fatalf("decoded glyph pixel %d,%d channel %d = %#x, want %#x",
								x, y, k, entry.rgba[do+k], decDst[so+k])
						}
					}
					if entry.rgba[do+3] != 0xFF {
						t.Fatalf("decoded glyph pixel %d,%d alpha = %#x, want 0xFF",
							x, y, entry.rgba[do+3])
					}
				}
			}
		})
	}
}

// TestFlushVBarBatch8Rows verifies the 8-wide V-bar batch writer writes every
// row (even and odd heights) with distinct per-column, per-row pixels and
// preserves padded stride bytes outside the 8-column span.
func TestFlushVBarBatch8Rows(t *testing.T) {
	for _, count := range []int{0, 1, 2, 3, 4, 5, 7, 8, 9, 15, 16, 52} {
		t.Run(fmt.Sprintf("count=%d", count), func(t *testing.T) {
			var bars [8]vBar
			var batch [8]*vBar
			for k := range 8 {
				bars[k].setCount(count)
				for y := range count {
					bars[k].rgba[y] = uint32(0xFF000000) | uint32(k+1)<<16 | uint32(y+1)<<8 | uint32((k*31+y*17)&0xFF)
				}
				batch[k] = &bars[k]
			}
			const bx, yStart, width = 3, 2, 16
			stride := width*4 + 12
			height := yStart + count + 2
			got := make([]byte, height*stride)
			want := make([]byte, len(got))
			for i := range got {
				got[i] = 0xAA
				want[i] = 0xAA
			}
			for y := range count {
				rowOff := (yStart+y)*stride + bx*4
				for k := range 8 {
					binary.LittleEndian.PutUint32(want[rowOff+k*4:], batch[k].rgba[y])
				}
			}
			flushVBarBatch(got, stride, bx, yStart, count, &batch, 8)
			if !bytes.Equal(got, want) {
				t.Fatalf("flushVBarBatch mismatch for count=%d", count)
			}
		})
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
