package progressive

// The progressive codec's "reduce-extrapolate" DWT (MS-RDPEGFX
// 3.2.8.1.2.3, used when the region has RFX_DWT_REDUCE_EXTRAPOLATE)
// keeps an odd number of low-pass samples at each level, so its bands
// are not the classic RemoteFX ones. The 4096 coefficients of a
// component are laid out as FreeRDP's progressive.c has them:
//
//	Band  Offset  Dimensions  Size
//	HL1   0       31x33       1023
//	LH1   1023    33x31       1023
//	HH1   2046    31x31        961
//	HL2   3007    16x17        272
//	LH2   3279    17x16        272
//	HH2   3551    16x16        256
//	HL3   3807    8x9           72
//	LH3   3879    9x8           72
//	HH3   3951    8x8           64
//	LL3   4015    9x9           81

// band is one subband's place in a component's coefficients and the
// index of its quantization value in a quant (see quant).
type band struct {
	off, n int
	q      int
}

// The bands in the order the codec visits them (HL1 first, LL3 last),
// for each layout. The last entry is LL3.
var (
	bandsExtrapolate = [10]band{
		{0, 1023, qHL1}, {1023, 1023, qLH1}, {2046, 961, qHH1},
		{3007, 272, qHL2}, {3279, 272, qLH2}, {3551, 256, qHH2},
		{3807, 72, qHL3}, {3879, 72, qLH3}, {3951, 64, qHH3},
		{4015, 81, qLL3},
	}
	bandsClassic = [10]band{
		{0, 1024, qHL1}, {1024, 1024, qLH1}, {2048, 1024, qHH1},
		{3072, 256, qHL2}, {3328, 256, qLH2}, {3584, 256, qHH2},
		{3840, 64, qHL3}, {3904, 64, qLH3}, {3968, 64, qHH3},
		{4032, 64, qLL3},
	}
)

// inverseDWTExtrapolate undoes the three-level reduce-extrapolate DWT
// in place, as FreeRDP's rfx_dwt_2d_extrapolate_decode. buf and tmp
// hold 4096 values each; the 64×64 result is in buf, row-major.
func inverseDWTExtrapolate(buf, tmp []int16) {
	buf, tmp = buf[:4096], tmp[:4096]
	idwtBlockExtrapolate(buf[3807:], tmp, 3)
	idwtBlockExtrapolate(buf[3007:], tmp, 2)
	idwtBlockExtrapolate(buf, tmp, 1)
}

// idwtBlockExtrapolate is progressive_rfx_dwt_2d_decode_block: the
// four bands of one level (HL, LH, HH, LL at buf) into the next
// level's LL at buf.
func idwtBlockExtrapolate(buf, tmp []int16, level uint) {
	nL := (64 >> level) + 1 // low-pass samples: 33, 17, 9
	nH := 31                // high-pass samples: 31, 16, 8
	if level != 1 {
		nH = (64 + (1 << (level - 1))) >> level
	}
	step := nL + nH

	hl := buf[0 : nH*nL]
	lh := buf[nH*nL : 2*nH*nL]
	hh := buf[2*nH*nL : 2*nH*nL+nH*nH]
	ll := buf[2*nH*nL+nH*nH : 2*nH*nL+nH*nH+nL*nL]
	l := tmp[0 : nL*step]
	h := tmp[nL*step : (nL+nH)*step]

	// Horizontal: LL + HL -> L, LH + HH -> H.
	if useAVX2 {
		idwtHorizExAVX2(&ll[0], &hl[0], &l[0], nL, nL, nH)
		idwtHorizExAVX2(&lh[0], &hh[0], &h[0], nH, nL, nH)
	} else {
		for i := 0; i < nL; i++ {
			idwtRowExtrapolate(ll[i*nL:(i+1)*nL], hl[i*nH:(i+1)*nH], l[i*step:(i+1)*step], nL, nH)
		}
		for i := 0; i < nH; i++ {
			idwtRowExtrapolate(lh[i*nL:(i+1)*nL], hh[i*nH:(i+1)*nH], h[i*step:(i+1)*step], nL, nH)
		}
	}
	// Vertical: L + H -> the next level's LL, at buf (row-major).
	out := buf[:step*step]
	idwtVerticalExtrapolate(l, h, out, nL, nH, step)
}

// idwtVerticalExtrapolate performs the vertical reduce-extrapolate IDWT pass
// row-major for sequential L1 cache access, preserving C truncating division
// and int16 clamping identically to idwtRowExtrapolate.
func idwtVerticalExtrapolate(l, h, out []int16, nL, nH, step int) {
	if useAVX2 && step >= 16 {
		vecCols := step &^ 15
		idwtVerticalExMidAVX2(&l[0], &h[0], &out[0], nH, step, vecCols)
		// Handle trailing scalar columns (1 column for step=17 or 33; 0 for step=64).
		for x := vecCols; x < step; x++ {
			out[x] = clamp16(int(l[x]) - int(h[x]))
		}
		for j := 0; j < nH-1; j++ {
			lOff := (j + 1) * step
			hpOff := j * step
			hcOff := (j + 1) * step
			peOff := (2 * j) * step
			odOff := (2*j + 1) * step
			neOff := (2*j + 2) * step
			for x := vecCols; x < step; x++ {
				hp := int(h[hpOff+x])
				x2 := clamp16(int(l[lOff+x]) - (hp+int(h[hcOff+x]))/2)
				out[odOff+x] = clamp16((int(out[peOff+x])+int(x2))/2 + 2*hp)
				out[neOff+x] = x2
			}
		}
	} else {
		l0, h0, out0 := l[:step], h[:step], out[:step]
		for x := 0; x < step; x++ {
			out0[x] = clamp16(int(l0[x]) - int(h0[x]))
		}
		for j := 0; j < nH-1; j++ {
			lRow := l[(j+1)*step : (j+2)*step]
			hPrev := h[j*step : (j+1)*step]
			hCur := h[(j+1)*step : (j+2)*step]
			prevEven := out[(2*j)*step : (2*j+1)*step]
			oddRow := out[(2*j+1)*step : (2*j+2)*step]
			nextEven := out[(2*j+2)*step : (2*j+3)*step]
			for x := 0; x < step; x++ {
				hp := int(hPrev[x])
				x2 := clamp16(int(lRow[x]) - (hp+int(hCur[x]))/2)
				oddRow[x] = clamp16((int(prevEven[x])+int(x2))/2 + 2*hp)
				nextEven[x] = x2
			}
		}
	}

	base := 2 * (nH - 1)
	prevEven := out[base*step : (base+1)*step]
	hLast := h[(nH-1)*step : nH*step]
	if nL <= nH {
		oddRow := out[(base+1)*step : (base+2)*step]
		for x := 0; x < step; x++ {
			oddRow[x] = clamp16(int(prevEven[x]) + 2*int(hLast[x]))
		}
		return
	}
	if nL == nH+1 {
		lLast := l[nH*step : (nH+1)*step]
		oddRow := out[(base+1)*step : (base+2)*step]
		evenRow := out[(base+2)*step : (base+3)*step]
		for x := 0; x < step; x++ {
			hl := int(hLast[x])
			x0 := clamp16(int(lLast[x]) - hl)
			oddRow[x] = clamp16((int(x0)+int(prevEven[x]))/2 + 2*hl)
			evenRow[x] = x0
		}
		return
	}
	lPen := l[nH*step : (nH+1)*step]
	lLast := l[(nH+1)*step : (nH+2)*step]
	oddRow1 := out[(base+1)*step : (base+2)*step]
	evenRow := out[(base+2)*step : (base+3)*step]
	oddRow2 := out[(base+3)*step : (base+4)*step]
	for x := 0; x < step; x++ {
		hl := int(hLast[x])
		x0 := clamp16(int(lPen[x]) - hl/2)
		oddRow1[x] = clamp16((int(x0)+int(prevEven[x]))/2 + 2*hl)
		evenRow[x] = x0
		oddRow2[x] = clamp16((int(x0) + int(lLast[x])) / 2)
	}
}

// idwtRowExtrapolate is the unit-stride horizontal progressive_rfx_idwt_x pass:
// nL low and nH high samples (nL is nH+1 or nH+2) into nL+nH samples.
func idwtRowExtrapolate(low, high, dst []int16, nL, nH int) {
	low = low[:nL]
	high = high[:nH]
	dst = dst[:nL+nH]

	h0 := int(high[0])
	l0 := int(low[0])
	x0 := int(clamp16(l0 - h0))
	x2 := x0

	for j := 0; j < nH-1; j++ {
		h1 := int(high[j+1])
		l0 = int(low[j+1])
		x2 = int(clamp16(l0 - (h0+h1)/2))
		x1 := clamp16((x0+x2)/2 + 2*h0)
		dst[2*j] = int16(x0) // #nosec G115 -- clamped
		dst[2*j+1] = x1
		x0 = x2
		h0 = h1
	}

	px := 2 * (nH - 1)
	if nL <= nH+1 {
		if nL <= nH {
			dst[px] = int16(x2) // #nosec G115 -- clamped
			dst[px+1] = clamp16(x2 + 2*h0)
			return
		}
		l0 = int(low[nH])
		x0 = int(clamp16(l0 - h0))
		dst[px] = int16(x2) // #nosec G115 -- clamped
		dst[px+1] = clamp16((x0+x2)/2 + 2*h0)
		dst[px+2] = int16(x0) // #nosec G115 -- clamped
		return
	}
	l0 = int(low[nH])
	x0 = int(clamp16(l0 - h0/2))
	dst[px] = int16(x2) // #nosec G115 -- clamped
	dst[px+1] = clamp16((x0+x2)/2 + 2*h0)
	dst[px+2] = int16(x0) // #nosec G115 -- clamped
	l0 = int(low[nH+1])
	dst[px+3] = clamp16((x0 + l0) / 2)
}

func clamp16(v int) int16 {
	if v < -32768 {
		return -32768
	}
	if v > 32767 {
		return 32767
	}
	return int16(v) // #nosec G115 -- clamped
}
