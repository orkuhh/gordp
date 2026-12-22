//go:build arm64 && !purego

package rfx

// ASIMD (NEON) is mandatory on arm64.
const useSIMD = true

// Preconditions:
//   - yCbCrToRGBASIMD: y, cb, cr hold at least TilePixels int16 values; out holds at least TileRGBASize bytes.
//   - shlInt16SIMD: n is a positive multiple of 64 (returns immediately if n < 64).
//   - idwtVerticalSIMD: sw is one of 8, 16, or 32 (returns immediately otherwise); buffers hold the level slices.
//   - idwtHorizRowsSIMD: sw is one of 8, 16, or 32 (returns immediately otherwise); buffers hold the level slices.

//go:noescape
func yCbCrToRGBASIMD(y, cb, cr *int16, out *byte)

//go:noescape
func shlInt16SIMD(buf *int16, n int, shift uint64)

//go:noescape
func idwtVerticalSIMD(lDst, hDst, out *int16, sw int)

//go:noescape
func idwtHorizRowsSIMD(low, high, dst *int16, sw int)
