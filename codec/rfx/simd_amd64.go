//go:build amd64 && !purego

package rfx

import "golang.org/x/sys/cpu"

var useSIMD = cpu.X86.HasAVX2

// Preconditions:
//   - yCbCrToRGBAAVX2: y, cb, cr hold at least TilePixels int16 values; out holds at least TileRGBASize bytes.
//   - shlInt16AVX2: n is a positive multiple of 64 (returns immediately if n < 64).
//   - idwtVerticalAVX2: sw is positive (returns immediately if sw <= 0) and a multiple of 8; buffers hold the level slices.
//   - idwtHorizRowsAVX2: sw is one of 8, 16, or 32 (returns immediately otherwise); buffers hold the level slices.

//go:noescape
func yCbCrToRGBAAVX2(y, cb, cr *int16, out *byte)

//go:noescape
func shlInt16AVX2(buf *int16, n int, shift uint64)

//go:noescape
func idwtVerticalAVX2(lDst, hDst, out *int16, sw int)

//go:noescape
func idwtHorizRowsAVX2(low, high, dst *int16, sw int)

func yCbCrToRGBASIMD(y, cb, cr *int16, out *byte) {
	yCbCrToRGBAAVX2(y, cb, cr, out)
}

func shlInt16SIMD(buf *int16, n int, shift uint64) {
	shlInt16AVX2(buf, n, shift)
}

func idwtVerticalSIMD(lDst, hDst, out *int16, sw int) {
	idwtVerticalAVX2(lDst, hDst, out, sw)
}

func idwtHorizRowsSIMD(low, high, dst *int16, sw int) {
	idwtHorizRowsAVX2(low, high, dst, sw)
}
