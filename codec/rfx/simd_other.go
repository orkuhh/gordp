//go:build (!amd64 && !arm64) || purego

package rfx

const useSIMD = false

func yCbCrToRGBASIMD(y, cb, cr *int16, out *byte)     {}
func shlInt16SIMD(buf *int16, n int, shift uint64)    {}
func idwtVerticalSIMD(lDst, hDst, out *int16, sw int) {}
func idwtHorizRowsSIMD(low, high, dst *int16, sw int) {}
