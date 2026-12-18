//go:build !amd64 || purego

package codec

const useAVX2 = false

func yCoCg420RowOpaqueAVX2(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int) {}
func yCoCg420Row2OpaqueAVX2(yRow0, yRow1, coRow, cgRow, out0, out1 *byte, n16 int, shift8 uint64, swapRB int) {
}
func yCoCg444RowOpaqueAVX2(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int) {}
func planarRGBRowOpaqueAVX2(rRow, gRow, bRow, out *byte, n16 int)                             {}
func bgra32ToRGBAAVX2(src, dst *byte, n8 int)                                                 {}
func bgr24ToRGBAAVX2(src, dst *byte, n4 int)                                                  {}
func rgb565ToRGBAAVX2(src, dst *byte, n16 int)                                                {}
func rgb555ToRGBAAVX2(src, dst *byte, n16 int)                                                {}
func planarDecodeDeltaRowsAVX2(src *byte, srcLen int, dst *byte, w, rows int, ctrlLUT, zzLUT *byte) int {
	return -1
}
