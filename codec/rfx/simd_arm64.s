//go:build arm64 && !purego

#include "textflag.h"

// func yCbCrToRGBASIMD(y, cb, cr *int16, out *byte)
// Processes 16 pixels per iteration (256 iterations = 4096 pixels),
// bit-exact with yCbCrToRGBAGo and yCbCrToRGBAAVX2.
// Avoids R18 (platform reg), R28 (g), and V8..V15.
TEXT ·yCbCrToRGBASIMD(SB), NOSPLIT, $0-32
	MOVD y+0(FP), R0
	MOVD cb+8(FP), R1
	MOVD cr+16(FP), R2
	MOVD out+24(FP), R3

	// (4096 << 16) + (1 << 20) = 0x10100000
	MOVD $0x10100000, R4
	VDUP R4, V24.S4
	MOVD $91916, R4
	VDUP R4, V25.S4
	MOVD $22527, R4
	VDUP R4, V26.S4
	MOVD $46819, R4
	VDUP R4, V27.S4
	MOVD $115992, R4
	VDUP R4, V28.S4
	MOVD $255, R4
	VDUP R4, V23.B16
	VEOR V29.B16, V29.B16, V29.B16 // zero vector for VZIP1/VZIP2 (y << 16)

	MOVD $256, R5
ycbcrLoop:
	// First 8 pixels -> lower 8 bytes of V20(R), V21(G), V22(B).
	VLD1.P 16(R0), [V0.H8]
	VLD1.P 16(R1), [V1.H8]
	VLD1.P 16(R2), [V2.H8]

	// Y = (int32(y) << 16) + 0x10100000 (exact mod 2^32)
	VZIP1 V0.H8, V29.H8, V3.H8
	VZIP2 V0.H8, V29.H8, V4.H8
	VADD  V24.S4, V3.S4, V3.S4
	VADD  V24.S4, V4.S4, V4.S4

	// Sign-extend Cb and Cr to 32-bit lanes.
	VSSHLL  $0, V1.H4, V5.S4
	VSSHLL2 $0, V1.H8, V6.S4
	VSSHLL  $0, V2.H4, V7.S4
	VSSHLL2 $0, V2.H8, V16.S4

	// G = Y - Cb*22527 - Cr*46819
	VORR V3.B16, V3.B16, V17.B16
	VORR V4.B16, V4.B16, V18.B16
	VMLS V26.S4, V5.S4, V17.S4
	VMLS V26.S4, V6.S4, V18.S4
	VMLS V27.S4, V7.S4, V17.S4
	VMLS V27.S4, V16.S4, V18.S4

	// B = Y + Cb*115992
	VORR V3.B16, V3.B16, V19.B16
	VORR V4.B16, V4.B16, V2.B16
	VMLA V28.S4, V5.S4, V19.S4
	VMLA V28.S4, V6.S4, V2.S4

	// R = Y + Cr*91916 (overwrites Y in V3/V4)
	VMLA V25.S4, V7.S4, V3.S4
	VMLA V25.S4, V16.S4, V4.S4

	// Arithmetic right shift by 21, then saturate signed int32 -> uint16 -> uint8.
	VSSHR $21, V3.S4, V3.S4
	VSSHR $21, V4.S4, V4.S4
	VSSHR $21, V17.S4, V17.S4
	VSSHR $21, V18.S4, V18.S4
	VSSHR $21, V19.S4, V19.S4
	VSSHR $21, V2.S4, V2.S4

	VSQXTUN  V3.S4, V3.H4
	VSQXTUN2 V4.S4, V3.H8
	VUQXTN   V3.H8, V20.B8

	VSQXTUN  V17.S4, V17.H4
	VSQXTUN2 V18.S4, V17.H8
	VUQXTN   V17.H8, V21.B8

	VSQXTUN  V19.S4, V19.H4
	VSQXTUN2 V2.S4, V19.H8
	VUQXTN   V19.H8, V22.B8

	// Second 8 pixels -> upper 8 bytes of V20(R), V21(G), V22(B).
	VLD1.P 16(R0), [V0.H8]
	VLD1.P 16(R1), [V1.H8]
	VLD1.P 16(R2), [V2.H8]

	VZIP1 V0.H8, V29.H8, V3.H8
	VZIP2 V0.H8, V29.H8, V4.H8
	VADD  V24.S4, V3.S4, V3.S4
	VADD  V24.S4, V4.S4, V4.S4

	VSSHLL  $0, V1.H4, V5.S4
	VSSHLL2 $0, V1.H8, V6.S4
	VSSHLL  $0, V2.H4, V7.S4
	VSSHLL2 $0, V2.H8, V16.S4

	VORR V3.B16, V3.B16, V17.B16
	VORR V4.B16, V4.B16, V18.B16
	VMLS V26.S4, V5.S4, V17.S4
	VMLS V26.S4, V6.S4, V18.S4
	VMLS V27.S4, V7.S4, V17.S4
	VMLS V27.S4, V16.S4, V18.S4

	VORR V3.B16, V3.B16, V19.B16
	VORR V4.B16, V4.B16, V2.B16
	VMLA V28.S4, V5.S4, V19.S4
	VMLA V28.S4, V6.S4, V2.S4

	VMLA V25.S4, V7.S4, V3.S4
	VMLA V25.S4, V16.S4, V4.S4

	VSSHR $21, V3.S4, V3.S4
	VSSHR $21, V4.S4, V4.S4
	VSSHR $21, V17.S4, V17.S4
	VSSHR $21, V18.S4, V18.S4
	VSSHR $21, V19.S4, V19.S4
	VSSHR $21, V2.S4, V2.S4

	VSQXTUN  V3.S4, V3.H4
	VSQXTUN2 V4.S4, V3.H8
	VUQXTN2  V3.H8, V20.B16

	VSQXTUN  V17.S4, V17.H4
	VSQXTUN2 V18.S4, V17.H8
	VUQXTN2  V17.H8, V21.B16

	VSQXTUN  V19.S4, V19.H4
	VSQXTUN2 V2.S4, V19.H8
	VUQXTN2  V19.H8, V22.B16

	VST4.P [V20.B16, V21.B16, V22.B16, V23.B16], 64(R3)

	SUBS $1, R5
	BNE  ycbcrLoop
	RET

// func shlInt16SIMD(buf *int16, n int, shift uint64)
// Shifts n int16 elements left by shift (n must be a positive multiple of 64).
TEXT ·shlInt16SIMD(SB), NOSPLIT, $0-24
	MOVD buf+0(FP), R0
	MOVD n+8(FP), R1
	CMP  $64, R1
	BLT  shlDone
	MOVD shift+16(FP), R2
	CMP  $16, R2
	MOVD $16, R3
	CSEL LO, R2, R3, R2
	VDUP R2, V4.H8

	LSR  $6, R1, R1 // 64 int16s (128 bytes) per iteration
shlLoop:
	ADD  $64, R0, R3
	VLD1 (R0), [V0.H8, V1.H8, V2.H8, V3.H8]
	VLD1 (R3), [V16.H8, V17.H8, V18.H8, V19.H8]
	VUSHL V4.H8, V0.H8, V0.H8
	VUSHL V4.H8, V1.H8, V1.H8
	VUSHL V4.H8, V2.H8, V2.H8
	VUSHL V4.H8, V3.H8, V3.H8
	VUSHL V4.H8, V16.H8, V16.H8
	VUSHL V4.H8, V17.H8, V17.H8
	VUSHL V4.H8, V18.H8, V18.H8
	VUSHL V4.H8, V19.H8, V19.H8
	VST1.P [V0.H8, V1.H8, V2.H8, V3.H8], 64(R0)
	VST1.P [V16.H8, V17.H8, V18.H8, V19.H8], 64(R0)
	SUBS $1, R1
	BNE  shlLoop
shlDone:
	RET

// func idwtVerticalSIMD(lDst, hDst, out *int16, sw int)
// Exact row-major vertical 5/3 IDWT for sw in {8, 16, 32} (tw = 2*sw in {16, 32, 64}).
// Uses exact 16-bit signed (rounding) halving add (SRHADD/SHADD) with zero widening.
TEXT ·idwtVerticalSIMD(SB), NOSPLIT, $0-32
	MOVD lDst+0(FP), R0
	MOVD hDst+8(FP), R1
	MOVD out+16(FP), R2
	MOVD sw+24(FP), R3
	CMP  $32, R3
	BEQ  idwtVValid
	CMP  $16, R3
	BEQ  idwtVValid
	CMP  $8, R3
	BNE  idwtVDone

idwtVValid:
	// rowBytes = tw * 2 = sw * 4 (32, 64, or 128 bytes)
	LSL $2, R3, R4

	// Row 0: out0[x] = int16(l0[x] - h0[x])
	MOVD R0, R5
	MOVD R1, R6
	MOVD R2, R7
	MOVD R4, R9
vRow0Loop:
	VLD1.P 32(R5), [V0.H8, V1.H8]
	VLD1.P 32(R6), [V2.H8, V3.H8]
	VSUB   V2.H8, V0.H8, V0.H8
	VSUB   V3.H8, V1.H8, V1.H8
	VST1.P [V0.H8, V1.H8], 32(R7)
	SUBS   $32, R9
	BNE    vRow0Loop

	ADD R4, R0, R10 // lRow = lDst + 1*rowBytes
	MOVD R1, R11    // hPrevRow = hDst
	ADD R4, R1, R12 // hCurRow = hDst + 1*rowBytes
	MOVD R2, R13    // prevEven = out
	ADD R4, R2, R14 // oddRow = out + 1*rowBytes
	ADD R4, R14, R15 // evenRow = out + 2*rowBytes

	SUB $1, R3, R16 // sw - 1 iterations
vMidRowLoop:
	MOVD R10, R5
	MOVD R11, R6
	MOVD R12, R7
	MOVD R13, R17
	MOVD R14, R19
	MOVD R15, R20
	MOVD R4, R9
vMidColLoop:
	VLD1.P 32(R6), [V0.H8, V1.H8]   // hp
	VLD1.P 32(R7), [V2.H8, V3.H8]   // hc
	VLD1.P 32(R5), [V4.H8, V5.H8]   // l
	VLD1.P 32(R17), [V6.H8, V7.H8]  // pe

	// next = int16(l - ((hp + hc + 1) >> 1))
	VSRHADD V2.H8, V0.H8, V16.H8
	VSRHADD V3.H8, V1.H8, V17.H8
	VSUB    V16.H8, V4.H8, V4.H8
	VSUB    V17.H8, V5.H8, V5.H8

	// odd = int16((hp << 1) + ((pe + next) >> 1))
	VSHADD V4.H8, V6.H8, V6.H8
	VSHADD V5.H8, V7.H8, V7.H8
	VSHL   $1, V0.H8, V0.H8
	VSHL   $1, V1.H8, V1.H8
	VADD   V6.H8, V0.H8, V0.H8
	VADD   V7.H8, V1.H8, V1.H8

	VST1.P [V4.H8, V5.H8], 32(R20) // evenRow
	VST1.P [V0.H8, V1.H8], 32(R19) // oddRow

	SUBS $32, R9
	BNE  vMidColLoop

	ADD  R4, R10
	ADD  R4, R11
	ADD  R4, R12
	ADD  R4, R13
	ADD  R4, R13
	ADD  R4, R14
	ADD  R4, R14
	ADD  R4, R15
	ADD  R4, R15
	SUBS $1, R16
	BNE  vMidRowLoop

	// Last row: lastOdd[x] = int16((hLast[x] << 1) + prevEven[x])
	MOVD R4, R9
vLastColLoop:
	VLD1.P 32(R11), [V0.H8, V1.H8]
	VLD1.P 32(R13), [V2.H8, V3.H8]
	VSHL   $1, V0.H8, V0.H8
	VSHL   $1, V1.H8, V1.H8
	VADD   V2.H8, V0.H8, V0.H8
	VADD   V3.H8, V1.H8, V1.H8
	VST1.P [V0.H8, V1.H8], 32(R14)
	SUBS   $32, R9
	BNE    vLastColLoop

idwtVDone:
	RET

// func idwtHorizRowsSIMD(low, high, dst *int16, sw int)
// Exact horizontal 5/3 IDWT over all sw rows for sw in {8, 16, 32}.
// Uses exact 16-bit SRHADD/SHADD, VEXT boundary shifts, and VST2 interleaving.
TEXT ·idwtHorizRowsSIMD(SB), NOSPLIT, $0-32
	MOVD low+0(FP), R0
	MOVD high+8(FP), R1
	MOVD dst+16(FP), R2
	MOVD sw+24(FP), R3
	CMP  $32, R3
	BEQ  horiz32
	CMP  $16, R3
	BEQ  horiz16
	CMP  $8, R3
	BNE  idwtHDone

	// sw == 8: 8 rows, 16B low/high -> 32B dst
horiz8Loop:
	VLD1.P 16(R0), [V0.H8] // l0
	VLD1.P 16(R1), [V1.H8] // h0

	// hPrev = [h0[0], h0[0..6]]
	VDUP    V1.H[0], V2.H8
	VEXT    $14, V1.B16, V2.B16, V2.B16
	VSRHADD V1.H8, V2.H8, V2.H8
	VSUB    V2.H8, V0.H8, V0.H8 // e0

	// eNext = [e0[1..7], e0[7]]
	VDUP   V0.H[7], V3.H8
	VEXT   $2, V3.B16, V0.B16, V3.B16
	VSHADD V3.H8, V0.H8, V3.H8
	VSHL   $1, V1.H8, V1.H8
	VADD   V3.H8, V1.H8, V1.H8 // o0

	VST2.P [V0.H8, V1.H8], 32(R2)

	SUBS $1, R3
	BNE  horiz8Loop
	RET

	// sw == 16: 16 rows, 32B low/high -> 64B dst
horiz16:
horiz16Loop:
	VLD1.P 32(R0), [V0.H8, V1.H8] // l0, l1
	VLD1.P 32(R1), [V2.H8, V3.H8] // h0, h1

	VDUP    V2.H[0], V4.H8
	VEXT    $14, V2.B16, V4.B16, V4.B16 // hPrev0 = [h0[0], h0[0..6]]
	VEXT    $14, V3.B16, V2.B16, V5.B16 // hPrev1 = [h0[7], h1[0..6]]
	VSRHADD V2.H8, V4.H8, V4.H8
	VSRHADD V3.H8, V5.H8, V5.H8
	VSUB    V4.H8, V0.H8, V0.H8 // e0
	VSUB    V5.H8, V1.H8, V1.H8 // e1

	VEXT   $2, V1.B16, V0.B16, V6.B16 // eNext0 = [e0[1..7], e1[0]]
	VDUP   V1.H[7], V7.H8
	VEXT   $2, V7.B16, V1.B16, V7.B16 // eNext1 = [e1[1..7], e1[7]]
	VSHADD V6.H8, V0.H8, V6.H8
	VSHADD V7.H8, V1.H8, V7.H8
	VSHL   $1, V2.H8, V2.H8
	VSHL   $1, V3.H8, V3.H8
	VADD   V6.H8, V2.H8, V2.H8 // o0
	VADD   V7.H8, V3.H8, V3.H8 // o1

	// VST2 requires consecutive registers (move e0,o0 into V16,V17 and e1,o1 into V18,V19)
	VORR   V0.B16, V0.B16, V16.B16
	VORR   V2.B16, V2.B16, V17.B16
	VORR   V1.B16, V1.B16, V18.B16
	VORR   V3.B16, V3.B16, V19.B16
	VST2.P [V16.H8, V17.H8], 32(R2)
	VST2.P [V18.H8, V19.H8], 32(R2)

	SUBS $1, R3
	BNE  horiz16Loop
	RET

	// sw == 32: 32 rows, 64B low/high -> 128B dst
horiz32:
horiz32Loop:
	VLD1.P 64(R0), [V0.H8, V1.H8, V2.H8, V3.H8] // l0..l3
	VLD1.P 64(R1), [V4.H8, V5.H8, V6.H8, V7.H8] // h0..h3

	VDUP    V4.H[0], V16.H8
	VEXT    $14, V4.B16, V16.B16, V16.B16 // hPrev0
	VEXT    $14, V5.B16, V4.B16, V17.B16  // hPrev1
	VEXT    $14, V6.B16, V5.B16, V18.B16  // hPrev2
	VEXT    $14, V7.B16, V6.B16, V19.B16  // hPrev3
	VSRHADD V4.H8, V16.H8, V16.H8
	VSRHADD V5.H8, V17.H8, V17.H8
	VSRHADD V6.H8, V18.H8, V18.H8
	VSRHADD V7.H8, V19.H8, V19.H8
	VSUB    V16.H8, V0.H8, V0.H8 // e0
	VSUB    V17.H8, V1.H8, V1.H8 // e1
	VSUB    V18.H8, V2.H8, V2.H8 // e2
	VSUB    V19.H8, V3.H8, V3.H8 // e3

	VEXT   $2, V1.B16, V0.B16, V20.B16 // eNext0
	VEXT   $2, V2.B16, V1.B16, V21.B16 // eNext1
	VEXT   $2, V3.B16, V2.B16, V22.B16 // eNext2
	VDUP   V3.H[7], V23.H8
	VEXT   $2, V23.B16, V3.B16, V23.B16 // eNext3
	VSHADD V20.H8, V0.H8, V20.H8
	VSHADD V21.H8, V1.H8, V21.H8
	VSHADD V22.H8, V2.H8, V22.H8
	VSHADD V23.H8, V3.H8, V23.H8
	VSHL   $1, V4.H8, V4.H8
	VSHL   $1, V5.H8, V5.H8
	VSHL   $1, V6.H8, V6.H8
	VSHL   $1, V7.H8, V7.H8
	VADD   V20.H8, V4.H8, V4.H8 // o0
	VADD   V21.H8, V5.H8, V5.H8 // o1
	VADD   V22.H8, V6.H8, V6.H8 // o2
	VADD   V23.H8, V7.H8, V7.H8 // o3

	VORR   V0.B16, V0.B16, V16.B16
	VORR   V4.B16, V4.B16, V17.B16
	VORR   V1.B16, V1.B16, V18.B16
	VORR   V5.B16, V5.B16, V19.B16
	VST2.P [V16.H8, V17.H8], 32(R2)
	VST2.P [V18.H8, V19.H8], 32(R2)

	VORR   V2.B16, V2.B16, V20.B16
	VORR   V6.B16, V6.B16, V21.B16
	VORR   V3.B16, V3.B16, V22.B16
	VORR   V7.B16, V7.B16, V23.B16
	VST2.P [V20.H8, V21.H8], 32(R2)
	VST2.P [V22.H8, V23.H8], 32(R2)

	SUBS $1, R3
	BNE  horiz32Loop
idwtHDone:
	RET
