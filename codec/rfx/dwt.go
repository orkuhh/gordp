package rfx

// inverseDWT undoes the three-level 2D 5/3 LeGall DWT in place, as
// FreeRDP's rfx_dwt_2d_decode: level 3 (8×8 bands at 3840) makes the
// 16×16 LL2 at 3840... into the band area at 3072, level 2 the 32×32 LL1
// into 0, and level 1 the 64×64 picture at 0. tmp holds 4096 values.
func inverseDWT(buf, tmp []int16) {
	idwtBlock(buf[offsetHL3:], tmp, 8)
	idwtBlock(buf[offsetHL2:], tmp, 16)
	idwtBlock(buf[offsetHL1:], tmp, 32)
}

// idwtBlock combines four sw×sw bands at buf (HL, LH, HH, LL in that
// order) into one 2sw×2sw block at buf, as rfx_dwt_2d_decode_block.
// Arithmetic is in int, stored as int16, as FreeRDP's.
func idwtBlock(buf, tmp []int16, sw int) {
	tw := 2 * sw
	n2 := sw * sw
	hl, lh, hh, ll := buf[0:n2], buf[n2:2*n2], buf[2*n2:3*n2], buf[3*n2:4*n2]
	lDst, hDst := tmp[0:sw*tw], tmp[sw*tw:2*sw*tw]

	// Horizontal: LL+HL rows into L, LH+HH rows into H.
	if useAVX2 {
		idwtHorizRowsAVX2(&ll[0], &hl[0], &lDst[0], sw)
		idwtHorizRowsAVX2(&lh[0], &hh[0], &hDst[0], sw)
		out := buf[:tw*tw]
		idwtVerticalAVX2(&lDst[0], &hDst[0], &out[0], sw)
		return
	}
	for y := 0; y < sw; y++ {
		idwtRow(ll[y*sw:(y+1)*sw], hl[y*sw:(y+1)*sw], lDst[y*tw:(y+1)*tw])
		idwtRow(lh[y*sw:(y+1)*sw], hh[y*sw:(y+1)*sw], hDst[y*tw:(y+1)*tw])
	}

	// Vertical: L and H rows into out in row-major order for sequential L1 cache access.
	out := buf[:tw*tw]
	idwtVerticalGo(lDst, hDst, out, sw)
}

func idwtVerticalGo(lDst, hDst, out []int16, sw int) {
	tw := 2 * sw
	l0, h0, out0 := lDst[:tw], hDst[:tw], out[:tw]
	for x := 0; x < tw; x++ {
		out0[x] = int16(int(l0[x]) - int(h0[x]))
	}
	for n := 1; n < sw; n++ {
		lRow := lDst[n*tw : (n+1)*tw]
		hPrevRow := hDst[(n-1)*tw : n*tw]
		hCurRow := hDst[n*tw : (n+1)*tw]
		prevEven := out[(2*n-2)*tw : (2*n-1)*tw]
		oddRow := out[(2*n-1)*tw : (2*n)*tw]
		evenRow := out[(2*n)*tw : (2*n+1)*tw]
		for x := 0; x < tw; x++ {
			hp := int(hPrevRow[x])
			next := int16(int(lRow[x]) - ((hp + int(hCurRow[x]) + 1) >> 1))
			evenRow[x] = next
			oddRow[x] = int16((hp << 1) + ((int(prevEven[x]) + int(next)) >> 1))
		}
	}
	hLast := hDst[(sw-1)*tw : sw*tw]
	prevEven := out[(2*sw-2)*tw : (2*sw-1)*tw]
	lastOdd := out[(2*sw-1)*tw : (2*sw)*tw]
	for x := 0; x < tw; x++ {
		lastOdd[x] = int16((int(hLast[x]) << 1) + int(prevEven[x]))
	}
}

// idwtRow combines a row of low and high coefficients into dst (twice
// as long) in a single pass so even values stay in registers without
// reloading dst.
func idwtRow(low, high, dst []int16) {
	sw := len(low)
	high = high[:sw]
	dst = dst[:2*sw]
	hp := int(high[0])
	prevEven := int16(int(low[0]) - hp)
	dst[0] = prevEven
	for n := 1; n < sw; n++ {
		hc := int(high[n])
		nextEven := int16(int(low[n]) - ((hp + hc + 1) >> 1))
		dst[2*n-1] = int16((hp << 1) + ((int(prevEven) + int(nextEven)) >> 1))
		dst[2*n] = nextEven
		prevEven = nextEven
		hp = hc
	}
	dst[2*sw-1] = int16((hp << 1) + int(prevEven))
}
