package rfx

import (
	"bytes"
	"math/rand"
	"testing"
)

// yCbCrToRGBARef is the conversion ycbcr.go replaced.
func yCbCrToRGBARef(y, cb, cr []int16, out []byte) {
	y, cb, cr = y[:TilePixels], cb[:TilePixels], cr[:TilePixels]
	out = out[:TileRGBASize]
	const half = 1 << 20
	for i := range y {
		Y := int32(uint32(int32(y[i])+4096) << 16)
		Cb, Cr := int32(cb[i]), int32(cr[i])
		o := out[i*4 : i*4+4 : i*4+4]
		o[0] = clamp8((Y + Cr*91916 + half) >> 21)
		o[1] = clamp8((Y - Cb*22527 - Cr*46819 + half) >> 21)
		o[2] = clamp8((Y + Cb*115992 + half) >> 21)
		o[3] = 255
	}
}

// TestYCbCrMatchesReference checks yCbCrToRGBA against the conversion it
// replaced, on random components.
func TestYCbCrMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	var c [3][TilePixels]int16
	a, b := make([]byte, TileRGBASize), make([]byte, TileRGBASize)
	for it := 0; it < 200; it++ {
		for k := range c {
			for j := range c[k] {
				c[k][j] = int16(rng.Intn(65536) - 32768)
				if it%2 == 0 {
					c[k][j] >>= 3
				}
			}
		}
		yCbCrToRGBARef(c[0][:], c[1][:], c[2][:], a)
		yCbCrToRGBA(c[0][:], c[1][:], c[2][:], b)
		if !bytes.Equal(a, b) {
			t.Fatal("mismatch")
		}
	}
}

func clamp8(v int32) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}
