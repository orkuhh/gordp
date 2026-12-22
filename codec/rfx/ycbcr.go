package rfx

import "encoding/binary"

// yCbCrToRGBA converts a tile's components (11.5 fixed point, Y centred
// on zero) to RGBA with the ICT inverse of MS-RDPRFX 3.1.8.1.3:
//
//	R = Y + 1.402525 Cr
//	G = Y - 0.343730 Cb - 0.714401 Cr
//	B = Y + 1.769905 Cb
//
// in FreeRDP's fixed point (general_yCbCrToRGB_16s8u_P3AC4R): Y shifted
// by +4096 (128 << 5), the coefficients scaled by 2^16, the result
// shifted right by 16+5 and clamped. FreeRDP's shift floors; this one
// rounds, as the spec's floating-point formula does, which brings the
// MS-RDPRFX 4.2 sample from 751 to 3411 of 4096 pixels exactly matching
// the reference picture (FreeRDP's test only checks it to within ±1).
func yCbCrToRGBA(y, cb, cr []int16, out []byte) {
	y, cb, cr = y[:TilePixels], cb[:TilePixels], cr[:TilePixels]
	out = out[:TileRGBASize]
	if useSIMD {
		yCbCrToRGBASIMD(&y[0], &cb[0], &cr[0], &out[0])
		return
	}
	yCbCrToRGBAGo(y, cb, cr, out)
}

func yCbCrToRGBAGo(y, cb, cr []int16, out []byte) {
	y, cb, cr = y[:TilePixels], cb[:TilePixels], cr[:TilePixels]
	out = out[:TileRGBASize]
	const half = 1 << 20
	for i := range y {
		Y := int32(uint32(int32(y[i])+4096)<<16) + half // #nosec G115 -- wraps as FreeRDP's
		Cb, Cr := int32(cb[i]), int32(cr[i])
		r := clampBits((Y + Cr*91916) >> 21)
		g := clampBits((Y - Cb*22527 - Cr*46819) >> 21)
		b := clampBits((Y + Cb*115992) >> 21)
		binary.LittleEndian.PutUint32(out[i*4:], r|g<<8|b<<16|0xFF000000)
	}
}

// clampBits is clamp8 without branches to mispredict: v below 0 is 0,
// above 255 is 255.
func clampBits(v int32) uint32 {
	if uint32(v) > 255 { // #nosec G115 -- negative v wraps above 255
		return uint32(^(v >> 31)) & 255 // #nosec G115 -- 0 or 255
	}
	return uint32(v) // #nosec G115 -- 0-255
}
