//go:build !amd64 || purego

package rfx

const useAVX2 = false

func yCbCrToRGBAAVX2(y, cb, cr *int16, out *byte)      {}
func shlInt16AVX2(buf *int16, n int, shift uint64)     {}
func idwtVerticalAVX2(lDst, hDst, out *int16, sw int)  {}
func idwtHorizRowsAVX2(low, high, dst *int16, sw int)  {}
