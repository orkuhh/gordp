//go:build amd64 && !purego

#include "textflag.h"

// Shuffle mask to convert 4x BGRA32 (16 bytes) -> 4x RGBA32 per 128-bit lane.
// Lane bytes: [2,1,0,3, 6,5,4,7, 10,9,8,11, 14,13,12,15]
DATA ·shufBGRA+0(SB)/8, $0x0704050603000102
DATA ·shufBGRA+8(SB)/8, $0x0F0C0D0E0B08090A
DATA ·shufBGRA+16(SB)/8, $0x0704050603000102
DATA ·shufBGRA+24(SB)/8, $0x0F0C0D0E0B08090A
GLOBL ·shufBGRA(SB), RODATA|NOPTR, $32

// Alpha mask 0xFF000000 repeated 8 times.
DATA ·maskAlpha32+0(SB)/4, $0xFF000000
GLOBL ·maskAlpha32(SB), RODATA|NOPTR, $4

// Shuffle mask to expand 4x BGR24 (12 bytes per 128-bit lane) -> 4x RGBA32 (16 bytes),
// with alpha bytes set to 0 (high bit 0x80) then OR'd with 0xFF000000:
// px0: [2,1,0,80], px1: [5,4,3,80], px2: [8,7,6,80], px3: [11,10,9,80]
DATA ·shufBGR24+0(SB)/8, $0x8003040580000102
DATA ·shufBGR24+8(SB)/8, $0x80090A0B80060708
DATA ·shufBGR24+16(SB)/8, $0x8003040580000102
DATA ·shufBGR24+24(SB)/8, $0x80090A0B80060708
GLOBL ·shufBGR24(SB), RODATA|NOPTR, $32

// 16-bit lane masks for RGB565/RGB555 -> RGBA expansion.
DATA ·mask00F8+0(SB)/2, $0x00F8
GLOBL ·mask00F8(SB), RODATA|NOPTR, $2
DATA ·maskFC00+0(SB)/2, $0xFC00
GLOBL ·maskFC00(SB), RODATA|NOPTR, $2
DATA ·mask0300+0(SB)/2, $0x0300
GLOBL ·mask0300(SB), RODATA|NOPTR, $2
DATA ·mask0007+0(SB)/2, $0x0007
GLOBL ·mask0007(SB), RODATA|NOPTR, $2
DATA ·maskFF00+0(SB)/2, $0xFF00
GLOBL ·maskFF00(SB), RODATA|NOPTR, $2
DATA ·maskF800+0(SB)/2, $0xF800
GLOBL ·maskF800(SB), RODATA|NOPTR, $2
DATA ·mask0700+0(SB)/2, $0x0700
GLOBL ·mask0700(SB), RODATA|NOPTR, $2

DATA ·cOne8+0(SB)/1, $0x01
GLOBL ·cOne8(SB), RODATA|NOPTR, $1
DATA ·c7F8+0(SB)/1, $0x7F
GLOBL ·c7F8(SB), RODATA|NOPTR, $1

// func yCoCg420RowOpaqueAVX2(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int)
// Converts n16*16 pixels of 2:1 horizontally subsampled YCoCg -> RGBA (A=255).
// shift8 = 8 + (colorLoss - 1). When swapRB != 0, R and B are swapped (Planar NA mode).
TEXT ·yCoCg420RowOpaqueAVX2(SB), NOSPLIT, $0-56
	MOVQ  yRow+0(FP), SI
	MOVQ  coRow+8(FP), DX
	MOVQ  cgRow+16(FP), CX
	MOVQ  out+24(FP), DI
	MOVQ  n16+32(FP), R8
	TESTQ R8, R8
	JLE   done420
	VMOVQ shift8+40(FP), X14
	MOVQ  swapRB+48(FP), R9

	VPCMPEQD Y15, Y15, Y15 // all 0xFF bytes for alpha

	TESTQ R9, R9
	JNZ   loopSwap

loopNormal:
	VPMOVZXBW (SI), Y0          // 16 x uint16 Y
	VMOVQ     (DX), X1          // 8 x uint8 Co
	VPUNPCKLBW X1, X1, X1       // 16 x uint8 Co duplicated
	VPMOVZXBW X1, Y1
	VPSLLW    X14, Y1, Y1
	VPSRAW    $8, Y1, Y1        // 16 x int16 signed Co

	VMOVQ     (CX), X2          // 8 x uint8 Cg
	VPUNPCKLBW X2, X2, X2
	VPMOVZXBW X2, Y2
	VPSLLW    X14, Y2, Y2
	VPSRAW    $8, Y2, Y2        // 16 x int16 signed Cg

	VPADDW Y2, Y0, Y3           // G = Y + Cg
	VPSUBW Y2, Y0, Y4           // t = Y - Cg
	VPADDW Y1, Y4, Y5           // R = t + Co
	VPSUBW Y1, Y4, Y6           // B = t - Co

	VPACKUSWB  Y5, Y5, Y5       // R8: [r0..r7, r0..r7 | r8..r15, r8..r15]
	VPACKUSWB  Y3, Y3, Y3       // G8
	VPACKUSWB  Y6, Y6, Y6       // B8
	VPUNPCKLBW Y3, Y5, Y7       // RG: [r0,g0..r7,g7 | r8,g8..r15,g15]
	VPUNPCKLBW Y15, Y6, Y8      // BA: [b0,ff..b7,ff | b8,ff..b15,ff]
	VPUNPCKLWD Y8, Y7, Y9       // [px0..3 | px8..11]
	VPUNPCKHWD Y8, Y7, Y10      // [px4..7 | px12..15]
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (DI)
	VMOVDQU    Y12, 32(DI)

	ADDQ $16, SI
	ADDQ $8, DX
	ADDQ $8, CX
	ADDQ $64, DI
	DECQ R8
	JNZ  loopNormal
	VZEROUPPER
	RET

loopSwap:
	VPMOVZXBW (SI), Y0
	VMOVQ     (DX), X1
	VPUNPCKLBW X1, X1, X1
	VPMOVZXBW X1, Y1
	VPSLLW    X14, Y1, Y1
	VPSRAW    $8, Y1, Y1

	VMOVQ     (CX), X2
	VPUNPCKLBW X2, X2, X2
	VPMOVZXBW X2, Y2
	VPSLLW    X14, Y2, Y2
	VPSRAW    $8, Y2, Y2

	VPADDW Y2, Y0, Y3           // G = Y + Cg
	VPSUBW Y2, Y0, Y4           // t = Y - Cg
	VPSUBW Y1, Y4, Y5           // R = t - Co (swapped)
	VPADDW Y1, Y4, Y6           // B = t + Co (swapped)

	VPACKUSWB  Y5, Y5, Y5
	VPACKUSWB  Y3, Y3, Y3
	VPACKUSWB  Y6, Y6, Y6
	VPUNPCKLBW Y3, Y5, Y7
	VPUNPCKLBW Y15, Y6, Y8
	VPUNPCKLWD Y8, Y7, Y9
	VPUNPCKHWD Y8, Y7, Y10
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (DI)
	VMOVDQU    Y12, 32(DI)

	ADDQ $16, SI
	ADDQ $8, DX
	ADDQ $8, CX
	ADDQ $64, DI
	DECQ R8
	JNZ  loopSwap
	VZEROUPPER
done420:
	RET

// func yCoCg420Row2OpaqueAVX2(yRow0, yRow1, coRow, cgRow, out0, out1 *byte, n16 int, shift8 uint64, swapRB int)
// Converts TWO rows sharing the same 2x2 subsampled Co/Cg chroma row (halves chroma loads & shifts).
TEXT ·yCoCg420Row2OpaqueAVX2(SB), NOSPLIT, $0-72
	MOVQ  yRow0+0(FP), SI
	MOVQ  yRow1+8(FP), R10
	MOVQ  coRow+16(FP), DX
	MOVQ  cgRow+24(FP), CX
	MOVQ  out0+32(FP), DI
	MOVQ  out1+40(FP), R11
	MOVQ  n16+48(FP), R8
	TESTQ R8, R8
	JLE   done420_2
	VMOVQ shift8+56(FP), X14
	MOVQ  swapRB+64(FP), R9

	VPCMPEQD Y15, Y15, Y15

	TESTQ R9, R9
	JNZ   loop2Swap

loop2Normal:
	VMOVQ      (DX), X1
	VPUNPCKLBW X1, X1, X1
	VPMOVZXBW  X1, Y1
	VPSLLW     X14, Y1, Y1
	VPSRAW     $8, Y1, Y1       // Co

	VMOVQ      (CX), X2
	VPUNPCKLBW X2, X2, X2
	VPMOVZXBW  X2, Y2
	VPSLLW     X14, Y2, Y2
	VPSRAW     $8, Y2, Y2       // Cg

	// Row 0
	VPMOVZXBW  (SI), Y0
	VPADDW     Y2, Y0, Y3
	VPSUBW     Y2, Y0, Y4
	VPADDW     Y1, Y4, Y5
	VPSUBW     Y1, Y4, Y6
	VPACKUSWB  Y5, Y5, Y5
	VPACKUSWB  Y3, Y3, Y3
	VPACKUSWB  Y6, Y6, Y6
	VPUNPCKLBW Y3, Y5, Y7
	VPUNPCKLBW Y15, Y6, Y8
	VPUNPCKLWD Y8, Y7, Y9
	VPUNPCKHWD Y8, Y7, Y10
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (DI)
	VMOVDQU    Y12, 32(DI)

	// Row 1 (reusing Y1=Co, Y2=Cg)
	VPMOVZXBW  (R10), Y0
	VPADDW     Y2, Y0, Y3
	VPSUBW     Y2, Y0, Y4
	VPADDW     Y1, Y4, Y5
	VPSUBW     Y1, Y4, Y6
	VPACKUSWB  Y5, Y5, Y5
	VPACKUSWB  Y3, Y3, Y3
	VPACKUSWB  Y6, Y6, Y6
	VPUNPCKLBW Y3, Y5, Y7
	VPUNPCKLBW Y15, Y6, Y8
	VPUNPCKLWD Y8, Y7, Y9
	VPUNPCKHWD Y8, Y7, Y10
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (R11)
	VMOVDQU    Y12, 32(R11)

	ADDQ $16, SI
	ADDQ $16, R10
	ADDQ $8, DX
	ADDQ $8, CX
	ADDQ $64, DI
	ADDQ $64, R11
	DECQ R8
	JNZ  loop2Normal
	VZEROUPPER
	RET

loop2Swap:
	VMOVQ      (DX), X1
	VPUNPCKLBW X1, X1, X1
	VPMOVZXBW  X1, Y1
	VPSLLW     X14, Y1, Y1
	VPSRAW     $8, Y1, Y1

	VMOVQ      (CX), X2
	VPUNPCKLBW X2, X2, X2
	VPMOVZXBW  X2, Y2
	VPSLLW     X14, Y2, Y2
	VPSRAW     $8, Y2, Y2

	// Row 0
	VPMOVZXBW  (SI), Y0
	VPADDW     Y2, Y0, Y3
	VPSUBW     Y2, Y0, Y4
	VPSUBW     Y1, Y4, Y5
	VPADDW     Y1, Y4, Y6
	VPACKUSWB  Y5, Y5, Y5
	VPACKUSWB  Y3, Y3, Y3
	VPACKUSWB  Y6, Y6, Y6
	VPUNPCKLBW Y3, Y5, Y7
	VPUNPCKLBW Y15, Y6, Y8
	VPUNPCKLWD Y8, Y7, Y9
	VPUNPCKHWD Y8, Y7, Y10
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (DI)
	VMOVDQU    Y12, 32(DI)

	// Row 1
	VPMOVZXBW  (R10), Y0
	VPADDW     Y2, Y0, Y3
	VPSUBW     Y2, Y0, Y4
	VPSUBW     Y1, Y4, Y5
	VPADDW     Y1, Y4, Y6
	VPACKUSWB  Y5, Y5, Y5
	VPACKUSWB  Y3, Y3, Y3
	VPACKUSWB  Y6, Y6, Y6
	VPUNPCKLBW Y3, Y5, Y7
	VPUNPCKLBW Y15, Y6, Y8
	VPUNPCKLWD Y8, Y7, Y9
	VPUNPCKHWD Y8, Y7, Y10
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (R11)
	VMOVDQU    Y12, 32(R11)

	ADDQ $16, SI
	ADDQ $16, R10
	ADDQ $8, DX
	ADDQ $8, CX
	ADDQ $64, DI
	ADDQ $64, R11
	DECQ R8
	JNZ  loop2Swap
	VZEROUPPER
done420_2:
	RET

// func yCoCg444RowOpaqueAVX2(yRow, coRow, cgRow, out *byte, n16 int, shift8 uint64, swapRB int)
// Converts n16*16 pixels of 4:4:4 YCoCg -> RGBA (A=255).
TEXT ·yCoCg444RowOpaqueAVX2(SB), NOSPLIT, $0-56
	MOVQ  yRow+0(FP), SI
	MOVQ  coRow+8(FP), DX
	MOVQ  cgRow+16(FP), CX
	MOVQ  out+24(FP), DI
	MOVQ  n16+32(FP), R8
	TESTQ R8, R8
	JLE   done444
	VMOVQ shift8+40(FP), X14
	MOVQ  swapRB+48(FP), R9

	VPCMPEQD Y15, Y15, Y15

	TESTQ R9, R9
	JNZ   loop444Swap

loop444Normal:
	VPMOVZXBW (SI), Y0
	VPMOVZXBW (DX), Y1
	VPSLLW    X14, Y1, Y1
	VPSRAW    $8, Y1, Y1
	VPMOVZXBW (CX), Y2
	VPSLLW    X14, Y2, Y2
	VPSRAW    $8, Y2, Y2

	VPADDW Y2, Y0, Y3
	VPSUBW Y2, Y0, Y4
	VPADDW Y1, Y4, Y5
	VPSUBW Y1, Y4, Y6

	VPACKUSWB  Y5, Y5, Y5
	VPACKUSWB  Y3, Y3, Y3
	VPACKUSWB  Y6, Y6, Y6
	VPUNPCKLBW Y3, Y5, Y7
	VPUNPCKLBW Y15, Y6, Y8
	VPUNPCKLWD Y8, Y7, Y9
	VPUNPCKHWD Y8, Y7, Y10
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (DI)
	VMOVDQU    Y12, 32(DI)

	ADDQ $16, SI
	ADDQ $16, DX
	ADDQ $16, CX
	ADDQ $64, DI
	DECQ R8
	JNZ  loop444Normal
	VZEROUPPER
	RET

loop444Swap:
	VPMOVZXBW (SI), Y0
	VPMOVZXBW (DX), Y1
	VPSLLW    X14, Y1, Y1
	VPSRAW    $8, Y1, Y1
	VPMOVZXBW (CX), Y2
	VPSLLW    X14, Y2, Y2
	VPSRAW    $8, Y2, Y2

	VPADDW Y2, Y0, Y3
	VPSUBW Y2, Y0, Y4
	VPSUBW Y1, Y4, Y5
	VPADDW Y1, Y4, Y6

	VPACKUSWB  Y5, Y5, Y5
	VPACKUSWB  Y3, Y3, Y3
	VPACKUSWB  Y6, Y6, Y6
	VPUNPCKLBW Y3, Y5, Y7
	VPUNPCKLBW Y15, Y6, Y8
	VPUNPCKLWD Y8, Y7, Y9
	VPUNPCKHWD Y8, Y7, Y10
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (DI)
	VMOVDQU    Y12, 32(DI)

	ADDQ $16, SI
	ADDQ $16, DX
	ADDQ $16, CX
	ADDQ $64, DI
	DECQ R8
	JNZ  loop444Swap
	VZEROUPPER
done444:
	RET

// func planarRGBRowOpaqueAVX2(rRow, gRow, bRow, out *byte, n16 int)
// Packs n16*16 planar R, G, B bytes into interleaved RGBA (A=255).
TEXT ·planarRGBRowOpaqueAVX2(SB), NOSPLIT, $0-40
	MOVQ rRow+0(FP), SI
	MOVQ gRow+8(FP), DX
	MOVQ bRow+16(FP), CX
	MOVQ out+24(FP), DI
	MOVQ  n16+32(FP), R8
	TESTQ R8, R8
	JLE   doneRGB

	VPCMPEQD Y15, Y15, Y15

loopRGB:
	VMOVQ      (SI), X0
	VMOVQ      8(SI), X3
	VINSERTI128 $1, X3, Y0, Y0 // R: [r0..7, 0 | r8..15, 0]

	VMOVQ      (DX), X1
	VMOVQ      8(DX), X4
	VINSERTI128 $1, X4, Y1, Y1 // G: [g0..7, 0 | g8..15, 0]

	VMOVQ      (CX), X2
	VMOVQ      8(CX), X5
	VINSERTI128 $1, X5, Y2, Y2 // B: [b0..7, 0 | b8..15, 0]

	VPUNPCKLBW Y1, Y0, Y6      // RG
	VPUNPCKLBW Y15, Y2, Y7     // BA
	VPUNPCKLWD Y7, Y6, Y8      // [px0..3 | px8..11]
	VPUNPCKHWD Y7, Y6, Y9      // [px4..7 | px12..15]
	VPERM2I128 $0x20, Y9, Y8, Y10
	VPERM2I128 $0x31, Y9, Y8, Y11
	VMOVDQU    Y10, (DI)
	VMOVDQU    Y11, 32(DI)

	ADDQ $16, SI
	ADDQ $16, DX
	ADDQ $16, CX
	ADDQ $64, DI
	DECQ R8
	JNZ  loopRGB

	VZEROUPPER
doneRGB:
	RET

// func yCoCg420RowAlphaAVX2(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64)
// Converts n16*16 pixels of 2:1 horizontally subsampled YCoCg + alpha -> RGBA.
// shift8 = 8 + (colorLoss - 1). R = clamp(Y+Co-Cg), G = clamp(Y+Cg),
// B = clamp(Y-Co-Cg); A is copied from aRow.
TEXT ·yCoCg420RowAlphaAVX2(SB), NOSPLIT, $0-56
	MOVQ  yRow+0(FP), SI
	MOVQ  coRow+8(FP), DX
	MOVQ  cgRow+16(FP), CX
	MOVQ  aRow+24(FP), R10
	MOVQ  out+32(FP), DI
	MOVQ  n16+40(FP), R8
	TESTQ R8, R8
	JLE   done420A
	VMOVQ shift8+48(FP), X14

loop420A:
	VPMOVZXBW (SI), Y0          // 16 x uint16 Y
	VMOVQ     (DX), X1          // 8 x uint8 Co
	VPUNPCKLBW X1, X1, X1       // 16 x uint8 Co duplicated
	VPMOVZXBW X1, Y1
	VPSLLW    X14, Y1, Y1
	VPSRAW    $8, Y1, Y1        // 16 x int16 signed Co

	VMOVQ     (CX), X2          // 8 x uint8 Cg
	VPUNPCKLBW X2, X2, X2
	VPMOVZXBW X2, Y2
	VPSLLW    X14, Y2, Y2
	VPSRAW    $8, Y2, Y2        // 16 x int16 signed Cg

	VPADDW Y2, Y0, Y3           // G = Y + Cg
	VPSUBW Y2, Y0, Y4           // t = Y - Cg
	VPADDW Y1, Y4, Y5           // R = t + Co
	VPSUBW Y1, Y4, Y6           // B = t - Co

	VPACKUSWB  Y5, Y5, Y5       // R8
	VPACKUSWB  Y3, Y3, Y3       // G8
	VPACKUSWB  Y6, Y6, Y6       // B8

	// A: low lane low 8 bytes = a0..a7, high lane low 8 bytes = a8..a15.
	VMOVQ      (R10), X13
	VMOVQ      8(R10), X12
	VINSERTI128 $1, X12, Y13, Y13

	VPUNPCKLBW Y3, Y5, Y7       // RG
	VPUNPCKLBW Y13, Y6, Y8      // BA
	VPUNPCKLWD Y8, Y7, Y9       // [px0..3 | px8..11]
	VPUNPCKHWD Y8, Y7, Y10      // [px4..7 | px12..15]
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (DI)
	VMOVDQU    Y12, 32(DI)

	ADDQ $16, SI
	ADDQ $8, DX
	ADDQ $8, CX
	ADDQ $16, R10
	ADDQ $64, DI
	DECQ R8
	JNZ  loop420A
	VZEROUPPER
done420A:
	RET

// func yCoCg420Row2AlphaAVX2(yRow0, yRow1, coRow, cgRow, aRow0, aRow1, out0, out1 *byte, n16 int, shift8 uint64)
// Converts TWO rows sharing the same 2x2 subsampled Co/Cg chroma row, with alpha.
TEXT ·yCoCg420Row2AlphaAVX2(SB), NOSPLIT, $0-80
	MOVQ  yRow0+0(FP), SI
	MOVQ  yRow1+8(FP), R10
	MOVQ  coRow+16(FP), DX
	MOVQ  cgRow+24(FP), CX
	MOVQ  aRow0+32(FP), R12
	MOVQ  aRow1+40(FP), R13
	MOVQ  out0+48(FP), DI
	MOVQ  out1+56(FP), R11
	MOVQ  n16+64(FP), R8
	TESTQ R8, R8
	JLE   done420_2A
	VMOVQ shift8+72(FP), X14

loop420_2A:
	VMOVQ      (DX), X1
	VPUNPCKLBW X1, X1, X1
	VPMOVZXBW  X1, Y1
	VPSLLW     X14, Y1, Y1
	VPSRAW     $8, Y1, Y1       // Co

	VMOVQ      (CX), X2
	VPUNPCKLBW X2, X2, X2
	VPMOVZXBW  X2, Y2
	VPSLLW     X14, Y2, Y2
	VPSRAW     $8, Y2, Y2       // Cg

	// Row 0
	VPMOVZXBW  (SI), Y0
	VPADDW     Y2, Y0, Y3
	VPSUBW     Y2, Y0, Y4
	VPADDW     Y1, Y4, Y5
	VPSUBW     Y1, Y4, Y6
	VPACKUSWB  Y5, Y5, Y5
	VPACKUSWB  Y3, Y3, Y3
	VPACKUSWB  Y6, Y6, Y6
	VMOVQ      (R12), X13
	VMOVQ      8(R12), X12
	VINSERTI128 $1, X12, Y13, Y13
	VPUNPCKLBW Y3, Y5, Y7
	VPUNPCKLBW Y13, Y6, Y8
	VPUNPCKLWD Y8, Y7, Y9
	VPUNPCKHWD Y8, Y7, Y10
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (DI)
	VMOVDQU    Y12, 32(DI)

	// Row 1 (reusing Y1=Co, Y2=Cg)
	VPMOVZXBW  (R10), Y0
	VPADDW     Y2, Y0, Y3
	VPSUBW     Y2, Y0, Y4
	VPADDW     Y1, Y4, Y5
	VPSUBW     Y1, Y4, Y6
	VPACKUSWB  Y5, Y5, Y5
	VPACKUSWB  Y3, Y3, Y3
	VPACKUSWB  Y6, Y6, Y6
	VMOVQ      (R13), X13
	VMOVQ      8(R13), X12
	VINSERTI128 $1, X12, Y13, Y13
	VPUNPCKLBW Y3, Y5, Y7
	VPUNPCKLBW Y13, Y6, Y8
	VPUNPCKLWD Y8, Y7, Y9
	VPUNPCKHWD Y8, Y7, Y10
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (R11)
	VMOVDQU    Y12, 32(R11)

	ADDQ $16, SI
	ADDQ $16, R10
	ADDQ $8, DX
	ADDQ $8, CX
	ADDQ $16, R12
	ADDQ $16, R13
	ADDQ $64, DI
	ADDQ $64, R11
	DECQ R8
	JNZ  loop420_2A
	VZEROUPPER
done420_2A:
	RET

// func yCoCg444RowAlphaAVX2(yRow, coRow, cgRow, aRow, out *byte, n16 int, shift8 uint64)
// Converts n16*16 pixels of 4:4:4 YCoCg + alpha -> RGBA.
TEXT ·yCoCg444RowAlphaAVX2(SB), NOSPLIT, $0-56
	MOVQ  yRow+0(FP), SI
	MOVQ  coRow+8(FP), DX
	MOVQ  cgRow+16(FP), CX
	MOVQ  aRow+24(FP), R10
	MOVQ  out+32(FP), DI
	MOVQ  n16+40(FP), R8
	TESTQ R8, R8
	JLE   done444A
	VMOVQ shift8+48(FP), X14

loop444A:
	VPMOVZXBW (SI), Y0
	VPMOVZXBW (DX), Y1
	VPSLLW    X14, Y1, Y1
	VPSRAW    $8, Y1, Y1
	VPMOVZXBW (CX), Y2
	VPSLLW    X14, Y2, Y2
	VPSRAW    $8, Y2, Y2

	VPADDW Y2, Y0, Y3
	VPSUBW Y2, Y0, Y4
	VPADDW Y1, Y4, Y5
	VPSUBW Y1, Y4, Y6

	VPACKUSWB  Y5, Y5, Y5
	VPACKUSWB  Y3, Y3, Y3
	VPACKUSWB  Y6, Y6, Y6

	VMOVQ      (R10), X13
	VMOVQ      8(R10), X12
	VINSERTI128 $1, X12, Y13, Y13

	VPUNPCKLBW Y3, Y5, Y7
	VPUNPCKLBW Y13, Y6, Y8
	VPUNPCKLWD Y8, Y7, Y9
	VPUNPCKHWD Y8, Y7, Y10
	VPERM2I128 $0x20, Y10, Y9, Y11
	VPERM2I128 $0x31, Y10, Y9, Y12
	VMOVDQU    Y11, (DI)
	VMOVDQU    Y12, 32(DI)

	ADDQ $16, SI
	ADDQ $16, DX
	ADDQ $16, CX
	ADDQ $16, R10
	ADDQ $64, DI
	DECQ R8
	JNZ  loop444A
	VZEROUPPER
done444A:
	RET

// func planarRGBARowAVX2(rRow, gRow, bRow, aRow, out *byte, n16 int)
// Packs n16*16 planar R, G, B, A bytes into interleaved RGBA.
TEXT ·planarRGBARowAVX2(SB), NOSPLIT, $0-48
	MOVQ  rRow+0(FP), SI
	MOVQ  gRow+8(FP), DX
	MOVQ  bRow+16(FP), CX
	MOVQ  aRow+24(FP), R10
	MOVQ  out+32(FP), DI
	MOVQ  n16+40(FP), R8
	TESTQ R8, R8
	JLE   doneRGBA

loopRGBA:
	VMOVQ      (SI), X0
	VMOVQ      8(SI), X3
	VINSERTI128 $1, X3, Y0, Y0 // R: [r0..7, 0 | r8..15, 0]

	VMOVQ      (DX), X1
	VMOVQ      8(DX), X4
	VINSERTI128 $1, X4, Y1, Y1 // G

	VMOVQ      (CX), X2
	VMOVQ      8(CX), X5
	VINSERTI128 $1, X5, Y2, Y2 // B

	VMOVQ      (R10), X6
	VMOVQ      8(R10), X7
	VINSERTI128 $1, X7, Y6, Y6 // A

	VPUNPCKLBW Y1, Y0, Y8      // RG
	VPUNPCKLBW Y6, Y2, Y9      // BA
	VPUNPCKLWD Y9, Y8, Y10     // [px0..3 | px8..11]
	VPUNPCKHWD Y9, Y8, Y11     // [px4..7 | px12..15]
	VPERM2I128 $0x20, Y11, Y10, Y8
	VPERM2I128 $0x31, Y11, Y10, Y9
	VMOVDQU    Y8, (DI)
	VMOVDQU    Y9, 32(DI)

	ADDQ $16, SI
	ADDQ $16, DX
	ADDQ $16, CX
	ADDQ $16, R10
	ADDQ $64, DI
	DECQ R8
	JNZ  loopRGBA

	VZEROUPPER
doneRGBA:
	RET

// func bgra32ToRGBAAVX2(src, dst *byte, n8 int)
// Swizzles n8*8 BGRA32 pixels (32 bytes/iter) -> opaque RGBA32.
TEXT ·bgra32ToRGBAAVX2(SB), NOSPLIT, $0-24
	MOVQ src+0(FP), SI
	MOVQ dst+8(FP), DI
	MOVQ  n8+16(FP), CX
	TESTQ CX, CX
	JLE   doneBGRA

	VMOVDQU      ·shufBGRA(SB), Y2
	VPBROADCASTD ·maskAlpha32(SB), Y3

loopBGRA:
	VMOVDQU (SI), Y0
	VPSHUFB Y2, Y0, Y0
	VPOR    Y3, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ    $32, SI
	ADDQ    $32, DI
	DECQ    CX
	JNZ     loopBGRA

	VZEROUPPER
doneBGRA:
	RET

// func bgr24ToRGBAAVX2(src, dst *byte, n4 int)
// Converts n4*4 BGR24 pixels (12 bytes -> 16 bytes per group) -> opaque RGBA32.
// Caller guarantees at least 16 readable bytes at src for the last group (n4 <= (n-2)/4).
TEXT ·bgr24ToRGBAAVX2(SB), NOSPLIT, $0-24
	MOVQ src+0(FP), SI
	MOVQ dst+8(FP), DI
	MOVQ  n4+16(FP), CX
	TESTQ CX, CX
	JLE   retBGR24

	VMOVDQU      ·shufBGR24(SB), Y2
	VPBROADCASTD ·maskAlpha32(SB), Y3

	CMPQ CX, $2
	JB   tailBGR24

loopBGR24_8:
	VMOVDQU     (SI), X0
	VMOVDQU     12(SI), X1
	VINSERTI128 $1, X1, Y0, Y0
	VPSHUFB     Y2, Y0, Y0
	VPOR        Y3, Y0, Y0
	VMOVDQU     Y0, (DI)
	ADDQ        $24, SI
	ADDQ        $32, DI
	SUBQ        $2, CX
	CMPQ        CX, $2
	JAE         loopBGR24_8

tailBGR24:
	TESTQ CX, CX
	JZ    doneBGR24
	VMOVDQU (SI), X0
	VPSHUFB X2, X0, X0
	VPOR    X3, X0, X0
	VMOVDQU X0, (DI)

doneBGR24:
	VZEROUPPER
retBGR24:
	RET

// func rgb565ToRGBAAVX2(src, dst *byte, n16 int)
// Converts n16*16 RGB565 pixels (32 bytes -> 64 bytes/iter) -> opaque RGBA32
// with zero LUT/cache pressure.
TEXT ·rgb565ToRGBAAVX2(SB), NOSPLIT, $0-24
	MOVQ  src+0(FP), SI
	MOVQ  dst+8(FP), DI
	MOVQ  n16+16(FP), CX
	TESTQ CX, CX
	JLE   done565

	VPBROADCASTW ·mask00F8(SB), Y11
	VPBROADCASTW ·maskFC00(SB), Y12
	VPBROADCASTW ·mask0300(SB), Y13
	VPBROADCASTW ·mask0007(SB), Y14
	VPBROADCASTW ·maskFF00(SB), Y15

loop565:
	VMOVDQU (SI), Y0           // 16 x uint16 RGB565

	// R8 in low byte of each uint16 lane: ((p >> 8) & 0x00F8) | (p >> 13)
	VPSRLW $8, Y0, Y1
	VPAND  Y11, Y1, Y1
	VPSRLW $13, Y0, Y2
	VPOR   Y2, Y1, Y1

	// G8 in high byte of each uint16 lane: ((p << 5) & 0xFC00) | ((p >> 1) & 0x0300)
	VPSLLW $5, Y0, Y3
	VPAND  Y12, Y3, Y3
	VPSRLW $1, Y0, Y4
	VPAND  Y13, Y4, Y4
	VPOR   Y3, Y1, Y1
	VPOR   Y4, Y1, Y1          // Y1 = [R8, G8] per pixel

	// B8 in low byte, 0xFF in high byte: ((p << 3) & 0x00F8) | ((p >> 2) & 0x0007) | 0xFF00
	VPSLLW $3, Y0, Y5
	VPAND  Y11, Y5, Y5
	VPSRLW $2, Y0, Y6
	VPAND  Y14, Y6, Y6
	VPOR   Y6, Y5, Y5
	VPOR   Y15, Y5, Y5         // Y5 = [B8, 0xFF] per pixel

	// Interleave RG and BA -> 16 RGBA pixels (64 bytes)
	VPUNPCKLWD Y5, Y1, Y2      // px [0..3 | 8..11]
	VPUNPCKHWD Y5, Y1, Y3      // px [4..7 | 12..15]
	VPERM2I128 $0x20, Y3, Y2, Y4
	VPERM2I128 $0x31, Y3, Y2, Y5
	VMOVDQU    Y4, (DI)
	VMOVDQU    Y5, 32(DI)

	ADDQ $32, SI
	ADDQ $64, DI
	DECQ CX
	JNZ  loop565

	VZEROUPPER
done565:
	RET

// func rgb555ToRGBAAVX2(src, dst *byte, n16 int)
// Converts n16*16 RGB555 pixels (32 bytes -> 64 bytes/iter) -> opaque RGBA32
// (bit 15 ignored), with zero LUT/cache pressure.
TEXT ·rgb555ToRGBAAVX2(SB), NOSPLIT, $0-24
	MOVQ  src+0(FP), SI
	MOVQ  dst+8(FP), DI
	MOVQ  n16+16(FP), CX
	TESTQ CX, CX
	JLE   done555

	VPBROADCASTW ·mask00F8(SB), Y11
	VPBROADCASTW ·maskF800(SB), Y12
	VPBROADCASTW ·mask0700(SB), Y13
	VPBROADCASTW ·mask0007(SB), Y14
	VPBROADCASTW ·maskFF00(SB), Y15

loop555:
	VMOVDQU (SI), Y0           // 16 x uint16 RGB555

	// R8 in low byte: ((p >> 7) & 0x00F8) | ((p >> 12) & 0x0007)
	VPSRLW $7, Y0, Y1
	VPAND  Y11, Y1, Y1
	VPSRLW $12, Y0, Y2
	VPAND  Y14, Y2, Y2
	VPOR   Y2, Y1, Y1

	// G8 in high byte: ((p << 6) & 0xF800) | ((p << 1) & 0x0700)
	VPSLLW $6, Y0, Y3
	VPAND  Y12, Y3, Y3
	VPSLLW $1, Y0, Y4
	VPAND  Y13, Y4, Y4
	VPOR   Y3, Y1, Y1
	VPOR   Y4, Y1, Y1          // Y1 = [R8, G8]

	// B8 in low byte, 0xFF in high byte: ((p << 3) & 0x00F8) | ((p >> 2) & 0x0007) | 0xFF00
	VPSLLW $3, Y0, Y5
	VPAND  Y11, Y5, Y5
	VPSRLW $2, Y0, Y6
	VPAND  Y14, Y6, Y6
	VPOR   Y6, Y5, Y5
	VPOR   Y15, Y5, Y5         // Y5 = [B8, 0xFF]

	VPUNPCKLWD Y5, Y1, Y2
	VPUNPCKHWD Y5, Y1, Y3
	VPERM2I128 $0x20, Y3, Y2, Y4
	VPERM2I128 $0x31, Y3, Y2, Y5
	VMOVDQU    Y4, (DI)
	VMOVDQU    Y5, 32(DI)

	ADDQ $32, SI
	ADDQ $64, DI
	DECQ CX
	JNZ  loop555

	VZEROUPPER
done555:
	RET

// func planarDecodeDeltaRowsAVX2(src *byte, srcLen int, dst *byte, w, rows int, ctrlLUT, zzLUT *byte) int
// Decodes rows (h-1) delta-encoded RDP6 Planar RLE scanlines into dst[w:],
// using dst[0:w] as the previous row for the first delta row.
// ctrlLUT is [256]struct{ run, raw uint8 } (run in low byte, raw in high byte).
// zzLUT is [256]byte mapping raw byte v -> (v>>1)^-(v&1).
// Returns bytes consumed from src (>=0), -1 on truncated src, -2 on row overflow.
TEXT ·planarDecodeDeltaRowsAVX2(SB), NOSPLIT, $0-64
	MOVQ  src+0(FP), SI
	MOVQ  srcLen+8(FP), R8
	TESTQ R8, R8
	JL    pErrShort
	ADDQ  SI, R8                 // R8 = srcEnd
	MOVQ  dst+16(FP), R9         // R9 = prevPtr (row 0)
	MOVQ  w+24(FP), AX
	TESTQ AX, AX
	JLE   pDoneZero
	LEAQ  (R9)(AX*1), DI         // DI = rowPtr (row 1)
	MOVQ  rows+32(FP), R11       // R11 = remaining rows
	TESTQ R11, R11
	JLE   pDoneZero
	MOVQ ctrlLUT+40(FP), R14
	MOVQ zzLUT+48(FP), R15

	VPXOR        Y15, Y15, Y15
	VPBROADCASTB ·cOne8(SB), Y14
	VPBROADCASTB ·c7F8(SB), Y13

pRowLoop:
	XORQ R12, R12               // dp = 0 at start of each scanline
	MOVQ DI, R13
	ADDQ w+24(FP), R13          // R13 = rowEnd

	// Fast interior loop: while DI <= rowEnd-64 AND SI <= srcEnd-17,
	// raw<=15 and run<=47 => raw+run<=62<64 and raw+48<=63<64, so ZERO inner bounds checks!
	CMPQ w+24(FP), $64
	JB   pTailLoop
	MOVQ R8, AX
	SUBQ SI, AX
	CMPQ AX, $17
	JB   pTailLoop
	LEAQ -64(R13), R10          // R10 = rowFastEnd = rowEnd - 64
	LEAQ -17(R8), DX            // DX  = srcFastEnd = srcEnd - 17

pFastLoop:
	CMPQ DI, R10
	JA   pTailLoop
	CMPQ SI, DX
	JA   pTailLoop

	MOVBQZX (SI), AX            // control byte
	INCQ    SI
	MOVQ    AX, BX
	SHRQ    $4, BX              // BX = high nibble (raw, 0..15)
	ANDQ    $0x0F, AX           // AX = low nibble (run, 0..15)
	LEAQ    -1(AX), CX
	CMPQ    CX, $1
	JBE     pFastExtRun         // run == 1 or 2 -> extended run (raw=0, run=highNibble+16*run)

	MOVQ  AX, CX                // CX = run (0 or 3..15)
	TESTQ BX, BX
	JZ    pFastRun

	// Decode all raw (1..15) bytes in one 128-bit SIMD op; update dp from last raw byte.
	MOVBQZX -1(SI)(BX*1), AX
	MOVBQZX (R15)(AX*1), R12
	VMOVDQU (SI), X0
	VPAND   X14, X0, X1
	VPSUBB  X1, X15, X1
	VPSRLW  $1, X0, X2
	VPAND   X13, X2, X2
	VPXOR   X1, X2, X2
	VPADDB  (R9), X2, X2
	VMOVDQU X2, (DI)
	ADDQ    BX, SI
	ADDQ    BX, DI
	ADDQ    BX, R9
	JMP     pFastRun

pFastExtRun:
	SHLQ $4, AX                 // 16 (for run==1) or 32 (for run==2)
	LEAQ (BX)(AX*1), CX         // CX = extended run (16..47)

pFastRun:
	TESTQ CX, CX
	JZ    pFastLoop

	TESTQ R12, R12
	JNZ   pFastRunNZ

	// dp == 0: 16B / 32B / 48B copy (guaranteed in bounds since DI+raw+48 <= rowEnd)
	CMPQ CX, $16
	JA   pFastRunZLong
	VMOVDQU (R9), X0
	VMOVDQU X0, (DI)
	ADDQ CX, DI
	ADDQ CX, R9
	JMP  pFastLoop

pFastRunZLong:
	CMPQ CX, $32
	JA   pFastRunZ48
	VMOVDQU (R9), Y0
	VMOVDQU Y0, (DI)
	ADDQ CX, DI
	ADDQ CX, R9
	JMP  pFastLoop

pFastRunZ48:
	VMOVDQU (R9), Y0
	VMOVDQU 32(R9), X1
	VMOVDQU Y0, (DI)
	VMOVDQU X1, 32(DI)
	ADDQ CX, DI
	ADDQ CX, R9
	JMP  pFastLoop

pFastRunNZ:
	VMOVQ        R12, X3
	VPBROADCASTB X3, Y3
	CMPQ CX, $16
	JA   pFastRunNZLong
	VPADDB  (R9), X3, X0
	VMOVDQU X0, (DI)
	ADDQ CX, DI
	ADDQ CX, R9
	JMP  pFastLoop

pFastRunNZLong:
	CMPQ CX, $32
	JA   pFastRunNZ48
	VPADDB  (R9), Y3, Y0
	VMOVDQU Y0, (DI)
	ADDQ CX, DI
	ADDQ CX, R9
	JMP  pFastLoop

pFastRunNZ48:
	VPADDB  (R9), Y3, Y0
	VPADDB  32(R9), X3, X1
	VMOVDQU Y0, (DI)
	VMOVDQU X1, 32(DI)
	ADDQ CX, DI
	ADDQ CX, R9
	JMP  pFastLoop

	// Safe tail loop for last 64 pixels of each scanline or last 17 bytes of src.
pTailLoop:
	CMPQ DI, R13
	JAE  pRowDone
	CMPQ SI, R8
	JAE  pErrShort

	MOVBQZX (SI), AX
	INCQ    SI
	MOVWLZX (R14)(AX*2), BX
	MOVQ    BX, CX
	ANDQ    $0xFF, CX           // run
	SHRQ    $8, BX              // raw

	LEAQ (DI)(BX*1), AX
	ADDQ CX, AX
	CMPQ AX, R13
	JA   pErrTooMany

	LEAQ (SI)(BX*1), DX
	CMPQ DX, R8
	JA   pErrShort

	TESTQ BX, BX
	JZ    pTailRun

	MOVBQZX -1(SI)(BX*1), AX
	MOVBQZX (R15)(AX*1), R12

	LEAQ 16(DI), AX
	CMPQ AX, R13
	JA   pRawScalar
	LEAQ 16(SI), AX
	CMPQ AX, R8
	JA   pRawScalar

	VMOVDQU (SI), X0
	VPAND   X14, X0, X1
	VPSUBB  X1, X15, X1
	VPSRLW  $1, X0, X2
	VPAND   X13, X2, X2
	VPXOR   X1, X2, X2
	VPADDB  (R9), X2, X2
	VMOVDQU X2, (DI)
	ADDQ    BX, SI
	ADDQ    BX, DI
	ADDQ    BX, R9
	JMP     pTailRun

pRawScalar:
	XORQ AX, AX
pRawScalarLoop:
	MOVBQZX (SI)(AX*1), DX
	MOVBQZX (R15)(DX*1), DX
	ADDB    (R9)(AX*1), DX
	MOVB    DX, (DI)(AX*1)
	INCQ    AX
	CMPQ    AX, BX
	JB      pRawScalarLoop
	ADDQ BX, SI
	ADDQ BX, DI
	ADDQ BX, R9

pTailRun:
	TESTQ CX, CX
	JZ    pTailLoop

	TESTQ R12, R12
	JNZ   pTailRunNZ

	MOVQ CX, AX
pRunZero16:
	CMPQ AX, $16
	JB   pRunZero8
	VMOVDQU (R9), X0
	VMOVDQU X0, (DI)
	ADDQ $16, R9
	ADDQ $16, DI
	SUBQ $16, AX
	JMP  pRunZero16
pRunZero8:
	CMPQ AX, $8
	JB   pRunZero1
	MOVQ (R9), DX
	MOVQ DX, (DI)
	ADDQ $8, R9
	ADDQ $8, DI
	SUBQ $8, AX
pRunZero1:
	TESTQ AX, AX
	JZ    pTailLoop
	MOVB (R9), DX
	MOVB DX, (DI)
	INCQ R9
	INCQ DI
	DECQ AX
	JNZ  pRunZero1
	JMP  pTailLoop

pTailRunNZ:
	VMOVQ        R12, X3
	VPBROADCASTB X3, Y3
	MOVQ CX, AX
pRunNZ16:
	CMPQ AX, $16
	JB   pRunNZ1
	VPADDB  (R9), X3, X0
	VMOVDQU X0, (DI)
	ADDQ $16, R9
	ADDQ $16, DI
	SUBQ $16, AX
	JMP  pRunNZ16
pRunNZ1:
	TESTQ AX, AX
	JZ    pTailLoop
	MOVB (R9), DX
	ADDB R12, DX
	MOVB DX, (DI)
	INCQ R9
	INCQ DI
	DECQ AX
	JNZ  pRunNZ1
	JMP  pTailLoop

pRowDone:
	DECQ R11
	JNZ  pRowLoop

	SUBQ src+0(FP), SI
	MOVQ SI, ret+56(FP)
	VZEROUPPER
	RET

pDoneZero:
	MOVQ $0, ret+56(FP)
	RET

pErrShort:
	MOVQ $-1, ret+56(FP)
	VZEROUPPER
	RET

pErrTooMany:
	MOVQ $-2, ret+56(FP)
	VZEROUPPER
	RET
