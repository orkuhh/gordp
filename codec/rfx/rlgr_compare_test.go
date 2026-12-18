package rfx

import (
	"math/rand"
	"slices"
	"testing"
)

// TestRLGRMatchesReference checks the RLGR decoder against the one it
// replaced, on random, valid and cut short data.
func TestRLGRMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	a, b := make([]int16, TilePixels), make([]int16, TilePixels)
	for it := 0; it < 50000; it++ {
		var data []byte
		switch it % 3 {
		case 0:
			data = make([]byte, 1+rng.Intn(64))
			rng.Read(data)
		case 1: // valid streams
			c := make([]int16, TilePixels)
			for i := range c {
				if rng.Intn(4) == 0 {
					c[i] = int16(rng.Intn(2001) - 1000)
				}
			}
			mode := uint8(RLGR1)
			if it%2 == 0 {
				mode = RLGR3
			}
			data = rlgrEncode(mode, c)
			if n := rng.Intn(len(data) + 1); it%5 == 0 && n > 0 {
				data = data[:n]
			}
		case 2:
			data = make([]byte, 1+rng.Intn(4000))
			for i := range data {
				data[i] = byte(rng.Intn(4)) // runs of zeros
				if rng.Intn(5) == 0 {
					data[i] = 0xFF
				}
			}
		}
		for _, mode := range []uint8{RLGR1, RLGR3} {
			e1 := rlgrDecodeRef(mode, data, a)
			e2 := rlgrDecode(mode, data, b)
			if e1 != e2 || (e1 == nil && !slices.Equal(a, b)) {
				t.Fatalf("it %d mode %d: %v %v", it, mode, e1, e2)
			}
		}
	}
}
