//go:build arm64 && !purego

package codec

// ASIMD (NEON) is mandatory in ARM64.
const useSIMD = true

// All assembly entry points treat non-positive counts as no-ops (or return 0/error
// for planarDecodeDeltaRowsSIMD). Callers must supply suitably sized buffers,
// and yCoCg* callers guarantee 8 <= shift8 <= 15.

//go:noescape
func yCoCg420RowOpaqueSIMD(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int)

//go:noescape
func yCoCg420Row2OpaqueSIMD(yRow0, yRow1, coRow, cgRow, out0, out1 *byte, n16 int, shift8 uint64, swapRB int)

//go:noescape
func yCoCg444RowOpaqueSIMD(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int)

//go:noescape
func planarRGBRowOpaqueSIMD(rRow, gRow, bRow, out *byte, n16 int)

//go:noescape
func yCoCg420RowAlphaSIMD(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64)

//go:noescape
func yCoCg420Row2AlphaSIMD(yRow0, yRow1, coRow, cgRow, aRow0, aRow1, out0, out1 *byte, n16 int, shift8 uint64)

//go:noescape
func yCoCg444RowAlphaSIMD(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64)

//go:noescape
func planarRGBARowSIMD(rRow, gRow, bRow, aRow, out *byte, n16 int)

//go:noescape
func bgra32ToRGBASIMD(src, dst *byte, n8 int)

// Caller guarantees at least 16 readable bytes at src for the final 4-pixel group.
//
//go:noescape
func bgr24ToRGBASIMD(src, dst *byte, n4 int)

//go:noescape
func rgb565ToRGBASIMD(src, dst *byte, n16 int)

//go:noescape
func rgb555ToRGBASIMD(src, dst *byte, n16 int)

//go:noescape
func planarDecodeDeltaRowsSIMD(src *byte, srcLen int, dst *byte, w, rows int, ctrlLUT, zzLUT *byte) int
