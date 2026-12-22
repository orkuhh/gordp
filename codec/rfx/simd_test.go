package rfx

import (
	"bytes"
	"math/rand"
	"slices"
	"sync"
	"testing"
)

func TestYCbCrSIMDMatchesScalar(t *testing.T) {
	if !useSIMD {
		t.Skip("SIMD not available")
	}
	rng := rand.New(rand.NewSource(401))
	extremes := []int16{-32768, -32767, -16384, -4096, -1, 0, 1, 4095, 4096, 16384, 32766, 32767}
	var y, cb, cr [TilePixels]int16
	got := make([]byte, TileRGBASize)
	want := make([]byte, TileRGBASize)

	for iter := range 200 {
		for i := range TilePixels {
			if iter < 40 {
				y[i] = extremes[rng.Intn(len(extremes))]
				cb[i] = extremes[rng.Intn(len(extremes))]
				cr[i] = extremes[rng.Intn(len(extremes))]
			} else if iter < 120 {
				y[i] = int16(rng.Intn(65536) - 32768)
				cb[i] = int16(rng.Intn(65536) - 32768)
				cr[i] = int16(rng.Intn(65536) - 32768)
			} else {
				y[i] = int16(rng.Intn(12000) - 6000)
				cb[i] = int16(rng.Intn(12000) - 6000)
				cr[i] = int16(rng.Intn(12000) - 6000)
			}
		}
		yCbCrToRGBASIMD(&y[0], &cb[0], &cr[0], &got[0])
		yCbCrToRGBAGo(y[:], cb[:], cr[:], want)
		if !bytes.Equal(got, want) {
			for i := range TilePixels {
				if !bytes.Equal(got[i*4:i*4+4], want[i*4:i*4+4]) {
					t.Fatalf("iter=%d px=%d (y=%d cb=%d cr=%d): got %v want %v",
						iter, i, y[i], cb[i], cr[i], got[i*4:i*4+4], want[i*4:i*4+4])
				}
			}
		}
	}
}

func TestSHLInt16SIMDMatchesScalar(t *testing.T) {
	if !useSIMD {
		t.Skip("SIMD not available")
	}
	rng := rand.New(rand.NewSource(402))
	extremes := []int16{-32768, -32767, -16384, -1, 0, 1, 16384, 32766, 32767}

	// Guard check: n < 64 must return immediately without modifying buf.
	small := make([]int16, 63)
	for i := range small {
		small[i] = int16(i + 1)
	}
	smallWant := slices.Clone(small)
	shlInt16SIMD(&small[0], 0, 3)
	shlInt16SIMD(&small[0], -64, 3)
	shlInt16SIMD(&small[0], 63, 3)
	if !slices.Equal(small, smallWant) {
		t.Fatalf("shlInt16SIMD modified buffer for n < 64")
	}

	for _, n := range []int{64, 256, 1024} {
		got := make([]int16, n)
		want := make([]int16, n)
		for sh := uint64(0); sh <= 16; sh++ {
			for i := range got {
				v := int16(rng.Intn(65536) - 32768)
				if i < len(extremes) {
					v = extremes[i]
				}
				got[i] = v
				want[i] = v << sh
			}
			shlInt16SIMD(&got[0], n, sh)
			if !slices.Equal(got, want) {
				for i := range got {
					if got[i] != want[i] {
						t.Fatalf("n=%d sh=%d idx=%d: got %d want %d", n, sh, i, got[i], want[i])
					}
				}
			}
		}
	}
}

func TestIDWTVerticalSIMDMatchesScalar(t *testing.T) {
	if !useSIMD {
		t.Skip("SIMD not available")
	}
	rng := rand.New(rand.NewSource(403))
	extremes := []int16{-32768, -32767, -16384, -1, 0, 1, 16384, 32766, 32767}

	// Guard check: invalid sw values must return immediately.
	dummy := make([]int16, 64)
	for i := range dummy {
		dummy[i] = int16(i - 32)
	}
	dummyWant := slices.Clone(dummy)
	for _, bad := range []int{-8, 0, 7, 15, 33} {
		idwtVerticalSIMD(&dummy[0], &dummy[0], &dummy[0], bad)
		if !slices.Equal(dummy, dummyWant) {
			t.Fatalf("idwtVerticalSIMD modified buffer for invalid sw=%d", bad)
		}
	}

	for _, sw := range []int{8, 16, 32} {
		tw := 2 * sw
		lDst := make([]int16, sw*tw)
		hDst := make([]int16, sw*tw)
		got := make([]int16, tw*tw)
		want := make([]int16, tw*tw)

		for iter := range 200 {
			for i := range lDst {
				if iter < 40 {
					lDst[i] = extremes[rng.Intn(len(extremes))]
					hDst[i] = extremes[rng.Intn(len(extremes))]
				} else {
					lDst[i] = int16(rng.Intn(65536) - 32768)
					hDst[i] = int16(rng.Intn(65536) - 32768)
				}
			}
			idwtVerticalSIMD(&lDst[0], &hDst[0], &got[0], sw)
			idwtVerticalGo(lDst, hDst, want, sw)
			if !slices.Equal(got, want) {
				for i := range got {
					if got[i] != want[i] {
						t.Fatalf("sw=%d iter=%d idx=%d: got %d want %d", sw, iter, i, got[i], want[i])
					}
				}
			}
		}
	}
}

func TestIDWTHorizMatchesScalar(t *testing.T) {
	if !useSIMD {
		t.Skip("SIMD not available")
	}
	rng := rand.New(rand.NewSource(404))
	extremes := []int16{-32768, -32767, -16384, -1, 0, 1, 16384, 32766, 32767}

	// Guard check: invalid sw values must return immediately.
	dummy := make([]int16, 64)
	for i := range dummy {
		dummy[i] = int16(i - 32)
	}
	dummyWant := slices.Clone(dummy)
	for _, bad := range []int{-8, 0, 7, 15, 33} {
		idwtHorizRowsSIMD(&dummy[0], &dummy[0], &dummy[0], bad)
		if !slices.Equal(dummy, dummyWant) {
			t.Fatalf("idwtHorizRowsSIMD modified buffer for invalid sw=%d", bad)
		}
	}

	for _, sw := range []int{8, 16, 32} {
		tw := 2 * sw
		low := make([]int16, sw*sw)
		high := make([]int16, sw*sw)
		got := make([]int16, sw*tw)
		want := make([]int16, sw*tw)

		for iter := range 200 {
			for i := range low {
				if iter < 40 {
					low[i] = extremes[rng.Intn(len(extremes))]
					high[i] = extremes[rng.Intn(len(extremes))]
				} else {
					low[i] = int16(rng.Intn(65536) - 32768)
					high[i] = int16(rng.Intn(65536) - 32768)
				}
			}
			idwtHorizRowsSIMD(&low[0], &high[0], &got[0], sw)
			for y := 0; y < sw; y++ {
				idwtRow(low[y*sw:(y+1)*sw], high[y*sw:(y+1)*sw], want[y*tw:(y+1)*tw])
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("sw=%d iter=%d idx=%d: got %d want %d", sw, iter, i, got[i], want[i])
				}
			}
		}
	}
}

func TestRFXPoolConcurrentSafety(t *testing.T) {
	data := tilesetStream(16)
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			ctx := NewContext()
			if _, err := ParseRFXMessage(sampleHeader, ctx); err != nil {
				t.Errorf("g=%d header: %v", id, err)
				return
			}
			for range 20 {
				f, err := ParseRFXMessage(data, ctx)
				if err != nil {
					t.Errorf("g=%d decode: %v", id, err)
					return
				}
				if len(f.Tiles) != 16 {
					t.Errorf("g=%d tiles=%d", id, len(f.Tiles))
					return
				}
			}
		}(g)
	}
	wg.Wait()
}
