//go:build !amd64 || purego

package progressive

const useAVX2 = false

func idwtVerticalExMidAVX2(l, h, out *int16, nH, step, vecCols int) {}
func idwtHorizExAVX2(low, high, dst *int16, rows, nL, nH int)       {}
func extractSignsAVX2(src *int16, dst *byte, n int)                 {}
func shlInt16AVX2(buf *int16, n16 int, shift uint64)                {}
func addSaturateInt16AVX2(buf, cur *int16, n int)                   {}
