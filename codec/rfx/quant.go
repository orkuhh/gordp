package rfx

// The 4096 coefficients of a component are laid out band after band
// (MS-RDPRFX 3.1.8.1.7, FreeRDP rfx_quantization.c):
//
//	HL1 0, LH1 1024, HH1 2048    (32×32 each)
//	HL2 3072, LH2 3328, HH2 3584 (16×16 each)
//	HL3 3840, LH3 3904, HH3 3968 (8×8 each)
//	LL3 4032                     (8×8)
const (
	offsetHL1 = 0
	offsetLH1 = 1024
	offsetHH1 = 2048
	offsetHL2 = 3072
	offsetLH2 = 3328
	offsetHH2 = 3584
	offsetHL3 = 3840
	offsetLH3 = 3904
	offsetHH3 = 3968
	offsetLL3 = 4032
)

var dequantBands = [10]struct {
	off, n int
	qIdx   uint8
}{
	{offsetHL1, 1024, 8},
	{offsetLH1, 1024, 7},
	{offsetHH1, 1024, 9},
	{offsetHL2, 256, 5},
	{offsetLH2, 256, 4},
	{offsetHH2, 256, 6},
	{offsetHL3, 64, 2},
	{offsetLH3, 64, 1},
	{offsetHH3, 64, 3},
	{offsetLL3, 64, 0},
}

// dequantize shifts each band left by its quant value less one. q is in
// wire order: LL3, LH3, HL3, HH3, LH2, HL2, HH2, LH1, HL1, HH1. A zero
// value is invalid, as in FreeRDP.
func dequantize(buf []int16, q *quantValues) error {
	if q[0] == 0 || q[1] == 0 || q[2] == 0 || q[3] == 0 || q[4] == 0 ||
		q[5] == 0 || q[6] == 0 || q[7] == 0 || q[8] == 0 || q[9] == 0 {
		return ErrInvalidQuantValues
	}
	buf = buf[:TilePixels]
	if useSIMD {
		for _, b := range dequantBands {
			if sh := q[b.qIdx] - 1; sh != 0 {
				shlInt16SIMD(&buf[b.off], b.n, uint64(sh))
			}
		}
		return nil
	}
	for _, b := range dequantBands {
		sh := q[b.qIdx] - 1
		if sh == 0 {
			continue
		}
		band := buf[b.off : b.off+b.n]
		for i := range band {
			band[i] <<= sh
		}
	}
	return nil
}

// differentialDecode undoes the LL3 band's differential coding: each of
// its 64 coefficients is stored as the difference from the previous.
func differentialDecode(ll3 []int16) {
	ll3 = ll3[:64]
	acc := ll3[0]
	for i := 1; i < len(ll3); i++ {
		acc += ll3[i]
		ll3[i] = acc
	}
}
