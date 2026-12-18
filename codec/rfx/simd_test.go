package rfx

import (
	"math/rand"
	"sync"
	"testing"
)

func TestIDWTHorizMatchesScalar(t *testing.T) {
	if !useAVX2 {
		t.Skip("AVX2 not available")
	}
	rng := rand.New(rand.NewSource(404))
	extremes := []int16{-32768, -32767, -16384, -1, 0, 1, 16384, 32766, 32767}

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
			idwtHorizRowsAVX2(&low[0], &high[0], &got[0], sw)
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
