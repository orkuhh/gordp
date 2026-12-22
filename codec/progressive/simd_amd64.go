//go:build amd64 && !purego

package progressive

import "golang.org/x/sys/cpu"

var useSIMD = cpu.X86.HasAVX2

// Preconditions:
//   - idwtVerticalExMidSIMD: nH > 0 and vecCols is a positive multiple of 16 (no-op if either <= 0).
//   - idwtHorizExSIMD: rows > 0 and (nL, nH) is (9, 8), (17, 16), or (33, 31) (no-op if rows <= 0 or nH not in {8, 16, 31}).
//   - extractSignsSIMD: n is a positive multiple of 32 (no-op if n < 32).
//   - shlInt16SIMD: n16 > 0 (no-op if n16 <= 0).
//   - addSaturateInt16SIMD: n is a positive multiple of 64 (no-op if n < 64).

//go:noescape
func idwtVerticalExMidSIMD(l, h, out *int16, nH, step, vecCols int)

//go:noescape
func idwtHorizExSIMD(low, high, dst *int16, rows, nL, nH int)

//go:noescape
func extractSignsSIMD(src *int16, dst *byte, n int)

//go:noescape
func shlInt16SIMD(buf *int16, n16 int, shift uint64)

//go:noescape
func addSaturateInt16SIMD(buf, cur *int16, n int)
