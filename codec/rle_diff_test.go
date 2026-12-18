package codec

import (
	"bytes"
	"math/rand"
	"testing"
)

// TestRLEMatchesReference checks rleDecode against the generic decoder it
// replaced, on random orders: where the new one takes the data, the
// pictures are the same.
func TestRLEMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	taken := 0
	for i := range 200000 {
		w, h := 1+rng.Intn(40), 1+rng.Intn(12)
		src := randomOrders(rng, 1+rng.Intn(60))
		check := func(name string, bpp int, got, want func(src, dst []byte, rowDelta int) bool) {
			a, b := make([]byte, w*h*bpp), make([]byte, w*h*bpp)
			ok := got(src, a, w*bpp)
			want(src, b, w*bpp)
			if ok {
				taken++
				if !bytes.Equal(a, b) {
					t.Fatalf("case %d %s: % x\ngot  % x\nwant % x", i, name, src, a, b)
				}
			}
		}
		check("8", 1, RLEDecompress8, func(s, d []byte, r int) bool { return rleDecompressRef(Pixel8, s, d, r) })
		check("16", 2, RLEDecompress16, func(s, d []byte, r int) bool { return rleDecompressRef(Pixel16, s, d, r) })
		check("24", 3, RLEDecompress24, func(s, d []byte, r int) bool { return rleDecompressRef(Pixel24, s, d, r) })
	}
	if taken < 100000 {
		t.Fatalf("only %d cases decoded", taken)
	}
}

// randomOrders makes n RLE orders, each whole, of random kinds.
func randomOrders(rng *rand.Rand, n int) []byte {
	var b []byte
	headers := []byte{0x00, 0x20, 0x40, 0x60, 0x80, 0xc0, 0xd0, 0xe0, 0xf0, 0xf1, 0xf2, 0xf3, 0xf4, 0xf6, 0xf7, 0xf8, 0xf9, 0xfa, 0xfd, 0xfe}
	for range n {
		h := headers[rng.Intn(len(headers))]
		switch {
		case h >= 0xf0 && h <= 0xf8:
			b = append(b, h, byte(rng.Intn(40)), 0)
		case h >= 0xf9:
			b = append(b, h)
		case h >= 0xc0:
			b = append(b, h|byte(rng.Intn(16)))
			if b[len(b)-1]&0x0f == 0 {
				b = append(b, byte(rng.Intn(20)))
			}
		default:
			b = append(b, h|byte(rng.Intn(32)))
			if b[len(b)-1]&0x1f == 0 {
				b = append(b, byte(rng.Intn(20)))
			}
		}
		// Pixels or bitmasks enough for any order of any depth.
		for range 4 * 8 {
			b = append(b, byte(rng.Intn(256)))
		}
	}
	return b
}
