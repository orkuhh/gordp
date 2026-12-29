package rfx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// decodeSample parses data, failing the test on an error.
func decodeSample(t *testing.T, ctx *Context, data []byte) *Frame {
	t.Helper()
	frame, err := ParseRFXMessage(data, ctx)
	if err != nil {
		t.Fatalf("ParseRFXMessage: %v", err)
	}
	return frame
}

func checkSampleTile(t *testing.T, tile *Tile) {
	t.Helper()
	if len(tile.RGBA) != TileRGBASize {
		t.Fatalf("tile has %d bytes", len(tile.RGBA))
	}
	exact := 0
	for i, want := range samplePicture {
		px := tile.RGBA[i*4 : i*4+4]
		w := [3]byte{byte(want >> 16), byte(want >> 8), byte(want)}
		if px[3] != 255 || diff(px[0], w[0]) > 1 || diff(px[1], w[1]) > 1 || diff(px[2], w[2]) > 1 {
			t.Fatalf("pixel %d,%d: %v, want %v", i%64, i/64, px, w)
		}
		if px[0] == w[0] && px[1] == w[1] && px[2] == w[2] {
			exact++
		}
	}
	// The reference is the picture before lossy coding, so not every
	// pixel can match; rounding YCbCr->RGB matches 3411 (flooring, as
	// FreeRDP, 751).
	if exact < 3400 {
		t.Errorf("only %d of 4096 pixels match exactly", exact)
	}
}

// The sample decodes exactly as FreeRDP decodes it, not just within ±1.
func TestSampleExact(t *testing.T) {
	ctx := NewContext()
	decodeSample(t, ctx, sampleHeader)
	if ctx.Width != 64 || ctx.Height != 64 || ctx.EntropyMode != RLGR3 {
		t.Errorf("context %+v", *ctx)
	}
	frame := decodeSample(t, ctx, sampleData)
	if len(frame.Tiles) != 1 {
		t.Fatalf("%d tiles", len(frame.Tiles))
	}
	if tl := frame.Tiles[0]; tl.X != 0 || tl.Y != 0 {
		t.Errorf("tile at %d,%d", tl.X, tl.Y)
	}
	checkSampleTile(t, frame.Tiles[0])
	if len(frame.Rects) != 1 || frame.Rects[0] != (Rect{0, 0, 64, 64}) {
		t.Errorf("rects %v", frame.Rects)
	}
}

// Header and frame messages in one stream, as in a WireToSurface1.
func TestSampleOneStream(t *testing.T) {
	data := append(append([]byte{}, sampleHeader...), sampleData...)
	frame := decodeSample(t, NewContext(), data)
	if len(frame.Tiles) != 1 {
		t.Fatalf("%d tiles", len(frame.Tiles))
	}
	checkSampleTile(t, frame.Tiles[0])
}

// Frame messages with no header ever seen use the tileset's entropy mode.
func TestSampleNoHeader(t *testing.T) {
	frame := decodeSample(t, NewContext(), sampleData)
	if len(frame.Tiles) != 1 {
		t.Fatalf("%d tiles", len(frame.Tiles))
	}
	checkSampleTile(t, frame.Tiles[0])
}

// Header messages can repeat, and unknown blocks are skipped.
func TestRepeatedHeadersAndUnknownBlocks(t *testing.T) {
	unknown := []byte{0x34, 0x12, 10, 0, 0, 0, 1, 2, 3, 4}
	var data []byte
	data = append(data, sampleHeader...)
	data = append(data, unknown...)
	data = append(data, sampleHeader...)
	data = append(data, sampleData[:14]...) // frame begin
	data = append(data, unknown...)
	data = append(data, sampleData[14:]...)
	data = append(data, 0xff, 0xff) // trailing bytes shorter than a block header
	frame := decodeSample(t, NewContext(), data)
	if len(frame.Tiles) != 1 {
		t.Fatalf("%d tiles", len(frame.Tiles))
	}
	checkSampleTile(t, frame.Tiles[0])
}

// An empty region is the channel's size.
func TestEmptyRegion(t *testing.T) {
	ctx := NewContext()
	decodeSample(t, ctx, sampleHeader)
	region := []byte{0xc6, 0xcc, 15, 0, 0, 0, 1, 0, 1, 0, 0, 0xc1, 0xca, 1, 0}
	frame := decodeSample(t, ctx, region)
	if len(frame.Rects) != 1 || frame.Rects[0] != (Rect{0, 0, 64, 64}) {
		t.Errorf("rects %v", frame.Rects)
	}
	frame = decodeSample(t, NewContext(), region)
	if len(frame.Rects) != 0 {
		t.Errorf("rects %v with no channel size", frame.Rects)
	}
}

func TestBadHeaders(t *testing.T) {
	for name, mutate := range map[string]func([]byte){
		"sync magic":    func(b []byte) { b[6] = 0 },
		"sync version":  func(b []byte) { b[10] = 2 },
		"context id":    func(b []byte) { b[18] = 2 },
		"context chan":  func(b []byte) { b[19] = 0 },
		"entropy":       func(b []byte) { b[24] = 0xa0 },
		"codec version": func(b []byte) { b[31] = 2 },
		"channel size":  func(b []byte) { b[43], b[44] = 0, 0 },
	} {
		b := append([]byte{}, sampleHeader...)
		mutate(b)
		if _, err := ParseRFXMessage(b, NewContext()); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	b := append([]byte{}, sampleData...)
	b[2] = 0xff // frame begin longer than the stream
	if _, err := ParseRFXMessage(b, NewContext()); !errors.Is(err, ErrInvalidBlockLength) {
		t.Errorf("long block: %v", err)
	}
}

// tilesetStream builds the sample's frame with the sample tile repeated
// at n positions.
func tilesetStream(n int) []byte {
	const tsOff = 14 + 23 // frame begin, region
	ts := sampleData[tsOff:]
	tsLen := binary.LittleEndian.Uint32(ts[2:])
	ts = ts[:tsLen]
	head := append([]byte{}, ts[:27]...) // block header, channel, tileset fields, 1 quant
	tile := ts[27:]
	var tiles []byte
	for i := 0; i < n; i++ {
		t := append([]byte{}, tile...)
		binary.LittleEndian.PutUint16(t[9:], uint16(i%30))
		binary.LittleEndian.PutUint16(t[11:], uint16(i/30))
		tiles = append(tiles, t...)
	}
	binary.LittleEndian.PutUint16(head[16:], uint16(n))
	binary.LittleEndian.PutUint32(head[18:], uint32(len(tiles)))
	binary.LittleEndian.PutUint32(head[2:], uint32(len(head)+len(tiles)))
	var out []byte
	out = append(out, sampleData[:tsOff]...)
	out = append(out, head...)
	out = append(out, tiles...)
	out = append(out, sampleData[tsOff+int(tsLen):]...)
	return out
}

// A full-screen frame's worth of tiles decodes, in parallel, the same.
func TestManyTiles(t *testing.T) {
	ctx := NewContext()
	decodeSample(t, ctx, sampleHeader)
	frame := decodeSample(t, ctx, tilesetStream(510))
	if len(frame.Tiles) != 510 {
		t.Fatalf("%d tiles", len(frame.Tiles))
	}
	for i, tl := range frame.Tiles {
		if int(tl.X) != i%30 || int(tl.Y) != i/30 {
			t.Fatalf("tile %d at %d,%d", i, tl.X, tl.Y)
		}
		if !bytes.Equal(tl.RGBA, frame.Tiles[0].RGBA) {
			t.Fatalf("tile %d differs", i)
		}
	}
	checkSampleTile(t, frame.Tiles[0])
}

// No input makes ParseRFXMessage panic: every prefix of the sample, and
// random mutations of it.
func TestMalformedInput(t *testing.T) {
	full := append(append([]byte{}, sampleHeader...), tilesetStream(2)...)
	for n := 0; n <= len(full); n++ {
		_, _ = ParseRFXMessage(full[:n], NewContext())
		ctx := NewContext()
		_, _ = ParseRFXMessage(sampleHeader, ctx)
		_, _ = ParseRFXMessage(sampleData[:min(n, len(sampleData))], ctx)
	}
	rng := rand.New(rand.NewSource(1))
	iters := 5000
	if testing.Short() {
		iters = 500
	}
	b := make([]byte, len(full))
	for i := 0; i < iters; i++ {
		copy(b, full)
		for m := rng.Intn(8) + 1; m > 0; m-- {
			p := rng.Intn(len(b))
			switch rng.Intn(3) {
			case 0:
				b[p] = byte(rng.Intn(256))
			case 1:
				b[p] ^= 1 << rng.Intn(8)
			case 2:
				b[p] = []byte{0, 0xff, 0x7f, 0x80}[rng.Intn(4)]
			}
		}
		_, _ = ParseRFXMessage(b[:rng.Intn(len(b)+1)], NewContext())
		_, _ = ParseRFXMessage(b, NewContext())
	}
	// Random component data in a valid tile.
	for i := 0; i < 500; i++ {
		copy(b, full)
		hdr := len(sampleHeader) + 14 + 23 + 27 + 19
		for p := hdr; p < hdr+2000; p++ {
			b[p] = byte(rng.Intn(256))
		}
		_, _ = ParseRFXMessage(b, NewContext())
	}
}

// rlgrEncode is FreeRDP's rfx_rlgr_encode, for round trips.
func rlgrEncode(mode uint8, data []int16) []byte {
	var out []byte
	var acc uint64
	var nacc uint
	put := func(n uint, v uint32) {
		for ; n > 0; n-- {
			acc = acc<<1 | uint64(v>>(n-1)&1)
			nacc++
			if nacc == 8 {
				out = append(out, byte(acc))
				acc, nacc = 0, 0
			}
		}
	}
	putBit := func(count uint32, bit uint32) {
		for ; count > 0; count-- {
			put(1, bit)
		}
	}
	update := func(p *uint32, d int) uint32 {
		v := int(*p) + d
		v = max(0, min(v, kpMax))
		*p = uint32(v)
		return *p >> lsGR
	}
	codeGR := func(krp *uint32, val uint32) {
		kr := *krp >> lsGR
		vk := val >> kr
		putBit(vk, 1)
		putBit(1, 0)
		if kr > 0 {
			put(uint(kr), val&(1<<kr-1))
		}
		if vk == 0 {
			update(krp, -2)
		} else if vk > 1 {
			update(krp, int(vk))
		}
	}
	twoMS := func(v int16) uint32 {
		if v >= 0 {
			return 2 * uint32(v)
		}
		return uint32(-2*int32(v) - 1)
	}
	k, kp, krp := uint32(1), uint32(8), uint32(8)
	i := 0
	next := func() int16 {
		if i < len(data) {
			i++
			return data[i-1]
		}
		return 0
	}
	for i < len(data) {
		if k != 0 {
			zeros := uint32(0)
			in := next()
			for in == 0 && i < len(data) {
				zeros++
				in = next()
			}
			if in == 0 && i == len(data) {
				zeros++
			}
			for runmax := uint32(1) << k; zeros >= runmax; runmax = 1 << k {
				putBit(1, 0)
				zeros -= runmax
				k = update(&kp, upGR)
			}
			putBit(1, 1)
			put(uint(k), zeros)
			mag := uint32(in)
			sign := uint32(0)
			if in < 0 {
				mag, sign = uint32(-int32(in)), 1
			}
			putBit(1, sign)
			if mag > 0 {
				mag--
			}
			codeGR(&krp, mag)
			k = update(&kp, -dnGR)
		} else if mode == RLGR1 {
			v := twoMS(next())
			codeGR(&krp, v)
			if v != 0 {
				k = update(&kp, -dqGR)
			} else {
				k = update(&kp, uqGR)
			}
		} else {
			v1, v2 := twoMS(next()), twoMS(next())
			sum := v1 + v2
			codeGR(&krp, sum)
			n := uint(0)
			for s := sum; s != 0; s >>= 1 {
				n++
			}
			put(n, v1)
			if v1 != 0 && v2 != 0 {
				k = update(&kp, -2*dqGR)
			} else if v1 == 0 && v2 == 0 {
				k = update(&kp, 2*uqGR)
			}
		}
	}
	if nacc > 0 {
		out = append(out, byte(acc<<(8-nacc)))
	}
	return out
}

func TestRLGRRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	in := make([]int16, TilePixels)
	out := make([]int16, TilePixels)
	for _, mode := range []uint8{RLGR1, RLGR3} {
		for iter := 0; iter < 300; iter++ {
			density := rng.Float64()
			scale := []int{2, 16, 300, 4000}[rng.Intn(4)]
			for i := range in {
				in[i] = 0
				if rng.Float64() < density {
					in[i] = int16(rng.Intn(2*scale+1) - scale)
				}
			}
			enc := rlgrEncode(mode, in)
			for i := range out {
				out[i] = 12345
			}
			if err := rlgrDecode(mode, enc, out); err != nil {
				t.Fatalf("mode %d: %v", mode, err)
			}
			for i := range in {
				if in[i] != out[i] {
					t.Fatalf("mode %d iter %d: coefficient %d is %d, want %d", mode, iter, i, out[i], in[i])
				}
			}
		}
	}
}

func TestRLGR3CodeFFFFParity(t *testing.T) {
	// Lead-in: in[0]=1 drops k to 0 (RL mode, kr=0), then two nonzero pairs
	// raise kr to 10 while keeping k=0. Then (-1, 32767) encodes code=0xFFFF
	// with v1=1, v2=0xFFFE, followed by trailing pairs so >= 8 bytes remain.
	makeStream := func(v1Pair [2]int16) []byte {
		in := make([]int16, TilePixels)
		in[0] = 1
		in[1], in[2] = 1, 16
		in[3], in[4] = 1, 1024
		in[5], in[6] = v1Pair[0], v1Pair[1]
		for i := 7; i < 71; i++ {
			in[i] = 1
		}
		return rlgrEncode(RLGR3, in)
	}

	enc := makeStream([2]int16{-1, 32767})
	got := make([]int16, TilePixels)
	want := make([]int16, TilePixels)
	gotErr := rlgrDecode(RLGR3, enc, got)
	wantErr := rlgrDecodeRef(RLGR3, enc, want)
	if gotErr != nil || wantErr != nil {
		t.Fatalf("code=0xFFFF (v1=1, v2=0xFFFE): got err=%v, ref err=%v; want both nil", gotErr, wantErr)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("code=0xFFFF mismatch at %d: got %d, want %d", i, got[i], want[i])
		}
	}
	if got[5] != -1 || got[6] != 32767 {
		t.Fatalf("decoded pair = (%d, %d), want (-1, 32767)", got[5], got[6])
	}

	// Encode the same code=0xFFFF with v1=0 (giving v2=0xFFFF): both reject.
	badEnc := func() []byte {
		var out []byte
		var acc uint64
		var nacc uint
		put := func(n uint, v uint32) {
			for ; n > 0; n-- {
				acc = acc<<1 | uint64(v>>(n-1)&1)
				nacc++
				if nacc == 8 {
					out = append(out, byte(acc))
					acc, nacc = 0, 0
				}
			}
		}
		putBit := func(c uint32, b uint32) {
			for ; c > 0; c-- {
				put(1, b)
			}
		}
		// in[0]=1 (k=1, kr=1): run=0, sign=0, mag-1=0 -> kp=2 (k=0), krp=6 (kr=0)
		put(5, 0b10000)
		// (1, 16) -> v=(2,32), sum=34, kr=0: 34 ones, 0, nb=6 v1=2 -> krp=40 (kr=5)
		putBit(34, 1)
		put(1, 0)
		put(6, 2)
		// (1, 1024) -> v=(2,2048), sum=2050, kr=5: vk=64, rem=2, nb=12 v1=2 -> krp=80 (kr=10)
		putBit(64, 1)
		put(1, 0)
		put(5, 2)
		put(12, 2)
		// code=0xFFFF at kr=10: vk=63, rem=1023, nb=16, v1=0 (so v2=0xFFFF)
		putBit(63, 1)
		put(1, 0)
		put(10, 1023)
		put(16, 0)
		// 16 trailing bytes so len(cur) >= 8.
		for range 16 {
			put(8, 0)
		}
		if nacc > 0 {
			out = append(out, byte(acc<<(8-nacc)))
		}
		return out
	}()
	if gotErr, wantErr := rlgrDecode(RLGR3, badEnc, got), rlgrDecodeRef(RLGR3, badEnc, want); gotErr != ErrRLGRDecodeError || wantErr != ErrRLGRDecodeError {
		t.Fatalf("code=0xFFFF (v1=0, v2=0xFFFF): got err=%v, ref err=%v; want ErrRLGRDecodeError", gotErr, wantErr)
	}
}

func TestDequantizeBands(t *testing.T) {
	buf := make([]int16, TilePixels)
	for i := range buf {
		buf[i] = 1
	}
	q := quantValues{1, 2, 3, 4, 5, 6, 7, 8, 9, 10} // LL3 LH3 HL3 HH3 LH2 HL2 HH2 LH1 HL1 HH1
	if err := dequantize(buf, &q); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		off  int
		want int16
	}{
		{offsetHL1, 1 << 8}, {offsetLH1, 1 << 7}, {offsetHH1, 1 << 9},
		{offsetHL2, 1 << 5}, {offsetLH2, 1 << 4}, {offsetHH2, 1 << 6},
		{offsetHL3, 1 << 2}, {offsetLH3, 1 << 1}, {offsetHH3, 1 << 3}, {offsetLL3, 1},
	} {
		if buf[c.off] != c.want {
			t.Errorf("band at %d: %d, want %d", c.off, buf[c.off], c.want)
		}
	}
	q[0] = 0
	if err := dequantize(buf, &q); err == nil {
		t.Error("quant value 0 accepted")
	}
}

func TestParseTilesetBoundedByTilesDataSize(t *testing.T) {
	const tsOff = 14 + 23
	ts := sampleData[tsOff:]
	tsLen := binary.LittleEndian.Uint32(ts[2:])
	head := append([]byte{}, ts[:27]...)
	tile := ts[27:tsLen]
	// Declare numTiles=1 but tilesDataSize smaller than the tile body.
	binary.LittleEndian.PutUint16(head[16:], 1)
	binary.LittleEndian.PutUint32(head[18:], uint32(len(tile)-1))
	binary.LittleEndian.PutUint32(head[2:], uint32(len(head)+len(tile)))
	var stream []byte
	stream = append(stream, sampleHeader...)
	stream = append(stream, sampleData[:tsOff]...)
	stream = append(stream, head...)
	stream = append(stream, tile...)
	if _, err := ParseRFXMessage(stream, NewContext()); !errors.Is(err, ErrInvalidBlockLength) {
		t.Fatalf("tileset escaped tilesDataSize: got %v, want ErrInvalidBlockLength", err)
	}
}

func TestExportSliceLengthGuards(t *testing.T) {
	expectPanic := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if r := recover(); r == nil {
				t.Errorf("%s did not panic on short slice", name)
			}
		}()
		fn()
	}
	ok := make([]int16, TilePixels)
	short := make([]int16, TilePixels-1)
	okOut := make([]byte, TileRGBASize)
	shortOut := make([]byte, TileRGBASize-1)
	expectPanic("InverseDWT short buf", func() { InverseDWT(short, ok) })
	expectPanic("InverseDWT short tmp", func() { InverseDWT(ok, short) })
	expectPanic("YCbCrToRGBA short y", func() { YCbCrToRGBA(short, ok, ok, okOut) })
	expectPanic("YCbCrToRGBA short out", func() { YCbCrToRGBA(ok, ok, ok, shortOut) })
}

func BenchmarkFrame510Tiles(b *testing.B) {
	ctx := NewContext()
	if _, err := ParseRFXMessage(sampleHeader, ctx); err != nil {
		b.Fatal(err)
	}
	data := tilesetStream(510)
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ParseRFXMessage(data, ctx); err != nil {
			b.Fatal(err)
		}
	}
}

// corruptFirstTileY copies a bench frame and zeroes the first tile's Y
// component length, so decoding that tile fails with ErrRLGRDecodeError.
func corruptFirstTileY(t *testing.T, data []byte) []byte {
	t.Helper()
	out := append([]byte(nil), data...)
	for off := 0; off+6 <= len(out); {
		typ := binary.LittleEndian.Uint16(out[off:])
		n := int(binary.LittleEndian.Uint32(out[off+2:]))
		if n < 6 || off+n > len(out) {
			t.Fatalf("bad block length %d at offset %d", n, off)
		}
		if typ == BlockExtension {
			body := off + 6
			// body: codec/channel (2), subtype (2), idx (2), props (2),
			// numQuant (1), tileSize (1), numTiles (2), tilesDataSize (4).
			if body+16 > len(out) {
				t.Fatal("short tileset")
			}
			numQuant := int(out[body+8])
			tile := body + 16 + 5*numQuant
			if tile+19 > len(out) {
				t.Fatal("short tile")
			}
			// Tile header: blockType (2), blockLen (4), quantIdx (3),
			// xIdx (2), yIdx (2), yLen (2), cbLen (2), crLen (2).
			binary.LittleEndian.PutUint16(out[tile+13:], 0)
			return out
		}
		off += n
	}
	t.Fatal("no tileset block")
	return nil
}

type rfxDecodedFrame struct {
	tiles []*Tile
	rects []Rect
}

func decodeRFXRef(t *testing.T, data []byte) rfxDecodedFrame {
	t.Helper()
	frame, err := ParseRFXMessage(data, NewContext())
	if err != nil {
		t.Fatalf("reference decode: %v", err)
	}
	out := rfxDecodedFrame{
		tiles: make([]*Tile, len(frame.Tiles)),
		rects: append([]Rect(nil), frame.Rects...),
	}
	for i, tl := range frame.Tiles {
		out.tiles[i] = &Tile{X: tl.X, Y: tl.Y, RGBA: append([]byte(nil), tl.RGBA...)}
	}
	return out
}

// Eight goroutines decode independent Contexts concurrently, mixing 1/2/3/4/16/64
// tile workloads and a frame that fails mid-tile-decode; every output must be
// bit-exact with a sequential decode and the pool must stay usable after errors.
func TestConcurrentDecodersMatchSequential(t *testing.T) {
	type workload struct {
		name    string
		data    []byte
		wantErr error
	}
	workloads := []workload{
		{"rlgr1-1tile", buildBenchRFXFrame(RLGR1, 1, false, 801), nil},
		{"rlgr1-2tiles", buildBenchRFXFrame(RLGR1, 2, false, 802), nil},
		{"rlgr1-3tiles", buildBenchRFXFrame(RLGR1, 3, false, 803), nil},
		{"rlgr1-4tiles", buildBenchRFXFrame(RLGR1, 4, false, 804), nil},
		{"rlgr3-16tiles", buildBenchRFXFrame(RLGR3, 16, false, 805), nil},
		{"rlgr3-sparse-64tiles", buildBenchRFXFrame(RLGR3, 64, true, 806), nil},
	}
	bad := corruptFirstTileY(t, buildBenchRFXFrame(RLGR1, 4, false, 807))
	workloads = append(workloads, workload{"bad-rlgr1-4tiles", bad, ErrRLGRDecodeError})

	refs := make([]rfxDecodedFrame, len(workloads))
	for i, wl := range workloads {
		if wl.wantErr != nil {
			if _, err := ParseRFXMessage(wl.data, NewContext()); !errors.Is(err, wl.wantErr) {
				t.Fatalf("%s reference: got %v, want %v", wl.name, err, wl.wantErr)
			}
			continue
		}
		refs[i] = decodeRFXRef(t, wl.data)
	}

	const goroutines = 8
	const rounds = 12
	start := make(chan struct{})
	errCh := make(chan error, goroutines*rounds*len(workloads))
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			ctx := NewContext()
			<-start
			for r := 0; r < rounds; r++ {
				for wi, wl := range workloads {
					frame, err := ParseRFXMessage(wl.data, ctx)
					if wl.wantErr != nil {
						if !errors.Is(err, wl.wantErr) {
							errCh <- fmt.Errorf("g%d r%d %s: err %v, want %v", g, r, wl.name, err, wl.wantErr)
						}
						if frame != nil {
							errCh <- fmt.Errorf("g%d r%d %s: non-nil frame on error", g, r, wl.name)
						}
						continue
					}
					if err != nil {
						errCh <- fmt.Errorf("g%d r%d %s: %v", g, r, wl.name, err)
						continue
					}
					ref := refs[wi]
					if len(frame.Tiles) != len(ref.tiles) {
						errCh <- fmt.Errorf("g%d r%d %s: %d tiles, want %d", g, r, wl.name, len(frame.Tiles), len(ref.tiles))
						continue
					}
					if !slices.Equal(frame.Rects, ref.rects) {
						errCh <- fmt.Errorf("g%d r%d %s: rects %v, want %v", g, r, wl.name, frame.Rects, ref.rects)
					}
					for ti, tl := range frame.Tiles {
						rt := ref.tiles[ti]
						if tl.X != rt.X || tl.Y != rt.Y || !bytes.Equal(tl.RGBA, rt.RGBA) {
							errCh <- fmt.Errorf("g%d r%d %s: tile %d mismatch", g, r, wl.name, ti)
							break
						}
					}
				}
			}
		}(g)
	}
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

func TestWorkerPoolPanicDoesNotHang(t *testing.T) {
	ctx := NewContext()
	ctx.EntropyMode = RLGR1
	data := buildBenchRFXFrame(RLGR1, 4, false, 901)
	if _, err := ParseRFXMessage(data, ctx); err != nil {
		t.Fatal(err)
	}
	if len(ctx.jobs) != 4 {
		t.Fatalf("%d jobs", len(ctx.jobs))
	}
	// Nil *Tile pointers force a safe, recoverable panic in decodeOne.
	tiles := make([]*Tile, len(ctx.jobs))
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		err = tilePool.run(ctx.jobs, tiles, ctx.scratch, 4)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("tilePool.run hung after worker panic")
	}
	if err == nil || !strings.Contains(err.Error(), "panic") {
		t.Fatalf("got err %v, want panic-derived error", err)
	}
	// The pool must stay usable for later frames.
	if _, err := ParseRFXMessage(buildBenchRFXFrame(RLGR1, 4, false, 902), ctx); err != nil {
		t.Fatalf("decode after panic: %v", err)
	}
}

func TestNoGoroutineLeakPerContext(t *testing.T) {
	// Warm the pool to its full GOMAXPROCS-1 helper bound.
	ctx := NewContext()
	ctx.EntropyMode = RLGR1
	if _, err := ParseRFXMessage(buildBenchRFXFrame(RLGR1, 16, false, 911), ctx); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	base := runtime.NumGoroutine()

	data := buildBenchRFXFrame(RLGR1, 4, false, 912)
	for i := 0; i < 64; i++ {
		c := NewContext()
		c.EntropyMode = RLGR1
		if _, err := ParseRFXMessage(data, c); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	if after := runtime.NumGoroutine(); after > base+2 {
		t.Fatalf("goroutines grew from %d to %d after creating 64 contexts", base, after)
	}
}

func TestParseMessageAndNilContext(t *testing.T) {
	var nilCtx *Context
	if _, err := nilCtx.ParseMessage(sampleHeader); !errors.Is(err, ErrNilContext) {
		t.Fatalf("nil (*Context).ParseMessage: got %v, want ErrNilContext", err)
	}
	if _, err := ParseRFXMessage(sampleHeader, nil); !errors.Is(err, ErrNilContext) {
		t.Fatalf("ParseRFXMessage(nil): got %v, want ErrNilContext", err)
	}
	ctx := NewContext()
	if _, err := ctx.ParseMessage(sampleHeader); err != nil {
		t.Fatalf("ParseMessage(header): %v", err)
	}
	frame, err := ctx.ParseMessage(sampleData)
	if err != nil {
		t.Fatalf("ParseMessage(data): %v", err)
	}
	if len(frame.Tiles) != 1 {
		t.Fatalf("got %d tiles, want 1", len(frame.Tiles))
	}
	checkSampleTile(t, frame.Tiles[0])
}
