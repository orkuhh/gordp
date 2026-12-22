//go:build (!amd64 && !arm64) || purego

package progressive

const useSIMD = false

func idwtVerticalExMidSIMD(l, h, out *int16, nH, step, vecCols int) {}
func idwtHorizExSIMD(low, high, dst *int16, rows, nL, nH int)       {}
func extractSignsSIMD(src *int16, dst *byte, n int)                 {}
func shlInt16SIMD(buf *int16, n16 int, shift uint64)                {}
func addSaturateInt16SIMD(buf, cur *int16, n int)                   {}
