//go:build amd64 && !purego

#include "textflag.h"

DATA ·cNeg32768+0(SB)/4, $-32768
GLOBL ·cNeg32768(SB), RODATA|NOPTR, $4

DATA ·cPos32767+0(SB)/4, $32767
GLOBL ·cPos32767(SB), RODATA|NOPTR, $4

DATA ·cMask16+0(SB)/4, $0x0000FFFF
GLOBL ·cMask16(SB), RODATA|NOPTR, $4

DATA ·cOne16+0(SB)/2, $1
GLOBL ·cOne16(SB), RODATA|NOPTR, $2

DATA ·cTwo16+0(SB)/2, $2
GLOBL ·cTwo16(SB), RODATA|NOPTR, $2

DATA ·permHPrev+0(SB)/4, $0
DATA ·permHPrev+4(SB)/4, $0
DATA ·permHPrev+8(SB)/4, $1
DATA ·permHPrev+12(SB)/4, $2
DATA ·permHPrev+16(SB)/4, $3
DATA ·permHPrev+20(SB)/4, $4
DATA ·permHPrev+24(SB)/4, $5
DATA ·permHPrev+28(SB)/4, $6
GLOBL ·permHPrev(SB), RODATA|NOPTR, $32

DATA ·permENext+0(SB)/4, $1
DATA ·permENext+4(SB)/4, $2
DATA ·permENext+8(SB)/4, $3
DATA ·permENext+12(SB)/4, $4
DATA ·permENext+16(SB)/4, $5
DATA ·permENext+20(SB)/4, $6
DATA ·permENext+24(SB)/4, $7
DATA ·permENext+28(SB)/4, $7
GLOBL ·permENext(SB), RODATA|NOPTR, $32

// func idwtVerticalExMidAVX2(l, h, out *int16, nH, step, vecCols int)
// Performs row 0 and middle rows j=0..nH-2 of idwtVerticalExtrapolate for
// columns [0, vecCols) where vecCols is a positive multiple of 16, preserving
// exact C truncating-toward-zero division by 2 and int16 saturation.
TEXT ·idwtVerticalExMidAVX2(SB), NOSPLIT, $0-48
	MOVQ l+0(FP), SI
	MOVQ h+8(FP), DX
	MOVQ out+16(FP), DI
	MOVQ  nH+24(FP), CX
	TESTQ CX, CX
	JLE   idwtVExDone
	MOVQ  step+32(FP), R8
	MOVQ  vecCols+40(FP), R15
	TESTQ R15, R15
	JLE   idwtVExDone

	SHLQ $1, R8  // R8  = step in bytes
	SHLQ $1, R15 // R15 = vecCols in bytes (multiple of 32)

	VPBROADCASTD ·cNeg32768(SB), Y14
	VPBROADCASTD ·cPos32767(SB), Y15

	// Row 0: out0[x] = clamp16(int(l0[x]) - int(h0[x])) == VPSUBSW
	XORQ AX, AX
row0:
	VMOVDQU (SI)(AX*1), Y0
	VMOVDQU (DX)(AX*1), Y1
	VPSUBSW Y1, Y0, Y0
	VMOVDQU Y0, (DI)(AX*1)
	ADDQ    $32, AX
	CMPQ    AX, R15
	JL      row0

	LEAQ (SI)(R8*1), R9
	MOVQ DX, R10
	LEAQ (DX)(R8*1), R11
	MOVQ DI, R12
	LEAQ (DI)(R8*1), R13
	LEAQ (R13)(R8*1), R14

	MOVQ CX, BX
	DECQ BX // BX = nH - 1
	JLE  done

midRowLoop:
	XORQ AX, AX
midColLoop:
	// First 8 int16s -> int32
	VPMOVSXWD (R10)(AX*1), Y0 // hp0
	VPMOVSXWD (R11)(AX*1), Y1 // hc0
	VPMOVSXWD (R9)(AX*1), Y2  // l0
	VPMOVSXWD (R12)(AX*1), Y3 // pe0

	VPADDD  Y1, Y0, Y4
	VPSRLD  $31, Y4, Y5
	VPADDD  Y5, Y4, Y4
	VPSRAD  $1, Y4, Y4
	VPSUBD  Y4, Y2, Y2
	VPMAXSD Y14, Y2, Y2       // clamp16(x2_0)
	VPMINSD Y15, Y2, Y2

	VPADDD Y2, Y3, Y3
	VPSRLD $31, Y3, Y5
	VPADDD Y5, Y3, Y3
	VPSRAD $1, Y3, Y3
	VPSLLD $1, Y0, Y0
	VPADDD Y3, Y0, Y0

	// Next 8 int16s -> int32 (at AX+16)
	VPMOVSXWD 16(R10)(AX*1), Y6 // hp1
	VPMOVSXWD 16(R11)(AX*1), Y7 // hc1
	VPMOVSXWD 16(R9)(AX*1), Y8  // l1
	VPMOVSXWD 16(R12)(AX*1), Y9 // pe1

	VPADDD  Y7, Y6, Y10
	VPSRLD  $31, Y10, Y11
	VPADDD  Y11, Y10, Y10
	VPSRAD  $1, Y10, Y10
	VPSUBD  Y10, Y8, Y8
	VPMAXSD Y14, Y8, Y8       // clamp16(x2_1)
	VPMINSD Y15, Y8, Y8

	VPADDD Y8, Y9, Y9
	VPSRLD $31, Y9, Y11
	VPADDD Y11, Y9, Y9
	VPSRAD $1, Y9, Y9
	VPSLLD $1, Y6, Y6
	VPADDD Y9, Y6, Y6

	VPACKSSDW Y8, Y2, Y2
	VPERMQ    $0xD8, Y2, Y2
	VMOVDQU   Y2, (R14)(AX*1)

	VPACKSSDW Y6, Y0, Y0
	VPERMQ    $0xD8, Y0, Y0
	VMOVDQU   Y0, (R13)(AX*1)

	ADDQ $32, AX
	CMPQ AX, R15
	JL   midColLoop

	ADDQ R8, R9
	ADDQ R8, R10
	ADDQ R8, R11
	ADDQ R8, R12
	ADDQ R8, R12
	ADDQ R8, R13
	ADDQ R8, R13
	ADDQ R8, R14
	ADDQ R8, R14
	DECQ BX
	JNZ  midRowLoop

done:
	VZEROUPPER
idwtVExDone:
	RET

// func idwtHorizExAVX2(low, high, dst *int16, rows, nL, nH int)
// Exact horizontal reduce-extrapolate IDWT over rows rows for:
//   Level 3: (nL=9,  nH=8,  step=17)
//   Level 2: (nL=17, nH=16, step=33)
//   Level 1: (nL=33, nH=31, step=64)
// Preserves exact C truncating-toward-zero division by 2 and int16 clamping,
// with zero out-of-bounds reads or writes.
TEXT ·idwtHorizExAVX2(SB), NOSPLIT, $0-48
	MOVQ low+0(FP), SI
	MOVQ high+8(FP), DX
	MOVQ dst+16(FP), DI
	MOVQ  rows+24(FP), CX
	TESTQ CX, CX
	JLE   exHorizDone
	MOVQ  nH+40(FP), AX
	CMPQ  AX, $31
	JE    exHorizValid
	CMPQ  AX, $16
	JE    exHorizValid
	CMPQ  AX, $8
	JNE   exHorizDone

exHorizValid:
	VPBROADCASTD ·cNeg32768(SB), Y14
	VPBROADCASTD ·cPos32767(SB), Y15
	VMOVDQU      ·permHPrev(SB), Y13
	VMOVDQU      ·permENext(SB), Y12
	VPBROADCASTD ·cMask16(SB), Y11

	MOVQ $-32768, R11
	MOVQ $32767, R12

	CMPQ AX, $31
	JE   exHoriz31
	CMPQ AX, $16
	JE   exHoriz16

	// Level 3: nL=9 (18B), nH=8 (16B), step=17 (34B)
exHoriz8Loop:
	VPMOVSXWD (SI), Y0
	VPMOVSXWD (DX), Y1
	VPERMD    Y1, Y13, Y2      // hPrev = [h0, h0, h1..h6]
	VPADDD    Y1, Y2, Y3
	VPSRLD    $31, Y3, Y4
	VPADDD    Y4, Y3, Y3
	VPSRAD    $1, Y3, Y3
	VPSUBD    Y3, Y0, Y3
	VPMAXSD   Y14, Y3, Y3
	VPMINSD   Y15, Y3, Y3      // Y3 = even[0..7]

	VPERMD    Y3, Y12, Y4      // [even[1..7], even[7]]
	VPADDD    Y4, Y3, Y5
	VPSRLD    $31, Y5, Y6
	VPADDD    Y6, Y5, Y5
	VPSRAD    $1, Y5, Y5
	VPSLLD    $1, Y1, Y1
	VPADDD    Y1, Y5, Y5
	VPMAXSD   Y14, Y5, Y5
	VPMINSD   Y15, Y5, Y5      // Y5 = odd[0..6] (lane 7 overwritten below)

	VPAND     Y11, Y3, Y3
	VPSLLD    $16, Y5, Y5
	VPOR      Y5, Y3, Y3
	VMOVDQU   Y3, (DI)

	// Tail: dst[16] = x0 = clamp16(low[8] - high[7]); dst[15] = clamp16((x0+dst[14])/2 + 2*high[7])
	MOVWQSX 16(SI), R8         // low[8]
	MOVWQSX 14(DX), R9         // high[7]
	MOVWQSX 28(DI), R10        // x2 = even[7]
	SUBQ    R9, R8             // low[8] - high[7]
	CMPQ    R8, R11
	CMOVQLT  R11, R8
	CMPQ    R8, R12
	CMOVQGT  R12, R8            // R8 = x0
	MOVW    R8, 32(DI)

	ADDQ    R10, R8            // x0 + x2
	MOVQ    R8, BX
	SHRQ    $63, BX
	ADDQ    BX, R8
	SARQ    $1, R8             // truncDiv2(x0 + x2)
	LEAQ    (R8)(R9*2), R8     // + 2*high[7]
	CMPQ    R8, R11
	CMOVQLT  R11, R8
	CMPQ    R8, R12
	CMOVQGT  R12, R8
	MOVW    R8, 30(DI)

	ADDQ $18, SI
	ADDQ $16, DX
	ADDQ $34, DI
	DECQ CX
	JNZ  exHoriz8Loop
	VZEROUPPER
	RET

	// Level 2: nL=17 (34B), nH=16 (32B), step=33 (66B)
exHoriz16:
exHoriz16Loop:
	// Chunk 0 (cols 0..7)
	VPMOVSXWD (SI), Y0
	VPMOVSXWD (DX), Y1
	VPERMD    Y1, Y13, Y2
	VPADDD    Y1, Y2, Y3
	VPSRLD    $31, Y3, Y4
	VPADDD    Y4, Y3, Y3
	VPSRAD    $1, Y3, Y3
	VPSUBD    Y3, Y0, Y3
	VPMAXSD   Y14, Y3, Y3
	VPMINSD   Y15, Y3, Y3      // Y3 = even[0..7]

	// Chunk 1 (cols 8..15)
	VPMOVSXWD 16(SI), Y4
	VPMOVSXWD 16(DX), Y5
	VPMOVSXWD 14(DX), Y6       // hPrev = high[7..14]
	VPADDD    Y5, Y6, Y7
	VPSRLD    $31, Y7, Y8
	VPADDD    Y8, Y7, Y7
	VPSRAD    $1, Y7, Y7
	VPSUBD    Y7, Y4, Y7
	VPMAXSD   Y14, Y7, Y7
	VPMINSD   Y15, Y7, Y7      // Y7 = even[8..15]

	// Finish chunk 0
	VPERM2I128 $0x21, Y7, Y3, Y8
	VPALIGNR   $4, Y3, Y8, Y8
	VPADDD     Y8, Y3, Y9
	VPSRLD     $31, Y9, Y10
	VPADDD     Y10, Y9, Y9
	VPSRAD     $1, Y9, Y9
	VPSLLD     $1, Y1, Y1
	VPADDD     Y1, Y9, Y9
	VPMAXSD    Y14, Y9, Y9
	VPMINSD    Y15, Y9, Y9
	VPAND      Y11, Y3, Y3
	VPSLLD     $16, Y9, Y9
	VPOR       Y9, Y3, Y3
	VMOVDQU    Y3, (DI)

	// Finish chunk 1 (lane 7 odd overwritten below)
	VPERMD  Y7, Y12, Y8
	VPADDD  Y8, Y7, Y9
	VPSRLD  $31, Y9, Y10
	VPADDD  Y10, Y9, Y9
	VPSRAD  $1, Y9, Y9
	VPSLLD  $1, Y5, Y5
	VPADDD  Y5, Y9, Y9
	VPMAXSD Y14, Y9, Y9
	VPMINSD Y15, Y9, Y9
	VPAND   Y11, Y7, Y7
	VPSLLD  $16, Y9, Y9
	VPOR    Y9, Y7, Y7
	VMOVDQU Y7, 32(DI)

	// Tail: dst[32] = x0 = clamp16(low[16] - high[15]); dst[31] = clamp16((x0+dst[30])/2 + 2*high[15])
	MOVWQSX 32(SI), R8
	MOVWQSX 30(DX), R9
	MOVWQSX 60(DI), R10
	SUBQ    R9, R8
	CMPQ    R8, R11
	CMOVQLT  R11, R8
	CMPQ    R8, R12
	CMOVQGT  R12, R8
	MOVW    R8, 64(DI)

	ADDQ    R10, R8
	MOVQ    R8, BX
	SHRQ    $63, BX
	ADDQ    BX, R8
	SARQ    $1, R8
	LEAQ    (R8)(R9*2), R8
	CMPQ    R8, R11
	CMOVQLT  R11, R8
	CMPQ    R8, R12
	CMOVQGT  R12, R8
	MOVW    R8, 62(DI)

	ADDQ $34, SI
	ADDQ $32, DX
	ADDQ $66, DI
	DECQ CX
	JNZ  exHoriz16Loop
	VZEROUPPER
	RET

	// Level 1: nL=33 (66B), nH=31 (62B), step=64 (128B)
exHoriz31:
exHoriz31Loop:
	// Chunk 0 (cols 0..7)
	VPMOVSXWD (SI), Y0
	VPMOVSXWD (DX), Y1
	VPERMD    Y1, Y13, Y2
	VPADDD    Y1, Y2, Y3
	VPSRLD    $31, Y3, Y4
	VPADDD    Y4, Y3, Y3
	VPSRAD    $1, Y3, Y3
	VPSUBD    Y3, Y0, Y3
	VPMAXSD   Y14, Y3, Y3
	VPMINSD   Y15, Y3, Y3      // Y3 = even[0..7]

	// Chunk 1 (cols 8..15)
	VPMOVSXWD 16(SI), Y4
	VPMOVSXWD 16(DX), Y5
	VPMOVSXWD 14(DX), Y6
	VPADDD    Y5, Y6, Y7
	VPSRLD    $31, Y7, Y8
	VPADDD    Y8, Y7, Y7
	VPSRAD    $1, Y7, Y7
	VPSUBD    Y7, Y4, Y7
	VPMAXSD   Y14, Y7, Y7
	VPMINSD   Y15, Y7, Y7      // Y7 = even[8..15]

	// Finish chunk 0 -> dst[0..15]
	VPERM2I128 $0x21, Y7, Y3, Y8
	VPALIGNR   $4, Y3, Y8, Y8
	VPADDD     Y8, Y3, Y9
	VPSRLD     $31, Y9, Y10
	VPADDD     Y10, Y9, Y9
	VPSRAD     $1, Y9, Y9
	VPSLLD     $1, Y1, Y1
	VPADDD     Y1, Y9, Y9
	VPMAXSD    Y14, Y9, Y9
	VPMINSD    Y15, Y9, Y9
	VPAND      Y11, Y3, Y3
	VPSLLD     $16, Y9, Y9
	VPOR       Y9, Y3, Y3
	VMOVDQU    Y3, (DI)

	// Chunk 2 (cols 16..23)
	VPMOVSXWD 32(SI), Y0
	VPMOVSXWD 32(DX), Y1
	VPMOVSXWD 30(DX), Y2
	VPADDD    Y1, Y2, Y3
	VPSRLD    $31, Y3, Y4
	VPADDD    Y4, Y3, Y3
	VPSRAD    $1, Y3, Y3
	VPSUBD    Y3, Y0, Y3
	VPMAXSD   Y14, Y3, Y3
	VPMINSD   Y15, Y3, Y3      // Y3 = even[16..23]

	// Finish chunk 1 -> dst[16..31]
	VPERM2I128 $0x21, Y3, Y7, Y8
	VPALIGNR   $4, Y7, Y8, Y8
	VPADDD     Y8, Y7, Y9
	VPSRLD     $31, Y9, Y10
	VPADDD     Y10, Y9, Y9
	VPSRAD     $1, Y9, Y9
	VPSLLD     $1, Y5, Y5
	VPADDD     Y5, Y9, Y9
	VPMAXSD    Y14, Y9, Y9
	VPMINSD    Y15, Y9, Y9
	VPAND      Y11, Y7, Y7
	VPSLLD     $16, Y9, Y9
	VPOR       Y9, Y7, Y7
	VMOVDQU    Y7, 32(DI)

	// Chunk 3 (cols 24..30; strictly inside high[0..30] & low[0..32])
	VPMOVSXWD 48(SI), Y4       // low[24..31]
	VPMOVSXWD 46(DX), Y6       // hPrev = high[23..30]
	VPERMD    Y6, Y12, Y5      // hCur  = [high[24..30], high[30]]
	VPADDD    Y5, Y6, Y7
	VPSRLD    $31, Y7, Y8
	VPADDD    Y8, Y7, Y7
	VPSRAD    $1, Y7, Y7
	VPSUBD    Y7, Y4, Y7
	VPMAXSD   Y14, Y7, Y7
	VPMINSD   Y15, Y7, Y7      // Y7[0..6] = even[24..30]

	// Finish chunk 2 -> dst[32..47]
	VPERM2I128 $0x21, Y7, Y3, Y8
	VPALIGNR   $4, Y3, Y8, Y8
	VPADDD     Y8, Y3, Y9
	VPSRLD     $31, Y9, Y10
	VPADDD     Y10, Y9, Y9
	VPSRAD     $1, Y9, Y9
	VPSLLD     $1, Y1, Y1
	VPADDD     Y1, Y9, Y9
	VPMAXSD    Y14, Y9, Y9
	VPMINSD    Y15, Y9, Y9
	VPAND      Y11, Y3, Y3
	VPSLLD     $16, Y9, Y9
	VPOR       Y9, Y3, Y3
	VMOVDQU    Y3, 64(DI)

	// Finish chunk 3 -> dst[48..63] (dst[61..63] overwritten below)
	VPERMD  Y7, Y12, Y8
	VPADDD  Y8, Y7, Y9
	VPSRLD  $31, Y9, Y10
	VPADDD  Y10, Y9, Y9
	VPSRAD  $1, Y9, Y9
	VPSLLD  $1, Y5, Y5
	VPADDD  Y5, Y9, Y9
	VPMAXSD Y14, Y9, Y9
	VPMINSD Y15, Y9, Y9
	VPAND   Y11, Y7, Y7
	VPSLLD  $16, Y9, Y9
	VPOR    Y9, Y7, Y7
	VMOVDQU Y7, 96(DI)

	// Tail (nL == nH + 2):
	//   hLast = high[30], x2 = dst[60]
	//   x0 = clamp16(low[31] - truncDiv2(hLast))
	//   dst[61] = clamp16(truncDiv2(x0 + x2) + 2*hLast)
	//   dst[62] = x0
	//   dst[63] = clamp16(truncDiv2(x0 + low[32]))
	MOVWQSX 60(DX), R9         // hLast = high[30]
	MOVQ    R9, AX
	MOVQ    AX, BX
	SHRQ    $63, BX
	ADDQ    BX, AX
	SARQ    $1, AX             // truncDiv2(hLast)
	MOVWQSX 62(SI), R8         // low[31]
	SUBQ    AX, R8             // low[31] - hLast/2
	CMPQ    R8, R11
	CMOVQLT  R11, R8
	CMPQ    R8, R12
	CMOVQGT  R12, R8            // R8 = x0
	MOVW    R8, 124(DI)        // dst[62] = x0

	MOVWQSX 120(DI), R10       // x2 = dst[60]
	LEAQ    (R8)(R10*1), AX    // x0 + x2
	MOVQ    AX, BX
	SHRQ    $63, BX
	ADDQ    BX, AX
	SARQ    $1, AX             // truncDiv2(x0 + x2)
	LEAQ    (AX)(R9*2), AX     // + 2*hLast
	CMPQ    AX, R11
	CMOVQLT  R11, AX
	CMPQ    AX, R12
	CMOVQGT  R12, AX
	MOVW    AX, 122(DI)        // dst[61]

	MOVWQSX 64(SI), AX         // low[32]
	ADDQ    R8, AX             // x0 + low[32]
	MOVQ    AX, BX
	SHRQ    $63, BX
	ADDQ    BX, AX
	SARQ    $1, AX             // truncDiv2(x0 + low[32])
	CMPQ    AX, R11
	CMOVQLT  R11, AX
	CMPQ    AX, R12
	CMOVQGT  R12, AX
	MOVW    AX, 126(DI)        // dst[63]

	ADDQ $66, SI
	ADDQ $62, DX
	ADDQ $128, DI
	DECQ CX
	JNZ  exHoriz31Loop
	VZEROUPPER
exHorizDone:
	RET

// func extractSignsAVX2(src *int16, dst *byte, n int)
// Encodes n int16 values (n must be a positive multiple of 32) into compact
// sign bytes: 0 -> 0, >0 -> 1, <0 -> 2.
TEXT ·extractSignsAVX2(SB), NOSPLIT, $0-24
	MOVQ src+0(FP), SI
	MOVQ dst+8(FP), DI
	MOVQ n+16(FP), CX
	CMPQ CX, $32
	JL   signsDone

	SHRQ         $5, CX // 32 int16s -> 32 bytes per iter
	VPXOR        Y13, Y13, Y13
	VPBROADCASTW ·cOne16(SB), Y14
	VPBROADCASTW ·cTwo16(SB), Y15

loopSigns:
	VMOVDQU   (SI), Y0
	VMOVDQU   32(SI), Y1
	VPCMPGTW  Y13, Y0, Y2 // Y0 > 0
	VPCMPGTW  Y0, Y13, Y3 // 0 > Y0 (Y0 < 0)
	VPAND     Y14, Y2, Y2
	VPAND     Y15, Y3, Y3
	VPOR      Y3, Y2, Y2
	VPCMPGTW  Y13, Y1, Y4 // Y1 > 0
	VPCMPGTW  Y1, Y13, Y5 // 0 > Y1 (Y1 < 0)
	VPAND     Y14, Y4, Y4
	VPAND     Y15, Y5, Y5
	VPOR      Y5, Y4, Y4
	VPACKUSWB Y4, Y2, Y2
	VPERMQ    $0xD8, Y2, Y2
	VMOVDQU   Y2, (DI)
	ADDQ      $64, SI
	ADDQ      $32, DI
	DECQ      CX
	JNZ       loopSigns

	VZEROUPPER
signsDone:
	RET

// func shlInt16AVX2(buf *int16, n16 int, shift uint64)
// Shifts n16*16 int16 elements left by shift in place.
TEXT ·shlInt16AVX2(SB), NOSPLIT, $0-24
	MOVQ  buf+0(FP), DI
	MOVQ  n16+8(FP), CX
	TESTQ CX, CX
	JLE   shlRet
	VMOVQ shift+16(FP), X4

	CMPQ CX, $4
	JB   shlTail

shlLoop4:
	VMOVDQU (DI), Y0
	VMOVDQU 32(DI), Y1
	VMOVDQU 64(DI), Y2
	VMOVDQU 96(DI), Y3
	VPSLLW  X4, Y0, Y0
	VPSLLW  X4, Y1, Y1
	VPSLLW  X4, Y2, Y2
	VPSLLW  X4, Y3, Y3
	VMOVDQU Y0, (DI)
	VMOVDQU Y1, 32(DI)
	VMOVDQU Y2, 64(DI)
	VMOVDQU Y3, 96(DI)
	ADDQ    $128, DI
	SUBQ    $4, CX
	CMPQ    CX, $4
	JAE     shlLoop4

shlTail:
	TESTQ CX, CX
	JZ    shlDone
shlLoop1:
	VMOVDQU (DI), Y0
	VPSLLW  X4, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ    $32, DI
	DECQ    CX
	JNZ     shlLoop1

shlDone:
	VZEROUPPER
shlRet:
	RET

// func addSaturateInt16AVX2(buf, cur *int16, n int)
// Computes v = clamp16(int(buf[i]) + int(cur[i])); buf[i], cur[i] = v, v
// for n int16 elements (n must be a positive multiple of 64) using VPADDSW.
TEXT ·addSaturateInt16AVX2(SB), NOSPLIT, $0-24
	MOVQ buf+0(FP), SI
	MOVQ cur+8(FP), DI
	MOVQ n+16(FP), CX
	CMPQ CX, $64
	JL   satAddDone

	SHRQ $6, CX // 64 int16s (128 bytes) per iter
loopSatAdd:
	VMOVDQU (SI), Y0
	VMOVDQU 32(SI), Y1
	VMOVDQU 64(SI), Y2
	VMOVDQU 96(SI), Y3
	VPADDSW (DI), Y0, Y0
	VPADDSW 32(DI), Y1, Y1
	VPADDSW 64(DI), Y2, Y2
	VPADDSW 96(DI), Y3, Y3
	VMOVDQU Y0, (SI)
	VMOVDQU Y1, 32(SI)
	VMOVDQU Y2, 64(SI)
	VMOVDQU Y3, 96(SI)
	VMOVDQU Y0, (DI)
	VMOVDQU Y1, 32(DI)
	VMOVDQU Y2, 64(DI)
	VMOVDQU Y3, 96(DI)
	ADDQ    $128, SI
	ADDQ    $128, DI
	DECQ    CX
	JNZ     loopSatAdd

	VZEROUPPER
satAddDone:
	RET
