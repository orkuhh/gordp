package progressive

import (
	"bytes"
	"math/rand"
	"sync"
	"testing"

	"github.com/orkuhh/gordp/codec/rfx"
)

func TestProgressiveAVX2MatchesScalar(t *testing.T) {
	if !useAVX2 {
		t.Skip("AVX2 not available")
	}
	rng := rand.New(rand.NewSource(505))
	extremes := []int16{-32768, -32767, -16384, -3, -2, -1, 0, 1, 2, 3, 16384, 32766, 32767}

	// 1. idwtHorizExAVX2 across all 3 levels (including strict slice bounds on nH=31).
	for _, lvl := range []struct{ nL, nH, rows int }{
		{9, 8, 9},
		{9, 8, 8},
		{17, 16, 17},
		{17, 16, 16},
		{33, 31, 33},
		{33, 31, 31},
	} {
		step := lvl.nL + lvl.nH
		low := make([]int16, lvl.rows*lvl.nL)
		high := make([]int16, lvl.rows*lvl.nH)
		got := make([]int16, lvl.rows*step)
		want := make([]int16, lvl.rows*step)
		for iter := range 100 {
			for i := range low {
				if iter < 25 {
					low[i] = extremes[rng.Intn(len(extremes))]
				} else {
					low[i] = int16(rng.Intn(65536) - 32768)
				}
			}
			for i := range high {
				if iter < 25 {
					high[i] = extremes[rng.Intn(len(extremes))]
				} else {
					high[i] = int16(rng.Intn(65536) - 32768)
				}
			}
			idwtHorizExAVX2(&low[0], &high[0], &got[0], lvl.rows, lvl.nL, lvl.nH)
			for r := 0; r < lvl.rows; r++ {
				idwtRowExtrapolate(low[r*lvl.nL:(r+1)*lvl.nL], high[r*lvl.nH:(r+1)*lvl.nH], want[r*step:(r+1)*step], lvl.nL, lvl.nH)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("lvl (%d,%d) iter=%d idx=%d: got %d want %d", lvl.nL, lvl.nH, iter, i, got[i], want[i])
				}
			}
		}
	}

	// 2. extractSignsAVX2 across ALL 65536 possible int16 values.
	all16 := make([]int16, 65536)
	wantSign := make([]byte, 65536)
	for i := range 65536 {
		v := int16(i - 32768)
		all16[i] = v
		if v > 0 {
			wantSign[i] = signPos
		} else if v < 0 {
			wantSign[i] = signNeg
		}
	}
	gotSign := make([]byte, 65536)
	extractSignsAVX2(&all16[0], &gotSign[0], len(all16))
	if !bytes.Equal(gotSign, wantSign) {
		t.Fatalf("extractSignsAVX2 mismatch")
	}

	// 3. addSaturateInt16AVX2 across random + extreme saturation pairs.
	buf := make([]int16, rfx.TilePixels)
	cur := make([]int16, rfx.TilePixels)
	wantBuf := make([]int16, rfx.TilePixels)
	for i := range buf {
		if i < 256 {
			buf[i] = extremes[rng.Intn(len(extremes))]
			cur[i] = extremes[rng.Intn(len(extremes))]
		} else {
			buf[i] = int16(rng.Intn(65536) - 32768)
			cur[i] = int16(rng.Intn(65536) - 32768)
		}
		wantBuf[i] = clamp16(int(buf[i]) + int(cur[i]))
	}
	addSaturateInt16AVX2(&buf[0], &cur[0], len(buf))
	for i := range buf {
		if buf[i] != wantBuf[i] || cur[i] != wantBuf[i] {
			t.Fatalf("addSaturateInt16AVX2 idx=%d: got (%d,%d) want %d", i, buf[i], cur[i], wantBuf[i])
		}
	}
}

func TestProgressivePoolConcurrentSafety(t *testing.T) {
	rng := rand.New(rand.NewSource(606))
	u := newUpgradeSequence(rng, 0, 0, 0)
	msg := buildBenchProgressiveGrid(u, 0, 4, 4)

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			d := NewDecoder()
			d.CreateSurface(0, 256, 256)
			s := newSurfaceBuf(256, 256)
			for range 15 {
				if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
					t.Errorf("g=%d decode: %v", id, err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}
