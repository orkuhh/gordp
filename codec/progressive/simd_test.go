package progressive

import (
	"bytes"
	"math/rand"
	"sync"
	"testing"

	"github.com/orkuhh/gordp/codec/rfx"
)

func TestProgressiveSIMDMatchesScalar(t *testing.T) {
	if !useSIMD {
		t.Skip("SIMD not available")
	}
	rng := rand.New(rand.NewSource(505))
	extremes := []int16{-32768, -32767, -16384, -3, -2, -1, 0, 1, 2, 3, 16384, 32766, 32767}

	// 1. idwtHorizExSIMD across all 3 levels (including strict slice bounds on nH=31).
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
			idwtHorizExSIMD(&low[0], &high[0], &got[0], lvl.rows, lvl.nL, lvl.nH)
			for r := 0; r < lvl.rows; r++ {
				idwtRowExtrapolate(low[r*lvl.nL:(r+1)*lvl.nL], high[r*lvl.nH:(r+1)*lvl.nH], want[r*step:(r+1)*step], lvl.nL, lvl.nH)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("idwtHorizExSIMD lvl (%d,%d) iter=%d idx=%d: got %d want %d", lvl.nL, lvl.nH, iter, i, got[i], want[i])
				}
			}
		}
	}

	// 1b. idwtHorizExSIMD entry guard no-op check on invalid nH / rows.
	sentinel := []int16{1234, -5678}
	guardDst := []int16{42, 43}
	idwtHorizExSIMD(&sentinel[0], &sentinel[0], &guardDst[0], 0, 9, 8)
	idwtHorizExSIMD(&sentinel[0], &sentinel[0], &guardDst[0], 1, 9, 7)
	if guardDst[0] != 42 || guardDst[1] != 43 {
		t.Fatalf("idwtHorizExSIMD entry guard failed: got %v", guardDst)
	}

	// 2. idwtVerticalExMidSIMD across all 3 levels (vecCols=16, 32, 64).
	for _, lvl := range []struct{ nL, nH, step int }{
		{9, 8, 17},
		{17, 16, 33},
		{33, 31, 64},
	} {
		vecCols := lvl.step &^ 15
		l := make([]int16, lvl.nL*lvl.step)
		h := make([]int16, lvl.nH*lvl.step)
		got := make([]int16, lvl.step*lvl.step)
		want := make([]int16, lvl.step*lvl.step)
		for iter := range 100 {
			for i := range l {
				if iter < 25 {
					l[i] = extremes[rng.Intn(len(extremes))]
				} else {
					l[i] = int16(rng.Intn(65536) - 32768)
				}
			}
			for i := range h {
				if iter < 25 {
					h[i] = extremes[rng.Intn(len(extremes))]
				} else {
					h[i] = int16(rng.Intn(65536) - 32768)
				}
			}
			clear(got)
			clear(want)
			idwtVerticalExMidSIMD(&l[0], &h[0], &got[0], lvl.nH, lvl.step, vecCols)
			for x := 0; x < vecCols; x++ {
				want[x] = clamp16(int(l[x]) - int(h[x]))
			}
			for j := 0; j < lvl.nH-1; j++ {
				for x := 0; x < vecCols; x++ {
					hp := int(h[j*lvl.step+x])
					x2 := clamp16(int(l[(j+1)*lvl.step+x]) - (hp+int(h[(j+1)*lvl.step+x]))/2)
					want[(2*j+1)*lvl.step+x] = clamp16((int(want[(2*j)*lvl.step+x])+int(x2))/2 + 2*hp)
					want[(2*j+2)*lvl.step+x] = x2
				}
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("idwtVerticalExMidSIMD step=%d iter=%d idx=%d: got %d want %d", lvl.step, iter, i, got[i], want[i])
				}
			}
		}
	}

	// 3. extractSignsSIMD across ALL 65536 possible int16 values.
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
	extractSignsSIMD(&all16[0], &gotSign[0], len(all16))
	if !bytes.Equal(gotSign, wantSign) {
		t.Fatalf("extractSignsSIMD mismatch")
	}

	// 4. shlInt16SIMD across shifts 0..15 and sizes covering both 4x loop and tail.
	for _, n16 := range []int{1, 2, 3, 4, 5, 17} {
		n := n16 * 16
		src := make([]int16, n)
		for i := range src {
			if i < len(extremes) {
				src[i] = extremes[i]
			} else {
				src[i] = int16(rng.Intn(65536) - 32768)
			}
		}
		for sh := uint64(0); sh <= 15; sh++ {
			got := append([]int16(nil), src...)
			shlInt16SIMD(&got[0], n16, sh)
			for i, v := range src {
				want := int16(uint16(v) << sh)
				if got[i] != want {
					t.Fatalf("shlInt16SIMD n16=%d sh=%d idx=%d: got %d want %d", n16, sh, i, got[i], want)
				}
			}
		}
	}

	// 5. addSaturateInt16SIMD across random + extreme saturation pairs.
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
	addSaturateInt16SIMD(&buf[0], &cur[0], len(buf))
	for i := range buf {
		if buf[i] != wantBuf[i] || cur[i] != wantBuf[i] {
			t.Fatalf("addSaturateInt16SIMD idx=%d: got (%d,%d) want %d", i, buf[i], cur[i], wantBuf[i])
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
