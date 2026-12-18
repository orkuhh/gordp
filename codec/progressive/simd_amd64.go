//go:build amd64 && !purego

package progressive

import "golang.org/x/sys/cpu"

var useAVX2 = cpu.X86.HasAVX2

//go:noescape
func idwtVerticalExMidAVX2(l, h, out *int16, nH, step, vecCols int)

//go:noescape
func idwtHorizExAVX2(low, high, dst *int16, rows, nL, nH int)

//go:noescape
func extractSignsAVX2(src *int16, dst *byte, n int)

//go:noescape
func shlInt16AVX2(buf *int16, n16 int, shift uint64)

//go:noescape
func addSaturateInt16AVX2(buf, cur *int16, n int)
