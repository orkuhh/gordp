//go:build amd64 && !purego

package codec

import "golang.org/x/sys/cpu"

var useSIMD = cpu.X86.HasAVX2

// All assembly entry points treat non-positive counts as no-ops (or return 0/error
// for planarDecodeDeltaRowsAVX2). Callers must supply non-overlapping, suitably
// sized buffers for the requested element count.

//go:noescape
func yCoCg420RowOpaqueAVX2(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int)

//go:noescape
func yCoCg420Row2OpaqueAVX2(yRow0, yRow1, coRow, cgRow, out0, out1 *byte, n16 int, shift8 uint64, swapRB int)

//go:noescape
func yCoCg444RowOpaqueAVX2(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int)

//go:noescape
func planarRGBRowOpaqueAVX2(rRow, gRow, bRow, out *byte, n16 int)

//go:noescape
func yCoCg420RowAlphaAVX2(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64)

//go:noescape
func yCoCg420Row2AlphaAVX2(yRow0, yRow1, coRow, cgRow, aRow0, aRow1, out0, out1 *byte, n16 int, shift8 uint64)

//go:noescape
func yCoCg444RowAlphaAVX2(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64)

//go:noescape
func planarRGBARowAVX2(rRow, gRow, bRow, aRow, out *byte, n16 int)

//go:noescape
func bgra32ToRGBAAVX2(src, dst *byte, n8 int)

// Caller guarantees at least 16 readable bytes at src for the final 4-pixel group.
//
//go:noescape
func bgr24ToRGBAAVX2(src, dst *byte, n4 int)

//go:noescape
func rgb565ToRGBAAVX2(src, dst *byte, n16 int)

//go:noescape
func rgb555ToRGBAAVX2(src, dst *byte, n16 int)

//go:noescape
func planarDecodeDeltaRowsAVX2(src *byte, srcLen int, dst *byte, w, rows int, ctrlLUT, zzLUT *byte) int

func yCoCg420RowOpaqueSIMD(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int) {
	yCoCg420RowOpaqueAVX2(yRow, coRow, cgRow, out, n16, shift8, swapRB)
}

func yCoCg420Row2OpaqueSIMD(yRow0, yRow1, coRow, cgRow, out0, out1 *byte, n16 int, shift8 uint64, swapRB int) {
	yCoCg420Row2OpaqueAVX2(yRow0, yRow1, coRow, cgRow, out0, out1, n16, shift8, swapRB)
}

func yCoCg444RowOpaqueSIMD(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int) {
	yCoCg444RowOpaqueAVX2(yRow, coRow, cgRow, out, n16, shift8, swapRB)
}

func planarRGBRowOpaqueSIMD(rRow, gRow, bRow, out *byte, n16 int) {
	planarRGBRowOpaqueAVX2(rRow, gRow, bRow, out, n16)
}

func yCoCg420RowAlphaSIMD(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64) {
	yCoCg420RowAlphaAVX2(yRow, coRow, cgRow, aRow, out, n16, shift8)
}

func yCoCg420Row2AlphaSIMD(yRow0, yRow1, coRow, cgRow, aRow0, aRow1, out0, out1 *byte, n16 int, shift8 uint64) {
	yCoCg420Row2AlphaAVX2(yRow0, yRow1, coRow, cgRow, aRow0, aRow1, out0, out1, n16, shift8)
}

func yCoCg444RowAlphaSIMD(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64) {
	yCoCg444RowAlphaAVX2(yRow, coRow, cgRow, aRow, out, n16, shift8)
}

func planarRGBARowSIMD(rRow, gRow, bRow, aRow, out *byte, n16 int) {
	planarRGBARowAVX2(rRow, gRow, bRow, aRow, out, n16)
}

func bgra32ToRGBASIMD(src, dst *byte, n8 int) {
	bgra32ToRGBAAVX2(src, dst, n8)
}

func bgr24ToRGBASIMD(src, dst *byte, n4 int) {
	bgr24ToRGBAAVX2(src, dst, n4)
}

func rgb565ToRGBASIMD(src, dst *byte, n16 int) {
	rgb565ToRGBAAVX2(src, dst, n16)
}

func rgb555ToRGBASIMD(src, dst *byte, n16 int) {
	rgb555ToRGBAAVX2(src, dst, n16)
}

func planarDecodeDeltaRowsSIMD(src *byte, srcLen int, dst *byte, w, rows int, ctrlLUT, zzLUT *byte) int {
	return planarDecodeDeltaRowsAVX2(src, srcLen, dst, w, rows, ctrlLUT, zzLUT)
}
