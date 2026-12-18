//go:build amd64 && !purego

package rfx

import "golang.org/x/sys/cpu"

var useAVX2 = cpu.X86.HasAVX2

//go:noescape
func yCbCrToRGBAAVX2(y, cb, cr *int16, out *byte)

//go:noescape
func shlInt16AVX2(buf *int16, n int, shift uint64)

//go:noescape
func idwtVerticalAVX2(lDst, hDst, out *int16, sw int)

//go:noescape
func idwtHorizRowsAVX2(low, high, dst *int16, sw int)
