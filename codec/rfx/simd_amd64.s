//go:build amd64 && !purego

#include "textflag.h"

DATA ·c4096+0(SB)/4, $4096
GLOBL ·c4096(SB), RODATA|NOPTR, $4

DATA ·cHalf+0(SB)/4, $1048576
GLOBL ·cHalf(SB), RODATA|NOPTR, $4

DATA ·c91916+0(SB)/4, $91916
GLOBL ·c91916(SB), RODATA|NOPTR, $4

DATA ·c22527+0(SB)/4, $22527
GLOBL ·c22527(SB), RODATA|NOPTR, $4

DATA ·c46819+0(SB)/4, $46819
GLOBL ·c46819(SB), RODATA|NOPTR, $4

DATA ·c115992+0(SB)/4, $115992
GLOBL ·c115992(SB), RODATA|NOPTR, $4

DATA ·c255+0(SB)/4, $255
GLOBL ·c255(SB), RODATA|NOPTR, $4

DATA ·cAlpha+0(SB)/4, $0xFF000000
GLOBL ·cAlpha(SB), RODATA|NOPTR, $4

DATA ·cOne32+0(SB)/4, $1
GLOBL ·cOne32(SB), RODATA|NOPTR, $4

DATA ·cMask16+0(SB)/4, $0x0000FFFF
GLOBL ·cMask16(SB), RODATA|NOPTR, $4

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

// func yCbCrToRGBAAVX2(y, cb, cr *int16, out *byte)
// Processes 8 pixels per iteration (512 iterations = 4096 pixels), bit-exact with yCbCrToRGBAGo.
TEXT ·yCbCrToRGBAAVX2(SB), NOSPLIT, $0-32
	MOVQ y+0(FP), SI
	MOVQ cb+8(FP), DX
	MOVQ cr+16(FP), CX
	MOVQ out+24(FP), DI

	VPBROADCASTD ·c4096(SB), Y8
	VPBROADCASTD ·cHalf(SB), Y9
	VPBROADCASTD ·c91916(SB), Y10
	VPBROADCASTD ·c22527(SB), Y11
	VPBROADCASTD ·c46819(SB), Y12
	VPBROADCASTD ·c115992(SB), Y13
	VPBROADCASTD ·c255(SB), Y14
	VPBROADCASTD ·cAlpha(SB), Y15
	VPXOR        Y7, Y7, Y7

	MOVQ $512, AX
loop:
	VPMOVSXWD (SI), Y0
	VPMOVSXWD (DX), Y1
	VPMOVSXWD (CX), Y2

	// Y = ((int32(y) + 4096) << 16) + (1 << 20)
	VPADDD Y8, Y0, Y0
	VPSLLD $16, Y0, Y0
	VPADDD Y9, Y0, Y0

	// R = clamp0_255((Y + Cr*91916) >> 21)
	VPMULLD Y10, Y2, Y3
	VPADDD  Y0, Y3, Y3
	VPSRAD  $21, Y3, Y3
	VPMAXSD Y7, Y3, Y3
	VPMINSD Y14, Y3, Y3

	// G = clamp0_255((Y - Cb*22527 - Cr*46819) >> 21)
	VPMULLD Y11, Y1, Y4
	VPMULLD Y12, Y2, Y5
	VPSUBD  Y4, Y0, Y4
	VPSUBD  Y5, Y4, Y4
	VPSRAD  $21, Y4, Y4
	VPMAXSD Y7, Y4, Y4
	VPMINSD Y14, Y4, Y4

	// B = clamp0_255((Y + Cb*115992) >> 21)
	VPMULLD Y13, Y1, Y5
	VPADDD  Y0, Y5, Y5
	VPSRAD  $21, Y5, Y5
	VPMAXSD Y7, Y5, Y5
	VPMINSD Y14, Y5, Y5

	// Pack RGBA: R | (G<<8) | (B<<16) | 0xFF000000
	VPSLLD  $8, Y4, Y4
	VPSLLD  $16, Y5, Y5
	VPOR    Y4, Y3, Y3
	VPOR    Y15, Y5, Y5
	VPOR    Y5, Y3, Y3
	VMOVDQU Y3, (DI)

	ADDQ $16, SI
	ADDQ $16, DX
	ADDQ $16, CX
	ADDQ $32, DI
	DECQ AX
	JNZ  loop

	VZEROUPPER
	RET

// func shlInt16AVX2(buf *int16, n int, shift uint64)
// Shifts n int16 elements left by shift (n must be a positive multiple of 64).
TEXT ·shlInt16AVX2(SB), NOSPLIT, $0-24
	MOVQ  buf+0(FP), DI
	MOVQ  n+8(FP), CX
	CMPQ  CX, $64
	JL    shlDone
	VMOVQ shift+16(FP), X4

	SHRQ $6, CX // 64 int16s (128 bytes) per iteration
loop:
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
	DECQ    CX
	JNZ     loop

	VZEROUPPER
shlDone:
	RET

// func idwtVerticalAVX2(lDst, hDst, out *int16, sw int)
// Exact row-major vertical 5/3 IDWT for sw in {8, 16, 32} (tw = 2*sw in {16, 32, 64}).
// All tw values are exact multiples of 16 int16s (32 bytes = 2x8 int32 vectors).
TEXT ·idwtVerticalAVX2(SB), NOSPLIT, $0-32
	MOVQ lDst+0(FP), SI
	MOVQ hDst+8(FP), DX
	MOVQ  out+16(FP), DI
	MOVQ  sw+24(FP), CX
	CMPQ  CX, $32
	JE    idwtVValid
	CMPQ  CX, $16
	JE    idwtVValid
	CMPQ  CX, $8
	JNE   idwtVDone
idwtVValid:

	// twBytes = 2 * sw * 2 = sw * 4
	MOVQ CX, R8
	SHLQ $2, R8 // R8 = row stride in bytes (32, 64, or 128)

	VPBROADCASTD ·cOne32(SB), Y15

	// Row 0: out0[x] = int16(l0[x] - h0[x])
	XORQ AX, AX
row0:
	VMOVDQU (SI)(AX*1), Y0
	VMOVDQU (DX)(AX*1), Y1
	VPSUBW  Y1, Y0, Y0
	VMOVDQU Y0, (DI)(AX*1)
	ADDQ    $32, AX
	CMPQ    AX, R8
	JL      row0

	LEAQ (SI)(R8*1), R9
	MOVQ DX, R10
	LEAQ (DX)(R8*1), R11
	MOVQ DI, R12
	LEAQ (DI)(R8*1), R13
	LEAQ (R13)(R8*1), R14

	MOVQ CX, BX
	DECQ BX // BX = sw - 1
	JZ   lastRow

midRowLoop:
	XORQ AX, AX
midColLoop:
	// First 8 int16s -> int32
	VPMOVSXWD (R10)(AX*1), Y0 // hp0
	VPMOVSXWD (R11)(AX*1), Y1 // hc0
	VPMOVSXWD (R9)(AX*1), Y2  // l0
	VPMOVSXWD (R12)(AX*1), Y3 // pe0

	VPADDD Y1, Y0, Y4        // hp0 + hc0
	VPADDD Y15, Y4, Y4       // + 1
	VPSRAD $1, Y4, Y4        // >> 1
	VPSUBD Y4, Y2, Y2        // next0 = l0 - ((hp0+hc0+1)>>1)
	VPSLLD $16, Y2, Y2       // sign-extend low 16 bits (exact int16 cast)
	VPSRAD $16, Y2, Y2

	VPADDD Y2, Y3, Y3        // pe0 + next0
	VPSRAD $1, Y3, Y3        // >> 1
	VPSLLD $1, Y0, Y0        // hp0 << 1
	VPADDD Y3, Y0, Y0        // odd0 = (hp0<<1) + ((pe0+next0)>>1)
	VPSLLD $16, Y0, Y0       // sign-extend low 16 bits for lossless VPACKSSDW
	VPSRAD $16, Y0, Y0

	// Next 8 int16s -> int32 (at AX+16)
	VPMOVSXWD 16(R10)(AX*1), Y5 // hp1
	VPMOVSXWD 16(R11)(AX*1), Y6 // hc1
	VPMOVSXWD 16(R9)(AX*1), Y7  // l1
	VPMOVSXWD 16(R12)(AX*1), Y8 // pe1

	VPADDD Y6, Y5, Y9
	VPADDD Y15, Y9, Y9
	VPSRAD $1, Y9, Y9
	VPSUBD Y9, Y7, Y7        // next1
	VPSLLD $16, Y7, Y7
	VPSRAD $16, Y7, Y7

	VPADDD Y7, Y8, Y8
	VPSRAD $1, Y8, Y8
	VPSLLD $1, Y5, Y5
	VPADDD Y8, Y5, Y5        // odd1
	VPSLLD $16, Y5, Y5
	VPSRAD $16, Y5, Y5

	// Pack 16 even int16s and 16 odd int16s
	VPACKSSDW Y7, Y2, Y2
	VPERMQ    $0xD8, Y2, Y2
	VMOVDQU   Y2, (R14)(AX*1)

	VPACKSSDW Y5, Y0, Y0
	VPERMQ    $0xD8, Y0, Y0
	VMOVDQU   Y0, (R13)(AX*1)

	ADDQ $32, AX
	CMPQ AX, R8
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

lastRow:
	XORQ AX, AX
lastColLoop:
	VMOVDQU (R10)(AX*1), Y0
	VMOVDQU (R12)(AX*1), Y1
	VPSLLW  $1, Y0, Y0
	VPADDW  Y1, Y0, Y0
	VMOVDQU Y0, (R13)(AX*1)
	ADDQ    $32, AX
	CMPQ    AX, R8
	JL      lastColLoop

	VZEROUPPER
idwtVDone:
	RET

// func idwtHorizRowsAVX2(low, high, dst *int16, sw int)
// Exact horizontal 5/3 IDWT over all sw rows for sw in {8, 16, 32}.
// Each row maps sw low + sw high int16s -> 2*sw interleaved int16s in dst.
TEXT ·idwtHorizRowsAVX2(SB), NOSPLIT, $0-32
	MOVQ low+0(FP), SI
	MOVQ high+8(FP), DX
	MOVQ dst+16(FP), DI
	MOVQ sw+24(FP), CX
	CMPQ CX, $32
	JE   horizValid
	CMPQ CX, $16
	JE   horizValid
	CMPQ CX, $8
	JNE  idwtHDone

horizValid:
	VPBROADCASTD ·cOne32(SB), Y15
	VPBROADCASTD ·cMask16(SB), Y14
	VMOVDQU      ·permHPrev(SB), Y13
	VMOVDQU      ·permENext(SB), Y12

	CMPQ CX, $32
	JE   horiz32
	CMPQ CX, $16
	JE   horiz16

	// sw == 8 (8 rows: 16B low/high -> 32B dst)
horiz8Loop:
	VPMOVSXWD (SI), Y0
	VPMOVSXWD (DX), Y1
	VPERMD    Y1, Y13, Y2      // hPrev = [h0, h0, h1..h6]
	VPADDD    Y1, Y2, Y3
	VPADDD    Y15, Y3, Y3
	VPSRAD    $1, Y3, Y3
	VPSUBD    Y3, Y0, Y3       // even = low - ((hPrev+high+1)>>1)
	VPSLLD    $16, Y3, Y3
	VPSRAD    $16, Y3, Y3

	VPERMD    Y3, Y12, Y4      // eNext = [e1..e7, e7]
	VPADDD    Y4, Y3, Y5
	VPSRAD    $1, Y5, Y5
	VPSLLD    $1, Y1, Y1
	VPADDD    Y1, Y5, Y5       // odd = (high<<1) + ((even+eNext)>>1)

	VPAND     Y14, Y3, Y3
	VPSLLD    $16, Y5, Y5
	VPOR      Y5, Y3, Y3
	VMOVDQU   Y3, (DI)

	ADDQ $16, SI
	ADDQ $16, DX
	ADDQ $32, DI
	DECQ CX
	JNZ  horiz8Loop
	VZEROUPPER
	RET

	// sw == 16 (16 rows: 32B low/high -> 64B dst)
horiz16:
horiz16Loop:
	// Chunk 0 (cols 0..7)
	VPMOVSXWD (SI), Y0
	VPMOVSXWD (DX), Y1
	VPERMD    Y1, Y13, Y2
	VPADDD    Y1, Y2, Y3
	VPADDD    Y15, Y3, Y3
	VPSRAD    $1, Y3, Y3
	VPSUBD    Y3, Y0, Y3
	VPSLLD    $16, Y3, Y3
	VPSRAD    $16, Y3, Y3      // Y3 = even[0..7]

	// Chunk 1 (cols 8..15)
	VPMOVSXWD 16(SI), Y4
	VPMOVSXWD 16(DX), Y5
	VPMOVSXWD 14(DX), Y6       // hPrev = high[7..14]
	VPADDD    Y5, Y6, Y7
	VPADDD    Y15, Y7, Y7
	VPSRAD    $1, Y7, Y7
	VPSUBD    Y7, Y4, Y7
	VPSLLD    $16, Y7, Y7
	VPSRAD    $16, Y7, Y7      // Y7 = even[8..15]

	// Chunk 0 odd & store
	VPERM2I128 $0x21, Y7, Y3, Y8
	VPALIGNR   $4, Y3, Y8, Y8  // [even[1..7], even[8]]
	VPADDD     Y8, Y3, Y9
	VPSRAD     $1, Y9, Y9
	VPSLLD     $1, Y1, Y1
	VPADDD     Y1, Y9, Y9
	VPAND      Y14, Y3, Y3
	VPSLLD     $16, Y9, Y9
	VPOR       Y9, Y3, Y3
	VMOVDQU    Y3, (DI)

	// Chunk 1 odd & store
	VPERMD  Y7, Y12, Y8        // [even[9..15], even[15]]
	VPADDD  Y8, Y7, Y9
	VPSRAD  $1, Y9, Y9
	VPSLLD  $1, Y5, Y5
	VPADDD  Y5, Y9, Y9
	VPAND   Y14, Y7, Y7
	VPSLLD  $16, Y9, Y9
	VPOR    Y9, Y7, Y7
	VMOVDQU Y7, 32(DI)

	ADDQ $32, SI
	ADDQ $32, DX
	ADDQ $64, DI
	DECQ CX
	JNZ  horiz16Loop
	VZEROUPPER
	RET

	// sw == 32 (32 rows: 64B low/high -> 128B dst)
horiz32:
horiz32Loop:
	// Chunk 0 (cols 0..7)
	VPMOVSXWD (SI), Y0
	VPMOVSXWD (DX), Y1
	VPERMD    Y1, Y13, Y2
	VPADDD    Y1, Y2, Y3
	VPADDD    Y15, Y3, Y3
	VPSRAD    $1, Y3, Y3
	VPSUBD    Y3, Y0, Y3
	VPSLLD    $16, Y3, Y3
	VPSRAD    $16, Y3, Y3      // Y3 = even[0..7]

	// Chunk 1 (cols 8..15)
	VPMOVSXWD 16(SI), Y4
	VPMOVSXWD 16(DX), Y5
	VPMOVSXWD 14(DX), Y6
	VPADDD    Y5, Y6, Y7
	VPADDD    Y15, Y7, Y7
	VPSRAD    $1, Y7, Y7
	VPSUBD    Y7, Y4, Y7
	VPSLLD    $16, Y7, Y7
	VPSRAD    $16, Y7, Y7      // Y7 = even[8..15]

	// Finish chunk 0
	VPERM2I128 $0x21, Y7, Y3, Y8
	VPALIGNR   $4, Y3, Y8, Y8
	VPADDD     Y8, Y3, Y9
	VPSRAD     $1, Y9, Y9
	VPSLLD     $1, Y1, Y1
	VPADDD     Y1, Y9, Y9
	VPAND      Y14, Y3, Y3
	VPSLLD     $16, Y9, Y9
	VPOR       Y9, Y3, Y3
	VMOVDQU    Y3, (DI)

	// Chunk 2 (cols 16..23)
	VPMOVSXWD 32(SI), Y0
	VPMOVSXWD 32(DX), Y1
	VPMOVSXWD 30(DX), Y2
	VPADDD    Y1, Y2, Y3
	VPADDD    Y15, Y3, Y3
	VPSRAD    $1, Y3, Y3
	VPSUBD    Y3, Y0, Y3
	VPSLLD    $16, Y3, Y3
	VPSRAD    $16, Y3, Y3      // Y3 = even[16..23]

	// Finish chunk 1
	VPERM2I128 $0x21, Y3, Y7, Y8
	VPALIGNR   $4, Y7, Y8, Y8
	VPADDD     Y8, Y7, Y9
	VPSRAD     $1, Y9, Y9
	VPSLLD     $1, Y5, Y5
	VPADDD     Y5, Y9, Y9
	VPAND      Y14, Y7, Y7
	VPSLLD     $16, Y9, Y9
	VPOR       Y9, Y7, Y7
	VMOVDQU    Y7, 32(DI)

	// Chunk 3 (cols 24..31)
	VPMOVSXWD 48(SI), Y4
	VPMOVSXWD 48(DX), Y5
	VPMOVSXWD 46(DX), Y6
	VPADDD    Y5, Y6, Y7
	VPADDD    Y15, Y7, Y7
	VPSRAD    $1, Y7, Y7
	VPSUBD    Y7, Y4, Y7
	VPSLLD    $16, Y7, Y7
	VPSRAD    $16, Y7, Y7      // Y7 = even[24..31]

	// Finish chunk 2
	VPERM2I128 $0x21, Y7, Y3, Y8
	VPALIGNR   $4, Y3, Y8, Y8
	VPADDD     Y8, Y3, Y9
	VPSRAD     $1, Y9, Y9
	VPSLLD     $1, Y1, Y1
	VPADDD     Y1, Y9, Y9
	VPAND      Y14, Y3, Y3
	VPSLLD     $16, Y9, Y9
	VPOR       Y9, Y3, Y3
	VMOVDQU    Y3, 64(DI)

	// Finish chunk 3
	VPERMD  Y7, Y12, Y8
	VPADDD  Y8, Y7, Y9
	VPSRAD  $1, Y9, Y9
	VPSLLD  $1, Y5, Y5
	VPADDD  Y5, Y9, Y9
	VPAND   Y14, Y7, Y7
	VPSLLD  $16, Y9, Y9
	VPOR    Y9, Y7, Y7
	VMOVDQU Y7, 96(DI)

	ADDQ $64, SI
	ADDQ $64, DX
	ADDQ $128, DI
	DECQ CX
	JNZ  horiz32Loop
	VZEROUPPER
idwtHDone:
	RET
