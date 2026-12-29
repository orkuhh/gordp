//go:build arm64 && !purego

#include "textflag.h"

// Shuffle mask to convert 4x BGRA32 (16 bytes) -> 4x RGBA32 per 128-bit lane.
// Lane bytes: [2,1,0,3, 6,5,4,7, 10,9,8,11, 14,13,12,15]
DATA ·shufBGRA+0(SB)/8, $0x0704050603000102
DATA ·shufBGRA+8(SB)/8, $0x0F0C0D0E0B08090A
GLOBL ·shufBGRA(SB), RODATA|NOPTR, $16

// Alpha mask 0xFF000000 repeated 4 times.
DATA ·maskAlpha32+0(SB)/4, $0xFF000000
DATA ·maskAlpha32+4(SB)/4, $0xFF000000
DATA ·maskAlpha32+8(SB)/4, $0xFF000000
DATA ·maskAlpha32+12(SB)/4, $0xFF000000
GLOBL ·maskAlpha32(SB), RODATA|NOPTR, $16

// func yCoCg420RowOpaqueSIMD(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int)
// Converts n16*16 pixels of 2:1 horizontally subsampled YCoCg -> RGBA (A=255).
// shift8 = 8 + (colorLoss - 1). When swapRB != 0, R and B are swapped (Planar NA mode).
TEXT ·yCoCg420RowOpaqueSIMD(SB), NOSPLIT, $0-56
	MOVD yRow+0(FP), R0
	MOVD coRow+8(FP), R1
	MOVD cgRow+16(FP), R2
	MOVD out+24(FP), R3
	MOVD n16+32(FP), R4
	CMP  $0, R4
	BLE  done420
	MOVD shift8+40(FP), R5
	SUB  $8, R5, R5
	MOVD swapRB+48(FP), R6

	VDUP  R5, V28.B8
	VMOVI $0xFF, V27.B16

	CBNZ R6, loop420Swap

loop420Normal:
	VLD1.P 16(R0), [V0.B16]
	VLD1.P 8(R1), [V1.B8]
	VLD1.P 8(R2), [V2.B8]

	VUSHL   V28.B8, V1.B8, V1.B8
	VUSHL   V28.B8, V2.B8, V2.B8
	VZIP1   V1.B16, V1.B16, V1.B16
	VZIP1   V2.B16, V2.B16, V2.B16
	VSSHLL  $0, V1.B8, V6.H8
	VSSHLL2 $0, V1.B16, V7.H8
	VSSHLL  $0, V2.B8, V8.H8
	VSSHLL2 $0, V2.B16, V9.H8
	VUSHLL  $0, V0.B8, V4.H8
	VUSHLL2 $0, V0.B16, V5.H8

	VADD V8.H8, V4.H8, V16.H8   // G_lo = Y_lo + Cg_lo
	VSUB V8.H8, V4.H8, V17.H8   // t_lo = Y_lo - Cg_lo
	VADD V6.H8, V17.H8, V18.H8  // R_lo = t_lo + Co_lo
	VSUB V6.H8, V17.H8, V19.H8  // B_lo = t_lo - Co_lo

	VADD V9.H8, V5.H8, V20.H8   // G_hi
	VSUB V9.H8, V5.H8, V21.H8   // t_hi
	VADD V7.H8, V21.H8, V22.H8  // R_hi
	VSUB V7.H8, V21.H8, V23.H8  // B_hi

	VSQXTUN  V18.H8, V24.B8
	VSQXTUN2 V22.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V19.H8, V26.B8
	VSQXTUN2 V23.H8, V26.B16

	VST4.P [V24.B16, V25.B16, V26.B16, V27.B16], 64(R3)
	SUBS   $1, R4, R4
	BNE    loop420Normal
	RET

loop420Swap:
	VLD1.P 16(R0), [V0.B16]
	VLD1.P 8(R1), [V1.B8]
	VLD1.P 8(R2), [V2.B8]

	VUSHL   V28.B8, V1.B8, V1.B8
	VUSHL   V28.B8, V2.B8, V2.B8
	VZIP1   V1.B16, V1.B16, V1.B16
	VZIP1   V2.B16, V2.B16, V2.B16
	VSSHLL  $0, V1.B8, V6.H8
	VSSHLL2 $0, V1.B16, V7.H8
	VSSHLL  $0, V2.B8, V8.H8
	VSSHLL2 $0, V2.B16, V9.H8
	VUSHLL  $0, V0.B8, V4.H8
	VUSHLL2 $0, V0.B16, V5.H8

	VADD V8.H8, V4.H8, V16.H8
	VSUB V8.H8, V4.H8, V17.H8
	VADD V6.H8, V17.H8, V18.H8
	VSUB V6.H8, V17.H8, V19.H8

	VADD V9.H8, V5.H8, V20.H8
	VSUB V9.H8, V5.H8, V21.H8
	VADD V7.H8, V21.H8, V22.H8
	VSUB V7.H8, V21.H8, V23.H8

	VSQXTUN  V19.H8, V24.B8     // B -> ch0 (swapped)
	VSQXTUN2 V23.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V18.H8, V26.B8     // R -> ch2 (swapped)
	VSQXTUN2 V22.H8, V26.B16

	VST4.P [V24.B16, V25.B16, V26.B16, V27.B16], 64(R3)
	SUBS   $1, R4, R4
	BNE    loop420Swap
done420:
	RET

// func yCoCg420Row2OpaqueSIMD(yRow0, yRow1, coRow, cgRow, out0, out1 *byte, n16 int, shift8 uint64, swapRB int)
// Converts TWO rows sharing the same 2x2 subsampled Co/Cg chroma row.
TEXT ·yCoCg420Row2OpaqueSIMD(SB), NOSPLIT, $0-72
	MOVD yRow0+0(FP), R0
	MOVD yRow1+8(FP), R1
	MOVD coRow+16(FP), R2
	MOVD cgRow+24(FP), R3
	MOVD out0+32(FP), R4
	MOVD out1+40(FP), R5
	MOVD n16+48(FP), R6
	CMP  $0, R6
	BLE  done420_2
	MOVD shift8+56(FP), R7
	SUB  $8, R7, R7
	MOVD swapRB+64(FP), R8

	VDUP  R7, V28.B8
	VMOVI $0xFF, V27.B16

	CBNZ R8, loop420_2Swap

loop420_2Normal:
	VLD1.P  8(R2), [V1.B8]
	VLD1.P  8(R3), [V2.B8]
	VUSHL   V28.B8, V1.B8, V1.B8
	VUSHL   V28.B8, V2.B8, V2.B8
	VZIP1   V1.B16, V1.B16, V1.B16
	VZIP1   V2.B16, V2.B16, V2.B16
	VSSHLL  $0, V1.B8, V6.H8
	VSSHLL2 $0, V1.B16, V7.H8
	VSSHLL  $0, V2.B8, V8.H8
	VSSHLL2 $0, V2.B16, V9.H8

	// Row 0
	VLD1.P   16(R0), [V0.B16]
	VUSHLL   $0, V0.B8, V4.H8
	VUSHLL2  $0, V0.B16, V5.H8
	VADD     V8.H8, V4.H8, V16.H8
	VSUB     V8.H8, V4.H8, V17.H8
	VADD     V6.H8, V17.H8, V18.H8
	VSUB     V6.H8, V17.H8, V19.H8
	VADD     V9.H8, V5.H8, V20.H8
	VSUB     V9.H8, V5.H8, V21.H8
	VADD     V7.H8, V21.H8, V22.H8
	VSUB     V7.H8, V21.H8, V23.H8
	VSQXTUN  V18.H8, V24.B8
	VSQXTUN2 V22.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V19.H8, V26.B8
	VSQXTUN2 V23.H8, V26.B16
	VST4.P   [V24.B16, V25.B16, V26.B16, V27.B16], 64(R4)

	// Row 1 (reusing V6..V9)
	VLD1.P   16(R1), [V0.B16]
	VUSHLL   $0, V0.B8, V4.H8
	VUSHLL2  $0, V0.B16, V5.H8
	VADD     V8.H8, V4.H8, V16.H8
	VSUB     V8.H8, V4.H8, V17.H8
	VADD     V6.H8, V17.H8, V18.H8
	VSUB     V6.H8, V17.H8, V19.H8
	VADD     V9.H8, V5.H8, V20.H8
	VSUB     V9.H8, V5.H8, V21.H8
	VADD     V7.H8, V21.H8, V22.H8
	VSUB     V7.H8, V21.H8, V23.H8
	VSQXTUN  V18.H8, V24.B8
	VSQXTUN2 V22.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V19.H8, V26.B8
	VSQXTUN2 V23.H8, V26.B16
	VST4.P   [V24.B16, V25.B16, V26.B16, V27.B16], 64(R5)

	SUBS $1, R6, R6
	BNE  loop420_2Normal
	RET

loop420_2Swap:
	VLD1.P  8(R2), [V1.B8]
	VLD1.P  8(R3), [V2.B8]
	VUSHL   V28.B8, V1.B8, V1.B8
	VUSHL   V28.B8, V2.B8, V2.B8
	VZIP1   V1.B16, V1.B16, V1.B16
	VZIP1   V2.B16, V2.B16, V2.B16
	VSSHLL  $0, V1.B8, V6.H8
	VSSHLL2 $0, V1.B16, V7.H8
	VSSHLL  $0, V2.B8, V8.H8
	VSSHLL2 $0, V2.B16, V9.H8

	// Row 0
	VLD1.P   16(R0), [V0.B16]
	VUSHLL   $0, V0.B8, V4.H8
	VUSHLL2  $0, V0.B16, V5.H8
	VADD     V8.H8, V4.H8, V16.H8
	VSUB     V8.H8, V4.H8, V17.H8
	VADD     V6.H8, V17.H8, V18.H8
	VSUB     V6.H8, V17.H8, V19.H8
	VADD     V9.H8, V5.H8, V20.H8
	VSUB     V9.H8, V5.H8, V21.H8
	VADD     V7.H8, V21.H8, V22.H8
	VSUB     V7.H8, V21.H8, V23.H8
	VSQXTUN  V19.H8, V24.B8
	VSQXTUN2 V23.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V18.H8, V26.B8
	VSQXTUN2 V22.H8, V26.B16
	VST4.P   [V24.B16, V25.B16, V26.B16, V27.B16], 64(R4)

	// Row 1
	VLD1.P   16(R1), [V0.B16]
	VUSHLL   $0, V0.B8, V4.H8
	VUSHLL2  $0, V0.B16, V5.H8
	VADD     V8.H8, V4.H8, V16.H8
	VSUB     V8.H8, V4.H8, V17.H8
	VADD     V6.H8, V17.H8, V18.H8
	VSUB     V6.H8, V17.H8, V19.H8
	VADD     V9.H8, V5.H8, V20.H8
	VSUB     V9.H8, V5.H8, V21.H8
	VADD     V7.H8, V21.H8, V22.H8
	VSUB     V7.H8, V21.H8, V23.H8
	VSQXTUN  V19.H8, V24.B8
	VSQXTUN2 V23.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V18.H8, V26.B8
	VSQXTUN2 V22.H8, V26.B16
	VST4.P   [V24.B16, V25.B16, V26.B16, V27.B16], 64(R5)

	SUBS $1, R6, R6
	BNE  loop420_2Swap
done420_2:
	RET

// func yCoCg444RowOpaqueSIMD(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int)
// Converts n16*16 pixels of 4:4:4 YCoCg -> RGBA (A=255).
TEXT ·yCoCg444RowOpaqueSIMD(SB), NOSPLIT, $0-56
	MOVD yRow+0(FP), R0
	MOVD coRow+8(FP), R1
	MOVD cgRow+16(FP), R2
	MOVD out+24(FP), R3
	MOVD n16+32(FP), R4
	CMP  $0, R4
	BLE  done444
	MOVD shift8+40(FP), R5
	SUB  $8, R5, R5
	MOVD swapRB+48(FP), R6

	VDUP  R5, V28.B16
	VMOVI $0xFF, V27.B16

	CBNZ R6, loop444Swap

loop444Normal:
	VLD1.P 16(R0), [V0.B16]
	VLD1.P 16(R1), [V1.B16]
	VLD1.P 16(R2), [V2.B16]

	VUSHL   V28.B16, V1.B16, V1.B16
	VUSHL   V28.B16, V2.B16, V2.B16
	VUSHLL  $0, V0.B8, V4.H8
	VUSHLL2 $0, V0.B16, V5.H8
	VSSHLL  $0, V1.B8, V6.H8
	VSSHLL2 $0, V1.B16, V7.H8
	VSSHLL  $0, V2.B8, V8.H8
	VSSHLL2 $0, V2.B16, V9.H8

	VADD V8.H8, V4.H8, V16.H8
	VSUB V8.H8, V4.H8, V17.H8
	VADD V6.H8, V17.H8, V18.H8
	VSUB V6.H8, V17.H8, V19.H8

	VADD V9.H8, V5.H8, V20.H8
	VSUB V9.H8, V5.H8, V21.H8
	VADD V7.H8, V21.H8, V22.H8
	VSUB V7.H8, V21.H8, V23.H8

	VSQXTUN  V18.H8, V24.B8
	VSQXTUN2 V22.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V19.H8, V26.B8
	VSQXTUN2 V23.H8, V26.B16

	VST4.P [V24.B16, V25.B16, V26.B16, V27.B16], 64(R3)
	SUBS   $1, R4, R4
	BNE    loop444Normal
	RET

loop444Swap:
	VLD1.P 16(R0), [V0.B16]
	VLD1.P 16(R1), [V1.B16]
	VLD1.P 16(R2), [V2.B16]

	VUSHL   V28.B16, V1.B16, V1.B16
	VUSHL   V28.B16, V2.B16, V2.B16
	VUSHLL  $0, V0.B8, V4.H8
	VUSHLL2 $0, V0.B16, V5.H8
	VSSHLL  $0, V1.B8, V6.H8
	VSSHLL2 $0, V1.B16, V7.H8
	VSSHLL  $0, V2.B8, V8.H8
	VSSHLL2 $0, V2.B16, V9.H8

	VADD V8.H8, V4.H8, V16.H8
	VSUB V8.H8, V4.H8, V17.H8
	VADD V6.H8, V17.H8, V18.H8
	VSUB V6.H8, V17.H8, V19.H8

	VADD V9.H8, V5.H8, V20.H8
	VSUB V9.H8, V5.H8, V21.H8
	VADD V7.H8, V21.H8, V22.H8
	VSUB V7.H8, V21.H8, V23.H8

	VSQXTUN  V19.H8, V24.B8
	VSQXTUN2 V23.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V18.H8, V26.B8
	VSQXTUN2 V22.H8, V26.B16

	VST4.P [V24.B16, V25.B16, V26.B16, V27.B16], 64(R3)
	SUBS   $1, R4, R4
	BNE    loop444Swap
done444:
	RET

// func planarRGBRowOpaqueSIMD(rRow, gRow, bRow, out *byte, n16 int)
// Packs n16*16 planar R, G, B bytes into interleaved RGBA (A=255).
TEXT ·planarRGBRowOpaqueSIMD(SB), NOSPLIT, $0-40
	MOVD rRow+0(FP), R0
	MOVD gRow+8(FP), R1
	MOVD bRow+16(FP), R2
	MOVD out+24(FP), R3
	MOVD n16+32(FP), R4
	CMP  $0, R4
	BLE  doneRGB

	VMOVI $0xFF, V27.B16

loopRGB:
	VLD1.P 16(R0), [V24.B16]
	VLD1.P 16(R1), [V25.B16]
	VLD1.P 16(R2), [V26.B16]
	VST4.P [V24.B16, V25.B16, V26.B16, V27.B16], 64(R3)
	SUBS   $1, R4, R4
	BNE    loopRGB
doneRGB:
	RET

// func yCoCg420RowAlphaSIMD(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64)
// Converts n16*16 pixels of 2:1 horizontally subsampled YCoCg + alpha -> RGBA.
// shift8 = 8 + (colorLoss - 1). R = clamp(Y+Co-Cg), G = clamp(Y+Cg),
// B = clamp(Y-Co-Cg); A is copied from aRow.
TEXT ·yCoCg420RowAlphaSIMD(SB), NOSPLIT, $0-56
	MOVD yRow+0(FP), R0
	MOVD coRow+8(FP), R1
	MOVD cgRow+16(FP), R2
	MOVD aRow+24(FP), R3
	MOVD out+32(FP), R4
	MOVD n16+40(FP), R5
	CMP  $0, R5
	BLE  done420A
	MOVD shift8+48(FP), R6
	SUB  $8, R6, R6
	VDUP R6, V28.B8

loop420A:
	VLD1.P 16(R0), [V0.B16]
	VLD1.P 8(R1), [V1.B8]
	VLD1.P 8(R2), [V2.B8]
	VLD1.P 16(R3), [V27.B16]

	VUSHL   V28.B8, V1.B8, V1.B8
	VUSHL   V28.B8, V2.B8, V2.B8
	VZIP1   V1.B16, V1.B16, V1.B16
	VZIP1   V2.B16, V2.B16, V2.B16
	VSSHLL  $0, V1.B8, V6.H8
	VSSHLL2 $0, V1.B16, V7.H8
	VSSHLL  $0, V2.B8, V8.H8
	VSSHLL2 $0, V2.B16, V9.H8
	VUSHLL  $0, V0.B8, V4.H8
	VUSHLL2 $0, V0.B16, V5.H8

	VADD V8.H8, V4.H8, V16.H8   // G_lo = Y_lo + Cg_lo
	VSUB V8.H8, V4.H8, V17.H8   // t_lo = Y_lo - Cg_lo
	VADD V6.H8, V17.H8, V18.H8  // R_lo = t_lo + Co_lo
	VSUB V6.H8, V17.H8, V19.H8  // B_lo = t_lo - Co_lo

	VADD V9.H8, V5.H8, V20.H8   // G_hi
	VSUB V9.H8, V5.H8, V21.H8   // t_hi
	VADD V7.H8, V21.H8, V22.H8  // R_hi
	VSUB V7.H8, V21.H8, V23.H8  // B_hi

	VSQXTUN  V18.H8, V24.B8
	VSQXTUN2 V22.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V19.H8, V26.B8
	VSQXTUN2 V23.H8, V26.B16

	VST4.P [V24.B16, V25.B16, V26.B16, V27.B16], 64(R4)
	SUBS   $1, R5, R5
	BNE    loop420A
done420A:
	RET

// func yCoCg420Row2AlphaSIMD(yRow0, yRow1, coRow, cgRow, aRow0, aRow1, out0, out1 *byte, n16 int, shift8 uint64)
// Converts TWO rows sharing the same 2x2 subsampled Co/Cg chroma row, with alpha.
TEXT ·yCoCg420Row2AlphaSIMD(SB), NOSPLIT, $0-80
	MOVD yRow0+0(FP), R0
	MOVD yRow1+8(FP), R1
	MOVD coRow+16(FP), R2
	MOVD cgRow+24(FP), R3
	MOVD aRow0+32(FP), R4
	MOVD aRow1+40(FP), R5
	MOVD out0+48(FP), R6
	MOVD out1+56(FP), R7
	MOVD n16+64(FP), R8
	CMP  $0, R8
	BLE  done420_2A
	MOVD shift8+72(FP), R9
	SUB  $8, R9, R9
	VDUP R9, V28.B8

loop420_2A:
	VLD1.P  8(R2), [V1.B8]
	VLD1.P  8(R3), [V2.B8]
	VUSHL   V28.B8, V1.B8, V1.B8
	VUSHL   V28.B8, V2.B8, V2.B8
	VZIP1   V1.B16, V1.B16, V1.B16
	VZIP1   V2.B16, V2.B16, V2.B16
	VSSHLL  $0, V1.B8, V6.H8
	VSSHLL2 $0, V1.B16, V7.H8
	VSSHLL  $0, V2.B8, V8.H8
	VSSHLL2 $0, V2.B16, V9.H8

	// Row 0
	VLD1.P   16(R0), [V0.B16]
	VLD1.P   16(R4), [V27.B16]
	VUSHLL   $0, V0.B8, V4.H8
	VUSHLL2  $0, V0.B16, V5.H8
	VADD     V8.H8, V4.H8, V16.H8
	VSUB     V8.H8, V4.H8, V17.H8
	VADD     V6.H8, V17.H8, V18.H8
	VSUB     V6.H8, V17.H8, V19.H8
	VADD     V9.H8, V5.H8, V20.H8
	VSUB     V9.H8, V5.H8, V21.H8
	VADD     V7.H8, V21.H8, V22.H8
	VSUB     V7.H8, V21.H8, V23.H8
	VSQXTUN  V18.H8, V24.B8
	VSQXTUN2 V22.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V19.H8, V26.B8
	VSQXTUN2 V23.H8, V26.B16
	VST4.P   [V24.B16, V25.B16, V26.B16, V27.B16], 64(R6)

	// Row 1 (reusing V6..V9)
	VLD1.P   16(R1), [V0.B16]
	VLD1.P   16(R5), [V27.B16]
	VUSHLL   $0, V0.B8, V4.H8
	VUSHLL2  $0, V0.B16, V5.H8
	VADD     V8.H8, V4.H8, V16.H8
	VSUB     V8.H8, V4.H8, V17.H8
	VADD     V6.H8, V17.H8, V18.H8
	VSUB     V6.H8, V17.H8, V19.H8
	VADD     V9.H8, V5.H8, V20.H8
	VSUB     V9.H8, V5.H8, V21.H8
	VADD     V7.H8, V21.H8, V22.H8
	VSUB     V7.H8, V21.H8, V23.H8
	VSQXTUN  V18.H8, V24.B8
	VSQXTUN2 V22.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V19.H8, V26.B8
	VSQXTUN2 V23.H8, V26.B16
	VST4.P   [V24.B16, V25.B16, V26.B16, V27.B16], 64(R7)

	SUBS $1, R8, R8
	BNE  loop420_2A
done420_2A:
	RET

// func yCoCg444RowAlphaSIMD(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64)
// Converts n16*16 pixels of 4:4:4 YCoCg + alpha -> RGBA.
TEXT ·yCoCg444RowAlphaSIMD(SB), NOSPLIT, $0-56
	MOVD yRow+0(FP), R0
	MOVD coRow+8(FP), R1
	MOVD cgRow+16(FP), R2
	MOVD aRow+24(FP), R3
	MOVD out+32(FP), R4
	MOVD n16+40(FP), R5
	CMP  $0, R5
	BLE  done444A
	MOVD shift8+48(FP), R6
	SUB  $8, R6, R6
	VDUP R6, V28.B16

loop444A:
	VLD1.P 16(R0), [V0.B16]
	VLD1.P 16(R1), [V1.B16]
	VLD1.P 16(R2), [V2.B16]
	VLD1.P 16(R3), [V27.B16]

	VUSHL   V28.B16, V1.B16, V1.B16
	VUSHL   V28.B16, V2.B16, V2.B16
	VUSHLL  $0, V0.B8, V4.H8
	VUSHLL2 $0, V0.B16, V5.H8
	VSSHLL  $0, V1.B8, V6.H8
	VSSHLL2 $0, V1.B16, V7.H8
	VSSHLL  $0, V2.B8, V8.H8
	VSSHLL2 $0, V2.B16, V9.H8

	VADD V8.H8, V4.H8, V16.H8
	VSUB V8.H8, V4.H8, V17.H8
	VADD V6.H8, V17.H8, V18.H8
	VSUB V6.H8, V17.H8, V19.H8

	VADD V9.H8, V5.H8, V20.H8
	VSUB V9.H8, V5.H8, V21.H8
	VADD V7.H8, V21.H8, V22.H8
	VSUB V7.H8, V21.H8, V23.H8

	VSQXTUN  V18.H8, V24.B8
	VSQXTUN2 V22.H8, V24.B16
	VSQXTUN  V16.H8, V25.B8
	VSQXTUN2 V20.H8, V25.B16
	VSQXTUN  V19.H8, V26.B8
	VSQXTUN2 V23.H8, V26.B16

	VST4.P [V24.B16, V25.B16, V26.B16, V27.B16], 64(R4)
	SUBS   $1, R5, R5
	BNE    loop444A
done444A:
	RET

// func planarRGBARowSIMD(rRow, gRow, bRow, aRow, out *byte, n16 int)
// Packs n16*16 planar R, G, B, A bytes into interleaved RGBA.
TEXT ·planarRGBARowSIMD(SB), NOSPLIT, $0-48
	MOVD rRow+0(FP), R0
	MOVD gRow+8(FP), R1
	MOVD bRow+16(FP), R2
	MOVD aRow+24(FP), R3
	MOVD out+32(FP), R4
	MOVD n16+40(FP), R5
	CMP  $0, R5
	BLE  doneRGBA

loopRGBA:
	VLD1.P 16(R0), [V24.B16]
	VLD1.P 16(R1), [V25.B16]
	VLD1.P 16(R2), [V26.B16]
	VLD1.P 16(R3), [V27.B16]
	VST4.P [V24.B16, V25.B16, V26.B16, V27.B16], 64(R4)
	SUBS   $1, R5, R5
	BNE    loopRGBA
doneRGBA:
	RET

// func bgra32ToRGBASIMD(src, dst *byte, n8 int)
// Swizzles n8*8 BGRA32 pixels (32 bytes/group) -> opaque RGBA32 using TBL + ORR.
TEXT ·bgra32ToRGBASIMD(SB), NOSPLIT, $0-24
	MOVD src+0(FP), R0
	MOVD dst+8(FP), R1
	MOVD n8+16(FP), R2
	CMP  $0, R2
	BLE  doneBGRA

	MOVD $·shufBGRA(SB), R3
	VLD1 (R3), [V29.B16]
	MOVD $·maskAlpha32(SB), R3
	VLD1 (R3), [V31.B16]

	CMP $2, R2
	BLO tailBGRA

loopBGRA16:
	VLD1.P 64(R0), [V0.B16, V1.B16, V2.B16, V3.B16]
	VTBL   V29.B16, [V0.B16], V0.B16
	VTBL   V29.B16, [V1.B16], V1.B16
	VTBL   V29.B16, [V2.B16], V2.B16
	VTBL   V29.B16, [V3.B16], V3.B16
	VORR   V31.B16, V0.B16, V0.B16
	VORR   V31.B16, V1.B16, V1.B16
	VORR   V31.B16, V2.B16, V2.B16
	VORR   V31.B16, V3.B16, V3.B16
	VST1.P [V0.B16, V1.B16, V2.B16, V3.B16], 64(R1)
	SUB    $2, R2, R2
	CMP    $2, R2
	BHS    loopBGRA16

tailBGRA:
	CBZ    R2, doneBGRA
	VLD1.P 32(R0), [V0.B16, V1.B16]
	VTBL   V29.B16, [V0.B16], V0.B16
	VTBL   V29.B16, [V1.B16], V1.B16
	VORR   V31.B16, V0.B16, V0.B16
	VORR   V31.B16, V1.B16, V1.B16
	VST1.P [V0.B16, V1.B16], 32(R1)
doneBGRA:
	RET

// func bgr24ToRGBASIMD(src, dst *byte, n4 int)
// Converts n4*4 BGR24 pixels (12 bytes -> 16 bytes per group) -> opaque RGBA32.
TEXT ·bgr24ToRGBASIMD(SB), NOSPLIT, $0-24
	MOVD src+0(FP), R0
	MOVD dst+8(FP), R1
	MOVD n4+16(FP), R2
	CMP  $0, R2
	BLE  doneBGR24

	VMOVI $0xFF, V27.B16

	CMP $4, R2
	BLO tailBGR24_8

loopBGR24_16:
	VLD3.P 48(R0), [V24.B16, V25.B16, V26.B16]
	VORR   V24.B16, V24.B16, V0.B16
	VORR   V26.B16, V26.B16, V24.B16
	VORR   V0.B16, V0.B16, V26.B16
	VST4.P [V24.B16, V25.B16, V26.B16, V27.B16], 64(R1)
	SUB    $4, R2, R2
	CMP    $4, R2
	BHS    loopBGR24_16

tailBGR24_8:
	CMP    $2, R2
	BLO    tailBGR24_4
	VLD3.P 24(R0), [V24.B8, V25.B8, V26.B8]
	VORR   V24.B8, V24.B8, V0.B8
	VORR   V26.B8, V26.B8, V24.B8
	VORR   V0.B8, V0.B8, V26.B8
	VST4.P [V24.B8, V25.B8, V26.B8, V27.B8], 32(R1)
	SUB    $2, R2, R2

tailBGR24_4:
	CBZ  R2, doneBGR24
	MOVD $4, R2
	MOVW $0xFF000000, R7
loopBGR24_1:
	MOVBU  0(R0), R3
	MOVBU  1(R0), R4
	MOVBU  2(R0), R5
	ADD    $3, R0, R0
	ORR    R4<<8, R5, R5
	ORR    R3<<16, R5, R5
	ORR    R7, R5, R5
	MOVW.P R5, 4(R1)
	SUBS   $1, R2, R2
	BNE    loopBGR24_1
doneBGR24:
	RET

// func rgb565ToRGBASIMD(src, dst *byte, n16 int)
// Converts n16*16 RGB565 pixels (32 bytes -> 64 bytes/iter) -> opaque RGBA32.
TEXT ·rgb565ToRGBASIMD(SB), NOSPLIT, $0-24
	MOVD src+0(FP), R0
	MOVD dst+8(FP), R1
	MOVD n16+16(FP), R2
	CMP  $0, R2
	BLE  done565

	MOVD  $0x1F, R7
	VDUP  R7, V29.H8
	MOVD  $0x3F, R7
	VDUP  R7, V30.H8
	VMOVI $0xFF, V27.B16

loop565:
	VLD1.P 32(R0), [V0.H8, V1.H8]

	// Low 8 pixels: r5=(p>>11), g6=(p>>5)&0x3F, b5=p&0x1F
	VUSHR $11, V0.H8, V2.H8
	VUSHR $5, V0.H8, V4.H8
	VAND  V29.B16, V0.B16, V6.B16
	VAND  V30.B16, V4.B16, V4.B16
	VUSHR $2, V2.H8, V3.H8
	VUSHR $4, V4.H8, V5.H8
	VUSHR $2, V6.H8, V7.H8
	VSLI  $3, V2.H8, V3.H8
	VSLI  $2, V4.H8, V5.H8
	VSLI  $3, V6.H8, V7.H8

	// High 8 pixels
	VUSHR $11, V1.H8, V12.H8
	VUSHR $5, V1.H8, V14.H8
	VAND  V29.B16, V1.B16, V16.B16
	VAND  V30.B16, V14.B16, V14.B16
	VUSHR $2, V12.H8, V13.H8
	VUSHR $4, V14.H8, V15.H8
	VUSHR $2, V16.H8, V17.H8
	VSLI  $3, V12.H8, V13.H8
	VSLI  $2, V14.H8, V15.H8
	VSLI  $3, V16.H8, V17.H8

	VUZP1 V13.B16, V3.B16, V24.B16
	VUZP1 V15.B16, V5.B16, V25.B16
	VUZP1 V17.B16, V7.B16, V26.B16

	VST4.P [V24.B16, V25.B16, V26.B16, V27.B16], 64(R1)
	SUBS   $1, R2, R2
	BNE    loop565
done565:
	RET

// func rgb555ToRGBASIMD(src, dst *byte, n16 int)
// Converts n16*16 RGB555 pixels (32 bytes -> 64 bytes/iter) -> opaque RGBA32 (bit 15 ignored).
TEXT ·rgb555ToRGBASIMD(SB), NOSPLIT, $0-24
	MOVD src+0(FP), R0
	MOVD dst+8(FP), R1
	MOVD n16+16(FP), R2
	CMP  $0, R2
	BLE  done555

	MOVD  $0x1F, R7
	VDUP  R7, V29.H8
	VMOVI $0xFF, V27.B16

loop555:
	VLD1.P 32(R0), [V0.H8, V1.H8]

	// Low 8 pixels: r5=(p>>10)&0x1F, g5=(p>>5)&0x1F, b5=p&0x1F
	VUSHR $10, V0.H8, V2.H8
	VUSHR $5, V0.H8, V4.H8
	VAND  V29.B16, V0.B16, V6.B16
	VAND  V29.B16, V2.B16, V2.B16
	VAND  V29.B16, V4.B16, V4.B16
	VUSHR $2, V2.H8, V3.H8
	VUSHR $2, V4.H8, V5.H8
	VUSHR $2, V6.H8, V7.H8
	VSLI  $3, V2.H8, V3.H8
	VSLI  $3, V4.H8, V5.H8
	VSLI  $3, V6.H8, V7.H8

	// High 8 pixels
	VUSHR $10, V1.H8, V12.H8
	VUSHR $5, V1.H8, V14.H8
	VAND  V29.B16, V1.B16, V16.B16
	VAND  V29.B16, V12.B16, V12.B16
	VAND  V29.B16, V14.B16, V14.B16
	VUSHR $2, V12.H8, V13.H8
	VUSHR $2, V14.H8, V15.H8
	VUSHR $2, V16.H8, V17.H8
	VSLI  $3, V12.H8, V13.H8
	VSLI  $3, V14.H8, V15.H8
	VSLI  $3, V16.H8, V17.H8

	VUZP1 V13.B16, V3.B16, V24.B16
	VUZP1 V15.B16, V5.B16, V25.B16
	VUZP1 V17.B16, V7.B16, V26.B16

	VST4.P [V24.B16, V25.B16, V26.B16, V27.B16], 64(R1)
	SUBS   $1, R2, R2
	BNE    loop555
done555:
	RET

// func planarDecodeDeltaRowsSIMD(src *byte, srcLen int, dst *byte, w, rows int, ctrlLUT, zzLUT *byte) int
// Decodes rows (h-1) delta-encoded RDP6 Planar RLE scanlines into dst[w:],
// using dst[0:w] as the previous row for the first delta row.
// Returns bytes consumed from src (>=0), -1 on truncated src, -2 on row overflow.
TEXT ·planarDecodeDeltaRowsSIMD(SB), NOSPLIT, $0-64
	MOVD src+0(FP), R0          // R0 = src ptr
	MOVD srcLen+8(FP), R1
	CMP  $0, R1
	BLT  pErrShort
	ADD  R1, R0, R8             // R8 = srcEnd
	MOVD dst+16(FP), R2         // R2 = prevPtr (row 0)
	MOVD w+24(FP), R4           // R4 = w
	CMP  $0, R4
	BLE  pDoneZero
	ADD  R4, R2, R3             // R3 = rowPtr (row 1)
	MOVD rows+32(FP), R5        // R5 = remaining rows
	CMP  $0, R5
	BLE  pDoneZero
	MOVD ctrlLUT+40(FP), R6
	MOVD zzLUT+48(FP), R7

	VMOVI $0x01, V28.B16
	VEOR  V31.B16, V31.B16, V31.B16

pRowLoop:
	MOVD ZR, R12                // dp = 0 at start of each scanline
	ADD  R4, R3, R13            // R13 = rowEnd

	// Fast interior loop: while R3 <= rowEnd-64 AND R0 <= srcEnd-17,
	// raw<=15 and run<=47 => raw+run<=62<64 and raw+48<=63<64.
	CMP $64, R4
	BLO pTailLoop
	SUB R0, R8, R9
	CMP $17, R9
	BLO pTailLoop
	SUB $64, R13, R10           // R10 = rowFastEnd = rowEnd - 64
	SUB $17, R8, R11            // R11 = srcFastEnd = srcEnd - 17

pFastLoop:
	CMP R10, R3
	BHI pTailLoop
	CMP R11, R0
	BHI pTailLoop

	MOVBU.P 1(R0), R9           // control byte
	LSR     $4, R9, R14         // R14 = high nibble (raw, 0..15)
	AND     $0x0F, R9, R9       // R9 = low nibble (run, 0..15)
	SUB     $1, R9, R15
	CMP     $1, R15
	BLS     pFastExtRun         // run == 1 or 2 -> extended run (raw=0, run=highNibble+16*run)

	MOVD R9, R15                // R15 = run (0 or 3..15)
	CBZ  R14, pFastRun

	// Decode all raw (1..15) bytes in one 128-bit NEON op; update dp from last raw byte.
	SUB   $1, R14, R9
	MOVBU (R0)(R9), R9
	MOVBU (R7)(R9), R12

	VLD1  (R0), [V0.B16]
	VLD1  (R2), [V3.B16]
	VAND  V28.B16, V0.B16, V1.B16
	VSUB  V1.B16, V31.B16, V1.B16
	VUSHR $1, V0.B16, V2.B16
	VEOR  V1.B16, V2.B16, V2.B16
	VADD  V2.B16, V3.B16, V2.B16
	VST1  [V2.B16], (R3)

	ADD R14, R0, R0
	ADD R14, R3, R3
	ADD R14, R2, R2
	B   pFastRun

pFastExtRun:
	ADD R9<<4, R14, R15         // R15 = extended run (16..47)

pFastRun:
	CBZ  R15, pFastLoop
	CBNZ R12, pFastRunNZ

	// dp == 0: 16B / 32B / 48B copy
	CMP  $16, R15
	BHI  pFastRunZLong
	VLD1 (R2), [V0.B16]
	VST1 [V0.B16], (R3)
	ADD  R15, R3, R3
	ADD  R15, R2, R2
	B    pFastLoop

pFastRunZLong:
	CMP  $32, R15
	BHI  pFastRunZ48
	VLD1 (R2), [V0.B16, V1.B16]
	VST1 [V0.B16, V1.B16], (R3)
	ADD  R15, R3, R3
	ADD  R15, R2, R2
	B    pFastLoop

pFastRunZ48:
	VLD1 (R2), [V0.B16, V1.B16, V2.B16]
	VST1 [V0.B16, V1.B16, V2.B16], (R3)
	ADD  R15, R3, R3
	ADD  R15, R2, R2
	B    pFastLoop

pFastRunNZ:
	VDUP R12, V3.B16
	CMP  $16, R15
	BHI  pFastRunNZLong
	VLD1 (R2), [V0.B16]
	VADD V3.B16, V0.B16, V0.B16
	VST1 [V0.B16], (R3)
	ADD  R15, R3, R3
	ADD  R15, R2, R2
	B    pFastLoop

pFastRunNZLong:
	CMP  $32, R15
	BHI  pFastRunNZ48
	VLD1 (R2), [V0.B16, V1.B16]
	VADD V3.B16, V0.B16, V0.B16
	VADD V3.B16, V1.B16, V1.B16
	VST1 [V0.B16, V1.B16], (R3)
	ADD  R15, R3, R3
	ADD  R15, R2, R2
	B    pFastLoop

pFastRunNZ48:
	VLD1 (R2), [V0.B16, V1.B16, V2.B16]
	VADD V3.B16, V0.B16, V0.B16
	VADD V3.B16, V1.B16, V1.B16
	VADD V3.B16, V2.B16, V2.B16
	VST1 [V0.B16, V1.B16, V2.B16], (R3)
	ADD  R15, R3, R3
	ADD  R15, R2, R2
	B    pFastLoop

	// Safe tail loop for last 64 pixels of each scanline or last 17 bytes of src.
pTailLoop:
	CMP R13, R3
	BHS pRowDone
	CMP R8, R0
	BHS pErrShort

	MOVBU.P 1(R0), R9
	MOVHU   (R6)(R9<<1), R14
	AND     $0xFF, R14, R15     // run
	LSR     $8, R14, R14        // raw

	ADD R14, R3, R9
	ADD R15, R9, R9
	CMP R13, R9
	BHI pErrTooMany

	ADD R14, R0, R9
	CMP R8, R9
	BHI pErrShort

	CBZ R14, pTailRun

	SUB   $1, R14, R9
	MOVBU (R0)(R9), R9
	MOVBU (R7)(R9), R12

	ADD $16, R3, R9
	CMP R13, R9
	BHI pRawScalar
	ADD $16, R0, R9
	CMP R8, R9
	BHI pRawScalar

	VLD1  (R0), [V0.B16]
	VLD1  (R2), [V3.B16]
	VAND  V28.B16, V0.B16, V1.B16
	VSUB  V1.B16, V31.B16, V1.B16
	VUSHR $1, V0.B16, V2.B16
	VEOR  V1.B16, V2.B16, V2.B16
	VADD  V2.B16, V3.B16, V2.B16
	VST1  [V2.B16], (R3)
	ADD   R14, R0, R0
	ADD   R14, R3, R3
	ADD   R14, R2, R2
	B     pTailRun

pRawScalar:
	MOVD ZR, R9
pRawScalarLoop:
	MOVBU (R0)(R9), R10
	MOVBU (R7)(R10), R10
	MOVBU (R2)(R9), R11
	ADD   R11, R10, R10
	MOVB  R10, (R3)(R9)
	ADD   $1, R9, R9
	CMP   R14, R9
	BLO   pRawScalarLoop
	ADD   R14, R0, R0
	ADD   R14, R3, R3
	ADD   R14, R2, R2

pTailRun:
	CBZ  R15, pTailLoop
	CBNZ R12, pTailRunNZ

	MOVD R15, R9
pRunZero16:
	CMP    $16, R9
	BLO    pRunZero8
	VLD1.P 16(R2), [V0.B16]
	VST1.P [V0.B16], 16(R3)
	SUB    $16, R9, R9
	B      pRunZero16
pRunZero8:
	CMP    $8, R9
	BLO    pRunZero1
	MOVD.P 8(R2), R10
	MOVD.P R10, 8(R3)
	SUB    $8, R9, R9
pRunZero1:
	CBZ    R9, pTailLoop
	MOVB.P 1(R2), R10
	MOVB.P R10, 1(R3)
	SUBS   $1, R9, R9
	BNE    pRunZero1
	B      pTailLoop

pTailRunNZ:
	VDUP R12, V3.B16
	MOVD R15, R9
pRunNZ16:
	CMP    $16, R9
	BLO    pRunNZ1
	VLD1.P 16(R2), [V0.B16]
	VADD   V3.B16, V0.B16, V0.B16
	VST1.P [V0.B16], 16(R3)
	SUB    $16, R9, R9
	B      pRunNZ16
pRunNZ1:
	CBZ    R9, pTailLoop
	MOVB.P 1(R2), R10
	ADD    R12, R10, R10
	MOVB.P R10, 1(R3)
	SUBS   $1, R9, R9
	BNE    pRunNZ1
	B      pTailLoop

pRowDone:
	SUBS $1, R5, R5
	BNE  pRowLoop

	MOVD src+0(FP), R1
	SUB  R1, R0, R0
	MOVD R0, ret+56(FP)
	RET

pDoneZero:
	MOVD ZR, ret+56(FP)
	RET

pErrShort:
	MOVD $-1, R0
	MOVD R0, ret+56(FP)
	RET

pErrTooMany:
	MOVD $-2, R0
	MOVD R0, ret+56(FP)
	RET
