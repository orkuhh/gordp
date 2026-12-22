package rfx

// Building blocks other RemoteFX-based codecs reuse (the graphics
// pipeline's RemoteFX Progressive codec). They are the functions the
// tile pipeline itself uses, unchanged.

// RLGRDecode decodes an RLGR1 or RLGR3 (mode) entropy-coded component
// into out's first TilePixels coefficients, as FreeRDP's
// rfx_rlgr_decode: the stream may end at any point and the rest is
// zero. An empty stream, a coefficient that does not fit an int16, or
// an out shorter than TilePixels is an error.
func RLGRDecode(mode uint8, data []byte, out []int16) error {
	if len(out) < TilePixels {
		return ErrRLGRDecodeError
	}
	return rlgrDecode(mode, data, out)
}

// InverseDWT undoes RemoteFX's three-level 2D DWT in place
// (rfx_dwt_2d_decode), with buf in the band layout of MS-RDPRFX
// 3.1.8.1.7. buf and tmp must hold at least TilePixels values each;
// InverseDWT panics if either slice is shorter.
func InverseDWT(buf, tmp []int16) {
	if len(buf) < TilePixels {
		panic("rfx: InverseDWT buf length < TilePixels")
	}
	if len(tmp) < TilePixels {
		panic("rfx: InverseDWT tmp length < TilePixels")
	}
	inverseDWT(buf[:TilePixels], tmp[:TilePixels])
}

// YCbCrToRGBA converts a 64×64 tile's components (11.5 fixed point, Y
// centred on zero) to RGBA pixels (R,G,B,A with A=255) in out, which
// must hold at least TileRGBASize bytes. y, cb, and cr must each hold
// at least TilePixels values; YCbCrToRGBA panics if any slice is shorter.
func YCbCrToRGBA(y, cb, cr []int16, out []byte) {
	if len(y) < TilePixels || len(cb) < TilePixels || len(cr) < TilePixels {
		panic("rfx: YCbCrToRGBA component length < TilePixels")
	}
	if len(out) < TileRGBASize {
		panic("rfx: YCbCrToRGBA out length < TileRGBASize")
	}
	yCbCrToRGBA(y, cb, cr, out)
}
