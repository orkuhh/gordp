//go:build (!amd64 && !arm64) || purego

package codec

const useSIMD = false

func yCoCg420RowOpaqueSIMD(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int) {}
func yCoCg420Row2OpaqueSIMD(yRow0, yRow1, coRow, cgRow, out0, out1 *byte, n16 int, shift8 uint64, swapRB int) {
}
func yCoCg444RowOpaqueSIMD(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int) {}
func planarRGBRowOpaqueSIMD(rRow, gRow, bRow, out *byte, n16 int)                             {}
func yCoCg420RowAlphaSIMD(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64)        {}
func yCoCg420Row2AlphaSIMD(yRow0, yRow1, coRow, cgRow, aRow0, aRow1, out0, out1 *byte, n16 int, shift8 uint64) {
}
func yCoCg444RowAlphaSIMD(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64) {}
func planarRGBARowSIMD(rRow, gRow, bRow, aRow, out *byte, n16 int)                     {}
func bgra32ToRGBASIMD(src, dst *byte, n8 int)                                          {}
func bgr24ToRGBASIMD(src, dst *byte, n4 int)                                           {}
func rgb565ToRGBASIMD(src, dst *byte, n16 int)                                         {}
func rgb555ToRGBASIMD(src, dst *byte, n16 int)                                         {}
func planarDecodeDeltaRowsSIMD(src *byte, srcLen int, dst *byte, w, rows int, ctrlLUT, zzLUT *byte) int {
	return -1
}
