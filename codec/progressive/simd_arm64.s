//go:build arm64 && !purego

#include "textflag.h"

// func idwtVerticalExMidSIMD(l, h, out *int16, nH, step, vecCols int)
// Performs row 0 and middle rows j=0..nH-2 of idwtVerticalExtrapolate for
// columns [0, vecCols) where vecCols is a positive multiple of 16, preserving
// exact C truncating-toward-zero division by 2 and int16 saturation.
TEXT ·idwtVerticalExMidSIMD(SB), NOSPLIT, $0-48
	MOVD l+0(FP), R0
	MOVD h+8(FP), R1
	MOVD out+16(FP), R2
	MOVD nH+24(FP), R3
	CMP  $0, R3
	BLE  idwtVExDone
	MOVD step+32(FP), R4
	MOVD vecCols+40(FP), R5
	CMP  $16, R5
	BLT  idwtVExDone

	LSL $1, R4, R4 // step in bytes
	LSL $1, R5, R5 // vecCols in bytes (multiple of 32)

	// Row 0: out0[x] = clamp16(int(l0[x]) - int(h0[x])) == SQSUB .8H
	MOVD R0, R6
	MOVD R1, R7
	MOVD R2, R8
	MOVD R5, R9
row0:
	VLD1.P 32(R6), [V0.H8, V1.H8]
	VLD1.P 32(R7), [V2.H8, V3.H8]
	VSQSUB V2.H8, V0.H8, V0.H8
	VSQSUB V3.H8, V1.H8, V1.H8
	VST1.P [V0.H8, V1.H8], 32(R8)
	SUBS   $32, R9, R9
	BGT    row0

	SUBS $1, R3, R3 // R3 = nH - 1
	BLE  idwtVExDone

	ADD R4, R0, R10     // lRow = l + step
	MOVD R1, R11        // hPrev = h
	ADD R4, R1, R12     // hCur = h + step
	MOVD R2, R13        // prevEven = out
	ADD R4, R2, R14     // oddRow = out + step
	ADD R4, R14, R15    // nextEven = out + 2*step

midRowLoop:
	MOVD R10, R6
	MOVD R11, R7
	MOVD R12, R8
	MOVD R13, R16
	MOVD R14, R17
	MOVD R15, R19
	MOVD R5, R9

midColLoop:
	// Process 8 int16s (cols x..x+7)
	VLD1.P 16(R7), [V0.H8]  // hp
	VLD1.P 16(R8), [V1.H8]  // hc
	VLD1.P 16(R6), [V2.H8]  // l
	VLD1.P 16(R16), [V3.H8] // pe

	VSSHLL  $0, V0.H4, V4.S4  // hp lo
	VSSHLL2 $0, V0.H8, V5.S4  // hp hi
	VSSHLL  $0, V1.H4, V6.S4  // hc lo
	VSSHLL2 $0, V1.H8, V7.S4  // hc hi
	VSSHLL  $0, V2.H4, V16.S4 // l lo
	VSSHLL2 $0, V2.H8, V17.S4 // l hi
	VSSHLL  $0, V3.H4, V18.S4 // pe lo
	VSSHLL2 $0, V3.H8, V19.S4 // pe hi

	// x2 = clamp16(l - truncDiv2(hp + hc))
	VADD  V6.S4, V4.S4, V20.S4
	VADD  V7.S4, V5.S4, V21.S4
	VUSHR $31, V20.S4, V22.S4
	VUSHR $31, V21.S4, V23.S4
	VADD  V22.S4, V20.S4, V20.S4
	VADD  V23.S4, V21.S4, V21.S4
	VSSHR  $1, V20.S4, V20.S4
	VSSHR  $1, V21.S4, V21.S4
	VSUB  V20.S4, V16.S4, V16.S4
	VSUB  V21.S4, V17.S4, V17.S4
	VSQXTN  V16.S4, V24.H4
	VSQXTN2 V17.S4, V24.H8    // V24.H8 = clamped x2
	VSSHLL  $0, V24.H4, V16.S4
	VSSHLL2 $0, V24.H8, V17.S4

	// odd = clamp16(truncDiv2(pe + x2) + 2*hp)
	VADD  V16.S4, V18.S4, V18.S4
	VADD  V17.S4, V19.S4, V19.S4
	VUSHR $31, V18.S4, V22.S4
	VUSHR $31, V19.S4, V23.S4
	VADD  V22.S4, V18.S4, V18.S4
	VADD  V23.S4, V19.S4, V19.S4
	VSSHR  $1, V18.S4, V18.S4
	VSSHR  $1, V19.S4, V19.S4
	VSHL  $1, V4.S4, V4.S4
	VSHL  $1, V5.S4, V5.S4
	VADD  V4.S4, V18.S4, V18.S4
	VADD  V5.S4, V19.S4, V19.S4
	VSQXTN  V18.S4, V25.H4
	VSQXTN2 V19.S4, V25.H8    // V25.H8 = clamped odd

	VST1.P [V25.H8], 16(R17)
	VST1.P [V24.H8], 16(R19)

	// Next 8 int16s (cols x+8..x+15)
	VLD1.P 16(R7), [V0.H8]
	VLD1.P 16(R8), [V1.H8]
	VLD1.P 16(R6), [V2.H8]
	VLD1.P 16(R16), [V3.H8]

	VSSHLL  $0, V0.H4, V4.S4
	VSSHLL2 $0, V0.H8, V5.S4
	VSSHLL  $0, V1.H4, V6.S4
	VSSHLL2 $0, V1.H8, V7.S4
	VSSHLL  $0, V2.H4, V16.S4
	VSSHLL2 $0, V2.H8, V17.S4
	VSSHLL  $0, V3.H4, V18.S4
	VSSHLL2 $0, V3.H8, V19.S4

	VADD  V6.S4, V4.S4, V20.S4
	VADD  V7.S4, V5.S4, V21.S4
	VUSHR $31, V20.S4, V22.S4
	VUSHR $31, V21.S4, V23.S4
	VADD  V22.S4, V20.S4, V20.S4
	VADD  V23.S4, V21.S4, V21.S4
	VSSHR  $1, V20.S4, V20.S4
	VSSHR  $1, V21.S4, V21.S4
	VSUB  V20.S4, V16.S4, V16.S4
	VSUB  V21.S4, V17.S4, V17.S4
	VSQXTN  V16.S4, V24.H4
	VSQXTN2 V17.S4, V24.H8
	VSSHLL  $0, V24.H4, V16.S4
	VSSHLL2 $0, V24.H8, V17.S4

	VADD  V16.S4, V18.S4, V18.S4
	VADD  V17.S4, V19.S4, V19.S4
	VUSHR $31, V18.S4, V22.S4
	VUSHR $31, V19.S4, V23.S4
	VADD  V22.S4, V18.S4, V18.S4
	VADD  V23.S4, V19.S4, V19.S4
	VSSHR  $1, V18.S4, V18.S4
	VSSHR  $1, V19.S4, V19.S4
	VSHL  $1, V4.S4, V4.S4
	VSHL  $1, V5.S4, V5.S4
	VADD  V4.S4, V18.S4, V18.S4
	VADD  V5.S4, V19.S4, V19.S4
	VSQXTN  V18.S4, V25.H4
	VSQXTN2 V19.S4, V25.H8

	VST1.P [V25.H8], 16(R17)
	VST1.P [V24.H8], 16(R19)

	SUBS $32, R9, R9
	BGT  midColLoop

	ADD R4, R10, R10
	ADD R4, R11, R11
	ADD R4, R12, R12
	ADD R4, R13, R13
	ADD R4, R13, R13
	ADD R4, R14, R14
	ADD R4, R14, R14
	ADD R4, R15, R15
	ADD R4, R15, R15
	SUBS $1, R3, R3
	BGT  midRowLoop

idwtVExDone:
	RET

// func idwtHorizExSIMD(low, high, dst *int16, rows, nL, nH int)
// Exact horizontal reduce-extrapolate IDWT over rows rows for:
//   Level 3: (nL=9,  nH=8,  step=17)
//   Level 2: (nL=17, nH=16, step=33)
//   Level 1: (nL=33, nH=31, step=64)
// Preserves exact C truncating-toward-zero division by 2 and int16 clamping,
// with zero out-of-bounds reads or writes.
TEXT ·idwtHorizExSIMD(SB), NOSPLIT, $0-48
	MOVD low+0(FP), R0
	MOVD high+8(FP), R1
	MOVD dst+16(FP), R2
	MOVD rows+24(FP), R3
	CMP  $0, R3
	BLE  exHorizDone
	MOVD nL+32(FP), R4
	MOVD nH+40(FP), R5

	MOVD $-32768, R11
	MOVD $32767, R12

	CMP $31, R5
	BNE checkEx16
	CMP $33, R4
	BEQ exHoriz31Loop
	RET
checkEx16:
	CMP $16, R5
	BNE checkEx8
	CMP $17, R4
	BEQ exHoriz16Loop
	RET
checkEx8:
	CMP $8, R5
	BNE exHorizDone
	CMP $9, R4
	BNE exHorizDone

	// Level 3: nL=9 (18B), nH=8 (16B), step=17 (34B)
exHoriz8Loop:
	VLD1 (R0), [V0.H8]       // low[0..7]
	VLD1 (R1), [V1.H8]       // high[0..7]
	VEXT $14, V1.B16, V1.B16, V2.B16
	VMOV V1.H[0], V2.H[0]    // hPrev = [h0, h0, h1..h6]

	// even[0..7] = clamp16(low - truncDiv2(hPrev + high))
	VSSHLL  $0, V0.H4, V16.S4
	VSSHLL2 $0, V0.H8, V17.S4
	VSSHLL  $0, V1.H4, V18.S4
	VSSHLL2 $0, V1.H8, V19.S4
	VSSHLL  $0, V2.H4, V20.S4
	VSSHLL2 $0, V2.H8, V21.S4
	VADD    V18.S4, V20.S4, V20.S4
	VADD    V19.S4, V21.S4, V21.S4
	VUSHR   $31, V20.S4, V22.S4
	VUSHR   $31, V21.S4, V23.S4
	VADD    V22.S4, V20.S4, V20.S4
	VADD    V23.S4, V21.S4, V21.S4
	VSSHR    $1, V20.S4, V20.S4
	VSSHR    $1, V21.S4, V21.S4
	VSUB    V20.S4, V16.S4, V16.S4
	VSUB    V21.S4, V17.S4, V17.S4
	VSQXTN  V16.S4, V3.H4
	VSQXTN2 V17.S4, V3.H8    // V3 = even[0..7]
	VSSHLL  $0, V3.H4, V16.S4
	VSSHLL2 $0, V3.H8, V17.S4

	// eNext = [even[1..7], even[0]] (lane 7 overwritten by tail)
	VEXT    $2, V3.B16, V3.B16, V4.B16
	VSSHLL  $0, V4.H4, V20.S4
	VSSHLL2 $0, V4.H8, V21.S4
	VADD    V16.S4, V20.S4, V20.S4
	VADD    V17.S4, V21.S4, V21.S4
	VUSHR   $31, V20.S4, V22.S4
	VUSHR   $31, V21.S4, V23.S4
	VADD    V22.S4, V20.S4, V20.S4
	VADD    V23.S4, V21.S4, V21.S4
	VSSHR    $1, V20.S4, V20.S4
	VSSHR    $1, V21.S4, V21.S4
	VSHL    $1, V18.S4, V18.S4
	VSHL    $1, V19.S4, V19.S4
	VADD    V18.S4, V20.S4, V20.S4
	VADD    V19.S4, V21.S4, V21.S4
	VSQXTN  V20.S4, V4.H4
	VSQXTN2 V21.S4, V4.H8    // V4 = odd[0..6]

	VST2 [V3.H8, V4.H8], (R2)

	// Tail: dst[16] = x0 = clamp16(low[8]-high[7]); dst[15] = clamp16(truncDiv2(x0+dst[14])+2*high[7])
	MOVH 16(R0), R8
	MOVH 14(R1), R9
	MOVH 28(R2), R10
	SUB  R9, R8, R8
	CMP  R11, R8
	CSEL LT, R11, R8, R8
	CMP  R12, R8
	CSEL GT, R12, R8, R8
	MOVH R8, 32(R2)

	ADD  R10, R8, R8
	LSR  $63, R8, R13
	ADD  R13, R8, R8
	ASR  $1, R8, R8
	ADD  R9<<1, R8, R8
	CMP  R11, R8
	CSEL LT, R11, R8, R8
	CMP  R12, R8
	CSEL GT, R12, R8, R8
	MOVH R8, 30(R2)

	ADD  $18, R0, R0
	ADD  $16, R1, R1
	ADD  $34, R2, R2
	SUBS $1, R3, R3
	BGT  exHoriz8Loop
	RET

	// Level 2: nL=17 (34B), nH=16 (32B), step=33 (66B)
exHoriz16Loop:
	// Chunk 0 (cols 0..7)
	VLD1 (R0), [V0.H8]
	VLD1 (R1), [V1.H8]
	VEXT $14, V1.B16, V1.B16, V2.B16
	VMOV V1.H[0], V2.H[0]
	VSSHLL  $0, V0.H4, V16.S4
	VSSHLL2 $0, V0.H8, V17.S4
	VSSHLL  $0, V1.H4, V18.S4
	VSSHLL2 $0, V1.H8, V19.S4
	VSSHLL  $0, V2.H4, V20.S4
	VSSHLL2 $0, V2.H8, V21.S4
	VADD    V18.S4, V20.S4, V20.S4
	VADD    V19.S4, V21.S4, V21.S4
	VUSHR   $31, V20.S4, V22.S4
	VUSHR   $31, V21.S4, V23.S4
	VADD    V22.S4, V20.S4, V20.S4
	VADD    V23.S4, V21.S4, V21.S4
	VSSHR    $1, V20.S4, V20.S4
	VSSHR    $1, V21.S4, V21.S4
	VSUB    V20.S4, V16.S4, V16.S4
	VSUB    V21.S4, V17.S4, V17.S4
	VSQXTN  V16.S4, V3.H4
	VSQXTN2 V17.S4, V3.H8    // V3 = even[0..7]

	// Chunk 1 (cols 8..15)
	ADD  $16, R0, R6
	ADD  $16, R1, R7
	ADD  $14, R1, R8
	VLD1 (R6), [V4.H8]       // low[8..15]
	VLD1 (R7), [V5.H8]       // high[8..15]
	VLD1 (R8), [V6.H8]       // hPrev = high[7..14]
	VSSHLL  $0, V4.H4, V24.S4
	VSSHLL2 $0, V4.H8, V25.S4
	VSSHLL  $0, V5.H4, V26.S4
	VSSHLL2 $0, V5.H8, V27.S4
	VSSHLL  $0, V6.H4, V28.S4
	VSSHLL2 $0, V6.H8, V29.S4
	VADD    V26.S4, V28.S4, V28.S4
	VADD    V27.S4, V29.S4, V29.S4
	VUSHR   $31, V28.S4, V22.S4
	VUSHR   $31, V29.S4, V23.S4
	VADD    V22.S4, V28.S4, V28.S4
	VADD    V23.S4, V29.S4, V29.S4
	VSSHR    $1, V28.S4, V28.S4
	VSSHR    $1, V29.S4, V29.S4
	VSUB    V28.S4, V24.S4, V24.S4
	VSUB    V29.S4, V25.S4, V25.S4
	VSQXTN  V24.S4, V7.H4
	VSQXTN2 V25.S4, V7.H8    // V7 = even[8..15]

	// Finish chunk 0 -> dst[0..15]
	VEXT    $2, V7.B16, V3.B16, V8.B16 // [even[1..7], even[8]]
	VSSHLL  $0, V3.H4, V16.S4
	VSSHLL2 $0, V3.H8, V17.S4
	VSSHLL  $0, V8.H4, V20.S4
	VSSHLL2 $0, V8.H8, V21.S4
	VADD    V16.S4, V20.S4, V20.S4
	VADD    V17.S4, V21.S4, V21.S4
	VUSHR   $31, V20.S4, V22.S4
	VUSHR   $31, V21.S4, V23.S4
	VADD    V22.S4, V20.S4, V20.S4
	VADD    V23.S4, V21.S4, V21.S4
	VSSHR    $1, V20.S4, V20.S4
	VSSHR    $1, V21.S4, V21.S4
	VSHL    $1, V18.S4, V18.S4
	VSHL    $1, V19.S4, V19.S4
	VADD    V18.S4, V20.S4, V20.S4
	VADD    V19.S4, V21.S4, V21.S4
	VSQXTN  V20.S4, V4.H4
	VSQXTN2 V21.S4, V4.H8
	VST2    [V3.H8, V4.H8], (R2)

	// Finish chunk 1 -> dst[16..31] (dst[31] overwritten below)
	VEXT    $2, V7.B16, V7.B16, V8.B16
	VSSHLL  $0, V7.H4, V24.S4
	VSSHLL2 $0, V7.H8, V25.S4
	VSSHLL  $0, V8.H4, V28.S4
	VSSHLL2 $0, V8.H8, V29.S4
	VADD    V24.S4, V28.S4, V28.S4
	VADD    V25.S4, V29.S4, V29.S4
	VUSHR   $31, V28.S4, V22.S4
	VUSHR   $31, V29.S4, V23.S4
	VADD    V22.S4, V28.S4, V28.S4
	VADD    V23.S4, V29.S4, V29.S4
	VSSHR    $1, V28.S4, V28.S4
	VSSHR    $1, V29.S4, V29.S4
	VSHL    $1, V26.S4, V26.S4
	VSHL    $1, V27.S4, V27.S4
	VADD    V26.S4, V28.S4, V28.S4
	VADD    V27.S4, V29.S4, V29.S4
	VSQXTN  V28.S4, V8.H4
	VSQXTN2 V29.S4, V8.H8
	ADD     $32, R2, R6
	VST2    [V7.H8, V8.H8], (R6)

	// Tail: dst[32] = x0 = clamp16(low[16]-high[15]); dst[31] = clamp16(truncDiv2(x0+dst[30])+2*high[15])
	MOVH 32(R0), R8
	MOVH 30(R1), R9
	MOVH 60(R2), R10
	SUB  R9, R8, R8
	CMP  R11, R8
	CSEL LT, R11, R8, R8
	CMP  R12, R8
	CSEL GT, R12, R8, R8
	MOVH R8, 64(R2)

	ADD  R10, R8, R8
	LSR  $63, R8, R13
	ADD  R13, R8, R8
	ASR  $1, R8, R8
	ADD  R9<<1, R8, R8
	CMP  R11, R8
	CSEL LT, R11, R8, R8
	CMP  R12, R8
	CSEL GT, R12, R8, R8
	MOVH R8, 62(R2)

	ADD  $34, R0, R0
	ADD  $32, R1, R1
	ADD  $66, R2, R2
	SUBS $1, R3, R3
	BGT  exHoriz16Loop
	RET

	// Level 1: nL=33 (66B), nH=31 (62B), step=64 (128B)
exHoriz31Loop:
	// Chunk 0 (cols 0..7)
	VLD1 (R0), [V0.H8]
	VLD1 (R1), [V1.H8]
	VEXT $14, V1.B16, V1.B16, V2.B16
	VMOV V1.H[0], V2.H[0]
	VSSHLL  $0, V0.H4, V16.S4
	VSSHLL2 $0, V0.H8, V17.S4
	VSSHLL  $0, V1.H4, V18.S4
	VSSHLL2 $0, V1.H8, V19.S4
	VSSHLL  $0, V2.H4, V20.S4
	VSSHLL2 $0, V2.H8, V21.S4
	VADD    V18.S4, V20.S4, V20.S4
	VADD    V19.S4, V21.S4, V21.S4
	VUSHR   $31, V20.S4, V22.S4
	VUSHR   $31, V21.S4, V23.S4
	VADD    V22.S4, V20.S4, V20.S4
	VADD    V23.S4, V21.S4, V21.S4
	VSSHR    $1, V20.S4, V20.S4
	VSSHR    $1, V21.S4, V21.S4
	VSUB    V20.S4, V16.S4, V16.S4
	VSUB    V21.S4, V17.S4, V17.S4
	VSQXTN  V16.S4, V3.H4
	VSQXTN2 V17.S4, V3.H8    // V3 = even[0..7]

	// Chunk 1 (cols 8..15)
	ADD  $16, R0, R6
	ADD  $16, R1, R7
	ADD  $14, R1, R8
	VLD1 (R6), [V4.H8]
	VLD1 (R7), [V5.H8]
	VLD1 (R8), [V6.H8]
	VSSHLL  $0, V4.H4, V24.S4
	VSSHLL2 $0, V4.H8, V25.S4
	VSSHLL  $0, V5.H4, V26.S4
	VSSHLL2 $0, V5.H8, V27.S4
	VSSHLL  $0, V6.H4, V28.S4
	VSSHLL2 $0, V6.H8, V29.S4
	VADD    V26.S4, V28.S4, V28.S4
	VADD    V27.S4, V29.S4, V29.S4
	VUSHR   $31, V28.S4, V22.S4
	VUSHR   $31, V29.S4, V23.S4
	VADD    V22.S4, V28.S4, V28.S4
	VADD    V23.S4, V29.S4, V29.S4
	VSSHR    $1, V28.S4, V28.S4
	VSSHR    $1, V29.S4, V29.S4
	VSUB    V28.S4, V24.S4, V24.S4
	VSUB    V29.S4, V25.S4, V25.S4
	VSQXTN  V24.S4, V7.H4
	VSQXTN2 V25.S4, V7.H8    // V7 = even[8..15]

	// Finish chunk 0 -> dst[0..15]
	VEXT    $2, V7.B16, V3.B16, V8.B16
	VSSHLL  $0, V3.H4, V16.S4
	VSSHLL2 $0, V3.H8, V17.S4
	VSSHLL  $0, V8.H4, V20.S4
	VSSHLL2 $0, V8.H8, V21.S4
	VADD    V16.S4, V20.S4, V20.S4
	VADD    V17.S4, V21.S4, V21.S4
	VUSHR   $31, V20.S4, V22.S4
	VUSHR   $31, V21.S4, V23.S4
	VADD    V22.S4, V20.S4, V20.S4
	VADD    V23.S4, V21.S4, V21.S4
	VSSHR    $1, V20.S4, V20.S4
	VSSHR    $1, V21.S4, V21.S4
	VSHL    $1, V18.S4, V18.S4
	VSHL    $1, V19.S4, V19.S4
	VADD    V18.S4, V20.S4, V20.S4
	VADD    V19.S4, V21.S4, V21.S4
	VSQXTN  V20.S4, V4.H4
	VSQXTN2 V21.S4, V4.H8
	VST2    [V3.H8, V4.H8], (R2)

	// Chunk 2 (cols 16..23)
	ADD  $32, R0, R6
	ADD  $32, R1, R7
	ADD  $30, R1, R8
	VLD1 (R6), [V0.H8]
	VLD1 (R7), [V1.H8]
	VLD1 (R8), [V2.H8]
	VSSHLL  $0, V0.H4, V16.S4
	VSSHLL2 $0, V0.H8, V17.S4
	VSSHLL  $0, V1.H4, V18.S4
	VSSHLL2 $0, V1.H8, V19.S4
	VSSHLL  $0, V2.H4, V20.S4
	VSSHLL2 $0, V2.H8, V21.S4
	VADD    V18.S4, V20.S4, V20.S4
	VADD    V19.S4, V21.S4, V21.S4
	VUSHR   $31, V20.S4, V22.S4
	VUSHR   $31, V21.S4, V23.S4
	VADD    V22.S4, V20.S4, V20.S4
	VADD    V23.S4, V21.S4, V21.S4
	VSSHR    $1, V20.S4, V20.S4
	VSSHR    $1, V21.S4, V21.S4
	VSUB    V20.S4, V16.S4, V16.S4
	VSUB    V21.S4, V17.S4, V17.S4
	VSQXTN  V16.S4, V3.H4
	VSQXTN2 V17.S4, V3.H8    // V3 = even[16..23]

	// Finish chunk 1 -> dst[16..31]
	VEXT    $2, V3.B16, V7.B16, V8.B16
	VSSHLL  $0, V7.H4, V24.S4
	VSSHLL2 $0, V7.H8, V25.S4
	VSSHLL  $0, V8.H4, V28.S4
	VSSHLL2 $0, V8.H8, V29.S4
	VADD    V24.S4, V28.S4, V28.S4
	VADD    V25.S4, V29.S4, V29.S4
	VUSHR   $31, V28.S4, V22.S4
	VUSHR   $31, V29.S4, V23.S4
	VADD    V22.S4, V28.S4, V28.S4
	VADD    V23.S4, V29.S4, V29.S4
	VSSHR    $1, V28.S4, V28.S4
	VSSHR    $1, V29.S4, V29.S4
	VSHL    $1, V26.S4, V26.S4
	VSHL    $1, V27.S4, V27.S4
	VADD    V26.S4, V28.S4, V28.S4
	VADD    V27.S4, V29.S4, V29.S4
	VSQXTN  V28.S4, V8.H4
	VSQXTN2 V29.S4, V8.H8
	ADD     $32, R2, R6
	VST2    [V7.H8, V8.H8], (R6)

	// Chunk 3 (cols 24..30; strictly inside high[0..30] & low[0..32])
	ADD  $48, R0, R6
	ADD  $46, R1, R8
	VLD1 (R6), [V4.H8]       // low[24..31]
	VLD1 (R8), [V6.H8]       // hPrev = high[23..30]
	VEXT $2, V6.B16, V6.B16, V5.B16
	VMOV V6.H[7], V5.H[7]    // hCur = [high[24..30], high[30]]
	VSSHLL  $0, V4.H4, V24.S4
	VSSHLL2 $0, V4.H8, V25.S4
	VSSHLL  $0, V5.H4, V26.S4
	VSSHLL2 $0, V5.H8, V27.S4
	VSSHLL  $0, V6.H4, V28.S4
	VSSHLL2 $0, V6.H8, V29.S4
	VADD    V26.S4, V28.S4, V28.S4
	VADD    V27.S4, V29.S4, V29.S4
	VUSHR   $31, V28.S4, V22.S4
	VUSHR   $31, V29.S4, V23.S4
	VADD    V22.S4, V28.S4, V28.S4
	VADD    V23.S4, V29.S4, V29.S4
	VSSHR    $1, V28.S4, V28.S4
	VSSHR    $1, V29.S4, V29.S4
	VSUB    V28.S4, V24.S4, V24.S4
	VSUB    V29.S4, V25.S4, V25.S4
	VSQXTN  V24.S4, V7.H4
	VSQXTN2 V25.S4, V7.H8    // V7[0..6] = even[24..30]

	// Finish chunk 2 -> dst[32..47]
	VEXT    $2, V7.B16, V3.B16, V8.B16
	VSSHLL  $0, V3.H4, V16.S4
	VSSHLL2 $0, V3.H8, V17.S4
	VSSHLL  $0, V8.H4, V20.S4
	VSSHLL2 $0, V8.H8, V21.S4
	VADD    V16.S4, V20.S4, V20.S4
	VADD    V17.S4, V21.S4, V21.S4
	VUSHR   $31, V20.S4, V22.S4
	VUSHR   $31, V21.S4, V23.S4
	VADD    V22.S4, V20.S4, V20.S4
	VADD    V23.S4, V21.S4, V21.S4
	VSSHR    $1, V20.S4, V20.S4
	VSSHR    $1, V21.S4, V21.S4
	VSHL    $1, V18.S4, V18.S4
	VSHL    $1, V19.S4, V19.S4
	VADD    V18.S4, V20.S4, V20.S4
	VADD    V19.S4, V21.S4, V21.S4
	VSQXTN  V20.S4, V4.H4
	VSQXTN2 V21.S4, V4.H8
	ADD     $64, R2, R6
	VST2    [V3.H8, V4.H8], (R6)

	// Finish chunk 3 -> dst[48..63] (dst[61..63] overwritten below)
	VEXT    $2, V7.B16, V7.B16, V8.B16
	VSSHLL  $0, V7.H4, V24.S4
	VSSHLL2 $0, V7.H8, V25.S4
	VSSHLL  $0, V8.H4, V28.S4
	VSSHLL2 $0, V8.H8, V29.S4
	VADD    V24.S4, V28.S4, V28.S4
	VADD    V25.S4, V29.S4, V29.S4
	VUSHR   $31, V28.S4, V22.S4
	VUSHR   $31, V29.S4, V23.S4
	VADD    V22.S4, V28.S4, V28.S4
	VADD    V23.S4, V29.S4, V29.S4
	VSSHR    $1, V28.S4, V28.S4
	VSSHR    $1, V29.S4, V29.S4
	VSHL    $1, V26.S4, V26.S4
	VSHL    $1, V27.S4, V27.S4
	VADD    V26.S4, V28.S4, V28.S4
	VADD    V27.S4, V29.S4, V29.S4
	VSQXTN  V28.S4, V8.H4
	VSQXTN2 V29.S4, V8.H8
	ADD     $96, R2, R6
	VST2    [V7.H8, V8.H8], (R6)

	// Tail (nL == nH + 2):
	//   hLast = high[30], x2 = dst[60]
	//   x0 = clamp16(low[31] - truncDiv2(hLast))
	//   dst[61] = clamp16(truncDiv2(x0 + x2) + 2*hLast)
	//   dst[62] = x0
	//   dst[63] = clamp16(truncDiv2(x0 + low[32]))
	MOVH 60(R1), R9          // hLast = high[30]
	LSR  $63, R9, R13
	ADD  R13, R9, R14
	ASR  $1, R14, R14        // truncDiv2(hLast)
	MOVH 62(R0), R8          // low[31]
	SUB  R14, R8, R8
	CMP  R11, R8
	CSEL LT, R11, R8, R8
	CMP  R12, R8
	CSEL GT, R12, R8, R8     // R8 = x0
	MOVH R8, 124(R2)         // dst[62] = x0

	MOVH 120(R2), R10        // x2 = dst[60]
	ADD  R10, R8, R14
	LSR  $63, R14, R13
	ADD  R13, R14, R14
	ASR  $1, R14, R14
	ADD  R9<<1, R14, R14
	CMP  R11, R14
	CSEL LT, R11, R14, R14
	CMP  R12, R14
	CSEL GT, R12, R14, R14
	MOVH R14, 122(R2)        // dst[61]

	MOVH 64(R0), R14         // low[32]
	ADD  R8, R14, R14
	LSR  $63, R14, R13
	ADD  R13, R14, R14
	ASR  $1, R14, R14
	CMP  R11, R14
	CSEL LT, R11, R14, R14
	CMP  R12, R14
	CSEL GT, R12, R14, R14
	MOVH R14, 126(R2)        // dst[63]

	ADD  $66, R0, R0
	ADD  $62, R1, R1
	ADD  $128, R2, R2
	SUBS $1, R3, R3
	BGT  exHoriz31Loop

exHorizDone:
	RET

// func extractSignsSIMD(src *int16, dst *byte, n int)
// Encodes n int16 values (n must be a positive multiple of 32) into compact
// sign bytes: 0 -> 0, >0 -> 1, <0 -> 2.
TEXT ·extractSignsSIMD(SB), NOSPLIT, $0-24
	MOVD src+0(FP), R0
	MOVD dst+8(FP), R1
	MOVD n+16(FP), R2
	CMP  $32, R2
	BLT  signsDone

	LSR  $5, R2, R2 // 32 int16s (64B) -> 32 bytes per iter
	VEOR V29.B16, V29.B16, V29.B16
	MOVD $1, R3
	VDUP R3, V30.B16
	MOVD $2, R4
	VDUP R4, V31.B16

loopSigns:
	VLD1.P 64(R0), [V0.H8, V1.H8, V2.H8, V3.H8]
	VCMGT  V29.H8, V0.H8, V4.H8 // V0 > 0
	VCMGT  V29.H8, V1.H8, V5.H8
	VCMGT  V29.H8, V2.H8, V6.H8
	VCMGT  V29.H8, V3.H8, V7.H8
	VUZP1  V5.B16, V4.B16, V4.B16
	VUZP1  V7.B16, V6.B16, V5.B16

	VCMGT  V0.H8, V29.H8, V16.H8 // V0 < 0
	VCMGT  V1.H8, V29.H8, V17.H8
	VCMGT  V2.H8, V29.H8, V18.H8
	VCMGT  V3.H8, V29.H8, V19.H8
	VUZP1  V17.B16, V16.B16, V16.B16
	VUZP1  V19.B16, V18.B16, V18.B16

	VAND   V30.B16, V4.B16, V4.B16
	VAND   V30.B16, V5.B16, V5.B16
	VAND   V31.B16, V16.B16, V16.B16
	VAND   V31.B16, V18.B16, V18.B16
	VORR   V16.B16, V4.B16, V4.B16
	VORR   V18.B16, V5.B16, V5.B16
	VST1.P [V4.B16, V5.B16], 32(R1)
	SUBS   $1, R2, R2
	BGT    loopSigns

signsDone:
	RET

// func shlInt16SIMD(buf *int16, n16 int, shift uint64)
// Shifts n16*16 int16 elements left by shift in place.
TEXT ·shlInt16SIMD(SB), NOSPLIT, $0-24
	MOVD buf+0(FP), R0
	MOVD n16+8(FP), R1
	CMP  $0, R1
	BLE  shlDone
	MOVD shift+16(FP), R2
	CMP  $16, R2
	MOVD $16, R3
	CSEL LO, R2, R3, R2
	VDUP R2, V31.H8

	CMP  $4, R1
	BLT  shlTail

shlLoop4:
	VLD1   (R0), [V0.H8, V1.H8, V2.H8, V3.H8]
	ADD    $64, R0, R3
	VLD1   (R3), [V4.H8, V5.H8, V6.H8, V7.H8]
	VUSHL  V31.H8, V0.H8, V0.H8
	VUSHL  V31.H8, V1.H8, V1.H8
	VUSHL  V31.H8, V2.H8, V2.H8
	VUSHL  V31.H8, V3.H8, V3.H8
	VUSHL  V31.H8, V4.H8, V4.H8
	VUSHL  V31.H8, V5.H8, V5.H8
	VUSHL  V31.H8, V6.H8, V6.H8
	VUSHL  V31.H8, V7.H8, V7.H8
	VST1.P [V0.H8, V1.H8, V2.H8, V3.H8], 64(R0)
	VST1.P [V4.H8, V5.H8, V6.H8, V7.H8], 64(R0)
	SUB    $4, R1, R1
	CMP    $4, R1
	BGE    shlLoop4

shlTail:
	CMP $0, R1
	BLE shlDone
shlLoop1:
	VLD1   (R0), [V0.H8, V1.H8]
	VUSHL  V31.H8, V0.H8, V0.H8
	VUSHL  V31.H8, V1.H8, V1.H8
	VST1.P [V0.H8, V1.H8], 32(R0)
	SUBS   $1, R1, R1
	BGT    shlLoop1

shlDone:
	RET

// func addSaturateInt16SIMD(buf, cur *int16, n int)
// Computes v = clamp16(int(buf[i]) + int(cur[i])); buf[i], cur[i] = v, v
// for n int16 elements (n must be a positive multiple of 64) using VSQADD.
TEXT ·addSaturateInt16SIMD(SB), NOSPLIT, $0-24
	MOVD buf+0(FP), R0
	MOVD cur+8(FP), R1
	MOVD n+16(FP), R2
	CMP  $64, R2
	BLT  satAddDone

	LSR $6, R2, R2 // 64 int16s (128B) per iter
loopSatAdd:
	VLD1   (R0), [V0.H8, V1.H8, V2.H8, V3.H8]
	VLD1   (R1), [V4.H8, V5.H8, V6.H8, V7.H8]
	ADD    $64, R0, R3
	ADD    $64, R1, R4
	VLD1   (R3), [V16.H8, V17.H8, V18.H8, V19.H8]
	VLD1   (R4), [V20.H8, V21.H8, V22.H8, V23.H8]
	VSQADD V4.H8, V0.H8, V0.H8
	VSQADD V5.H8, V1.H8, V1.H8
	VSQADD V6.H8, V2.H8, V2.H8
	VSQADD V7.H8, V3.H8, V3.H8
	VSQADD V20.H8, V16.H8, V16.H8
	VSQADD V21.H8, V17.H8, V17.H8
	VSQADD V22.H8, V18.H8, V18.H8
	VSQADD V23.H8, V19.H8, V19.H8
	VST1.P [V0.H8, V1.H8, V2.H8, V3.H8], 64(R0)
	VST1.P [V16.H8, V17.H8, V18.H8, V19.H8], 64(R0)
	VST1.P [V0.H8, V1.H8, V2.H8, V3.H8], 64(R1)
	VST1.P [V16.H8, V17.H8, V18.H8, V19.H8], 64(R1)
	SUBS   $1, R2, R2
	BGT    loopSatAdd

satAddDone:
	RET
