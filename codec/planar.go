package codec

// RDP 6.0 Planar Codec decoder.
//
// References: [MS-RDPEGDI] 2.2.2.5.1 (RDP6_BITMAP_STREAM), 3.1.9 (planar
// compression: colour planes, YCoCg, chroma subsampling, colour loss
// reduction, RLE with scanline deltas), and FreeRDP's
// libfreerdp/codec/planar.c (freerdp_bitmap_decompress_planar), whose
// behaviour this decoder follows.
//
// The same stream is used in two places:
//
//   - 32 bpp bitmap updates (TS_BITMAP_DATA with NO_BITMAP_COMPRESSION_HDR).
//     Like every other bitmap there, the first scanline of the stream is the
//     bottom row of the bitmap (FreeRDP decodes with vFlip=TRUE).
//   - The graphics pipeline ([MS-RDPEGFX] RDPGFX_CODECID_PLANAR, 0x000A, in
//     WireToSurface1). There the first scanline is the top row (FreeRDP
//     decodes with vFlip=FALSE).
//
// The stream itself has no orientation flag: DecodePlanar returns the rows in
// stream order, which is top-down for the graphics pipeline, and
// DecompressPlanar flips them for bitmap updates.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
)

// FormatHeader fields ([MS-RDPEGDI] 2.2.2.5.1).
const (
	PlanarCLLMask       = 0x07 // ColorLossLevel: 0 = ARGB planes, 1..7 = AYCoCg planes
	PlanarFlagCS        = 0x08 // Chroma subsampling (AYCoCg only)
	PlanarFlagRLE       = 0x10 // Planes are RDP 6.0 RLE compressed
	PlanarFlagNoAlpha   = 0x20 // No alpha plane; alpha is 0xFF
	PlanarReservedMask  = 0xC0 // Reserved; FreeRDP ignores these bits
	planarMaxPixelCount = 1 << 28
)

var (
	errPlanarShort   = errors.New("planar: truncated data")
	errPlanarTooMany = errors.New("planar: too many pixels in scanline")
)

// planarCtrlLUT maps each RLE control byte to its (run, raw) counts.
// Field order (run at byte offset 0, raw at byte offset 1) is assumed by
// planarDecodeDeltaRowsAVX2 in codec/simd_amd64.s and
// planarDecodeDeltaRowsSIMD in codec/simd_arm64.s.
var planarCtrlLUT [256]struct{ run, raw uint8 }

// planarZigZagLUT maps each raw delta byte v to its signed mod-256 delta (v>>1)^-(v&1).
var planarZigZagLUT [256]byte

func init() {
	for b := range 256 {
		run := b & 0x0F
		raw := b >> 4
		switch run {
		case 1:
			run, raw = raw+16, 0
		case 2:
			run, raw = raw+32, 0
		}
		planarCtrlLUT[b].run = uint8(run)
		planarCtrlLUT[b].raw = uint8(raw)
		v := byte(b)
		planarZigZagLUT[b] = (v >> 1) ^ -(v & 1)
	}
}

// DecodePlanar decodes an RDP 6.0 planar bitmap stream of width×height pixels.
//
// The result is width*height*4 bytes of RGBA: per pixel the bytes R, G, B, A,
// rows packed with no padding (stride width*4), rows in the order the stream
// stores them. That order is top-down for the graphics pipeline
// (RDPGFX_CODECID_PLANAR); for bitmap updates, which are bottom-up, use
// DecompressPlanar. A is taken from the alpha plane, or is 255 when the
// format header's NA flag is set.
//
// AYCoCg streams (ColorLossLevel 1..7), with or without chroma subsampling,
// are converted to RGB. It never panics: corrupt or truncated input returns
// an error.
func DecodePlanar(src []byte, width, height int) ([]byte, error) {
	return decodePlanar(src, width, height, false)
}

// DecodePlanarInto decodes an RDP 6.0 planar bitmap stream of width×height
// pixels directly into dst (RGBA, 4 bytes per pixel) with row stride dstStride
// bytes, writing bottom-to-top when vFlip is true.
func DecodePlanarInto(dst []byte, dstStride int, src []byte, width, height int, vFlip bool) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("planar: bad size %d×%d", width, height)
	}
	if width > planarMaxPixelCount/height {
		return fmt.Errorf("planar: size %d×%d too large", width, height)
	}
	if dstStride < width*4 || uint64(len(dst)) < uint64(height-1)*uint64(dstStride)+uint64(width)*4 {
		return fmt.Errorf("planar: destination too small for %d×%d with stride %d", width, height, dstStride)
	}
	return decodePlanarInto(dst, dstStride, src, width, height, vFlip)
}

var planarSlabPool = sync.Pool{
	New: func() any { return &[]byte{} },
}

func decodePlanar(src []byte, width, height int, vFlip bool) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("planar: bad size %d×%d", width, height)
	}
	if width > planarMaxPixelCount/height {
		return nil, fmt.Errorf("planar: size %d×%d too large", width, height)
	}
	if len(src) < 1 {
		return nil, errPlanarShort
	}
	stride := width * 4
	out := make([]byte, height*stride)
	if err := decodePlanarInto(out, stride, src, width, height, vFlip); err != nil {
		return nil, err
	}
	return out, nil
}

func decodePlanarInto(out []byte, stride int, src []byte, width, height int, vFlip bool) error {
	if len(src) < 1 {
		return errPlanarShort
	}

	hdr := src[0]
	cll := int(hdr & PlanarCLLMask)
	cs := hdr&PlanarFlagCS != 0
	rle := hdr&PlanarFlagRLE != 0
	alpha := hdr&PlanarFlagNoAlpha == 0

	if cs && cll == 0 {
		return errors.New("planar: chroma subsampling without YCoCg")
	}

	type plane struct {
		w, h int
		data []byte
	}
	cw, ch := width, height
	if cs {
		cw, ch = (width+1)/2, (height+1)/2
	}
	var pArr [4]plane
	nPlanes := 0
	var pA *plane
	if alpha {
		pArr[nPlanes] = plane{w: width, h: height}
		pA = &pArr[nPlanes]
		nPlanes++
	}
	p0 := &pArr[nPlanes]
	*p0 = plane{w: width, h: height}
	nPlanes++
	p1 := &pArr[nPlanes]
	*p1 = plane{w: cw, h: ch}
	nPlanes++
	p2 := &pArr[nPlanes]
	*p2 = plane{w: cw, h: ch}
	nPlanes++
	planes := pArr[:nPlanes]

	data := src[1:]
	if rle {
		totalBytes := 0
		for i := range planes {
			totalBytes += planes[i].w * planes[i].h
		}
		slabPtr := planarSlabPool.Get().(*[]byte)
		if cap(*slabPtr) < totalBytes {
			*slabPtr = make([]byte, totalBytes)
		} else {
			*slabPtr = (*slabPtr)[:totalBytes]
		}
		slab := *slabPtr
		defer putPooledBuf(&planarSlabPool, slabPtr)
		pos := 0
		slabOff := 0
		for i := range planes {
			planeLen := planes[i].w * planes[i].h
			planes[i].data = slab[slabOff : slabOff+planeLen]
			slabOff += planeLen
			n, err := planarDecodePlaneRLE(data[pos:], planes[i].data, planes[i].w, planes[i].h)
			if err != nil {
				return err
			}
			pos += n
		}
	} else {
		pos := 0
		for i := range planes {
			n := planes[i].w * planes[i].h
			if len(data)-pos < n {
				return errPlanarShort
			}
			planes[i].data = data[pos : pos+n]
			pos += n
		}
	}

	if cll == 0 {
		n16 := width >> 4
		vecEnd := n16 << 4
		for y := range height {
			dstY := y
			if vFlip {
				dstY = height - 1 - y
			}
			srcOff := y * width
			p0Row := p0.data[srcOff : srcOff+width]
			p1Row := p1.data[srcOff : srcOff+width]
			p2Row := p2.data[srcOff : srcOff+width]
			outRow := out[dstY*stride : dstY*stride+width*4]
			if pA != nil {
				pARow := pA.data[srcOff : srcOff+width]
				x := 0
				if useSIMD && n16 > 0 {
					planarRGBARowSIMD(&p0Row[0], &p1Row[0], &p2Row[0], &pARow[0], &outRow[0], n16)
					x = vecEnd
				}
				for ; x < width; x++ {
					binary.LittleEndian.PutUint32(outRow[x*4:], uint32(p0Row[x])|uint32(p1Row[x])<<8|uint32(p2Row[x])<<16|uint32(pARow[x])<<24)
				}
			} else {
				x := 0
				if useSIMD && n16 > 0 {
					planarRGBRowOpaqueSIMD(&p0Row[0], &p1Row[0], &p2Row[0], &outRow[0], n16)
					x = vecEnd
				}
				for ; x+1 < width; x += 2 {
					p0b := p0Row[x : x+2 : x+2]
					p1b := p1Row[x : x+2 : x+2]
					p2b := p2Row[x : x+2 : x+2]
					v0 := uint64(p0b[0]) | uint64(p1b[0])<<8 | uint64(p2b[0])<<16 | 0xFF000000
					v1 := uint64(p0b[1]) | uint64(p1b[1])<<8 | uint64(p2b[1])<<16 | 0xFF000000
					binary.LittleEndian.PutUint64(outRow[x*4:], v0|v1<<32)
				}
				if x < width {
					binary.LittleEndian.PutUint32(outRow[x*4:], uint32(p0Row[x])|uint32(p1Row[x])<<8|uint32(p2Row[x])<<16|0xFF000000)
				}
			}
		}
		return nil
	}

	shift := uint(cll - 1)
	if pA != nil {
		cStride := width
		if cs {
			cStride = cw
		}
		ycocgPlanesToRGBAAlpha(p0.data, p1.data, p2.data, pA.data, width, cStride, width, width, height, out, stride, shift, cs, vFlip)
		return nil
	}

	// Opaque AYCoCg (NoAlpha): R and B are swapped vs NSCodec.
	ycocgPlanesToRGBAOpaque(p0.data, p1.data, p2.data, width, cw, width, height, out, stride, shift, cs, vFlip, true)
	return nil
}

// ycocgPlanesToRGBAOpaque converts opaque Y, Co, Cg planes to RGBA into dst
// with row stride dstStride. Supports 2x2 chroma subsampling (cs=true), vertical
// flip (vFlip=true), and swapped R/B order (swapRB=true for Planar NA).
func ycocgPlanesToRGBAOpaque(yPlane, coPlane, cgPlane []byte, yStride, cStride, width, height int, dst []byte, dstStride int, shift uint, cs, vFlip, swapRB bool) {
	n16 := width >> 4
	vecEnd := n16 << 4
	shift8 := uint64(8 + shift)
	swapFlag := 0
	if swapRB {
		swapFlag = 1
	}

	if cs {
		// Process 2 rows at a time sharing the same subsampled Co/Cg chroma row.
		y := 0
		for ; y+1 < height; y += 2 {
			dstY0, dstY1 := y, y+1
			if vFlip {
				dstY0, dstY1 = height-1-y, height-2-y
			}
			yRow0 := yPlane[y*yStride : y*yStride+width]
			yRow1 := yPlane[(y+1)*yStride : (y+1)*yStride+width]
			cOff := (y >> 1) * cStride
			coRow := coPlane[cOff : cOff+(width+1)>>1]
			cgRow := cgPlane[cOff : cOff+(width+1)>>1]
			out0 := dst[dstY0*dstStride : dstY0*dstStride+width*4]
			out1 := dst[dstY1*dstStride : dstY1*dstStride+width*4]

			x := 0
			if useSIMD && n16 > 0 {
				yCoCg420Row2OpaqueSIMD(&yRow0[0], &yRow1[0], &coRow[0], &cgRow[0], &out0[0], &out1[0], n16, shift8, swapFlag)
				x = vecEnd
			}
			if swapRB {
				for ; x+1 < width; x += 2 {
					cx := x >> 1
					co := int(int8(coRow[cx] << shift))
					cg := int(int8(cgRow[cx] << shift))
					rb, gb, bb := 512-co-cg, 512+cg, 512+co-cg
					ya0, ya1 := int(yRow0[x]), int(yRow0[x+1])
					p0 := uint64(nsClampLUT[uint(ya0+rb)&1023]) | uint64(nsClampLUT[uint(ya0+gb)&1023])<<8 | uint64(nsClampLUT[uint(ya0+bb)&1023])<<16 | 0xFF000000
					p1 := uint64(nsClampLUT[uint(ya1+rb)&1023]) | uint64(nsClampLUT[uint(ya1+gb)&1023])<<8 | uint64(nsClampLUT[uint(ya1+bb)&1023])<<16 | 0xFF000000
					binary.LittleEndian.PutUint64(out0[x*4:], p0|p1<<32)
					yb0, yb1 := int(yRow1[x]), int(yRow1[x+1])
					q0 := uint64(nsClampLUT[uint(yb0+rb)&1023]) | uint64(nsClampLUT[uint(yb0+gb)&1023])<<8 | uint64(nsClampLUT[uint(yb0+bb)&1023])<<16 | 0xFF000000
					q1 := uint64(nsClampLUT[uint(yb1+rb)&1023]) | uint64(nsClampLUT[uint(yb1+gb)&1023])<<8 | uint64(nsClampLUT[uint(yb1+bb)&1023])<<16 | 0xFF000000
					binary.LittleEndian.PutUint64(out1[x*4:], q0|q1<<32)
				}
				if x < width {
					cx := x >> 1
					co := int(int8(coRow[cx] << shift))
					cg := int(int8(cgRow[cx] << shift))
					rb, gb, bb := 512-co-cg, 512+cg, 512+co-cg
					ya := int(yRow0[x])
					yb := int(yRow1[x])
					binary.LittleEndian.PutUint32(out0[x*4:], uint32(nsClampLUT[uint(ya+rb)&1023])|uint32(nsClampLUT[uint(ya+gb)&1023])<<8|uint32(nsClampLUT[uint(ya+bb)&1023])<<16|0xFF000000)
					binary.LittleEndian.PutUint32(out1[x*4:], uint32(nsClampLUT[uint(yb+rb)&1023])|uint32(nsClampLUT[uint(yb+gb)&1023])<<8|uint32(nsClampLUT[uint(yb+bb)&1023])<<16|0xFF000000)
				}
			} else {
				for ; x+1 < width; x += 2 {
					cx := x >> 1
					co := int(int8(coRow[cx] << shift))
					cg := int(int8(cgRow[cx] << shift))
					rb, gb, bb := 512+co-cg, 512+cg, 512-co-cg
					ya0, ya1 := int(yRow0[x]), int(yRow0[x+1])
					p0 := uint64(nsClampLUT[uint(ya0+rb)&1023]) | uint64(nsClampLUT[uint(ya0+gb)&1023])<<8 | uint64(nsClampLUT[uint(ya0+bb)&1023])<<16 | 0xFF000000
					p1 := uint64(nsClampLUT[uint(ya1+rb)&1023]) | uint64(nsClampLUT[uint(ya1+gb)&1023])<<8 | uint64(nsClampLUT[uint(ya1+bb)&1023])<<16 | 0xFF000000
					binary.LittleEndian.PutUint64(out0[x*4:], p0|p1<<32)
					yb0, yb1 := int(yRow1[x]), int(yRow1[x+1])
					q0 := uint64(nsClampLUT[uint(yb0+rb)&1023]) | uint64(nsClampLUT[uint(yb0+gb)&1023])<<8 | uint64(nsClampLUT[uint(yb0+bb)&1023])<<16 | 0xFF000000
					q1 := uint64(nsClampLUT[uint(yb1+rb)&1023]) | uint64(nsClampLUT[uint(yb1+gb)&1023])<<8 | uint64(nsClampLUT[uint(yb1+bb)&1023])<<16 | 0xFF000000
					binary.LittleEndian.PutUint64(out1[x*4:], q0|q1<<32)
				}
				if x < width {
					cx := x >> 1
					co := int(int8(coRow[cx] << shift))
					cg := int(int8(cgRow[cx] << shift))
					rb, gb, bb := 512+co-cg, 512+cg, 512-co-cg
					ya := int(yRow0[x])
					yb := int(yRow1[x])
					binary.LittleEndian.PutUint32(out0[x*4:], uint32(nsClampLUT[uint(ya+rb)&1023])|uint32(nsClampLUT[uint(ya+gb)&1023])<<8|uint32(nsClampLUT[uint(ya+bb)&1023])<<16|0xFF000000)
					binary.LittleEndian.PutUint32(out1[x*4:], uint32(nsClampLUT[uint(yb+rb)&1023])|uint32(nsClampLUT[uint(yb+gb)&1023])<<8|uint32(nsClampLUT[uint(yb+bb)&1023])<<16|0xFF000000)
				}
			}
		}
		// Odd trailing row if height is odd.
		if y < height {
			dstY := y
			if vFlip {
				dstY = height - 1 - y
			}
			yRow := yPlane[y*yStride : y*yStride+width]
			cOff := (y >> 1) * cStride
			coRow := coPlane[cOff : cOff+(width+1)>>1]
			cgRow := cgPlane[cOff : cOff+(width+1)>>1]
			outRow := dst[dstY*dstStride : dstY*dstStride+width*4]
			x := 0
			if useSIMD && n16 > 0 {
				yCoCg420RowOpaqueSIMD(&yRow[0], &coRow[0], &cgRow[0], &outRow[0], n16, shift8, swapFlag)
				x = vecEnd
			}
			for ; x < width; x++ {
				cx := x >> 1
				co := int(int8(coRow[cx] << shift))
				cg := int(int8(cgRow[cx] << shift))
				yy := 512 + int(yRow[x])
				if swapRB {
					binary.LittleEndian.PutUint32(outRow[x*4:], uint32(nsClampLUT[uint(yy-co-cg)&1023])|uint32(nsClampLUT[uint(yy+cg)&1023])<<8|uint32(nsClampLUT[uint(yy+co-cg)&1023])<<16|0xFF000000)
				} else {
					binary.LittleEndian.PutUint32(outRow[x*4:], uint32(nsClampLUT[uint(yy+co-cg)&1023])|uint32(nsClampLUT[uint(yy+cg)&1023])<<8|uint32(nsClampLUT[uint(yy-co-cg)&1023])<<16|0xFF000000)
				}
			}
		}
		return
	}

	// 4:4:4 YCoCg (no subsampling).
	for y := range height {
		dstY := y
		if vFlip {
			dstY = height - 1 - y
		}
		yOff := y * yStride
		cOff := y * cStride
		yRow := yPlane[yOff : yOff+width]
		coRow := coPlane[cOff : cOff+width]
		cgRow := cgPlane[cOff : cOff+width]
		outRow := dst[dstY*dstStride : dstY*dstStride+width*4]
		x := 0
		if useSIMD && n16 > 0 {
			yCoCg444RowOpaqueSIMD(&yRow[0], &coRow[0], &cgRow[0], &outRow[0], n16, shift8, swapFlag)
			x = vecEnd
		}
		if swapRB {
			for ; x < width; x++ {
				yy := 512 + int(yRow[x])
				co := int(int8(coRow[x] << shift))
				cg := int(int8(cgRow[x] << shift))
				binary.LittleEndian.PutUint32(outRow[x*4:], uint32(nsClampLUT[uint(yy-co-cg)&1023])|uint32(nsClampLUT[uint(yy+cg)&1023])<<8|uint32(nsClampLUT[uint(yy+co-cg)&1023])<<16|0xFF000000)
			}
		} else {
			for ; x < width; x++ {
				yy := 512 + int(yRow[x])
				co := int(int8(coRow[x] << shift))
				cg := int(int8(cgRow[x] << shift))
				binary.LittleEndian.PutUint32(outRow[x*4:], uint32(nsClampLUT[uint(yy+co-cg)&1023])|uint32(nsClampLUT[uint(yy+cg)&1023])<<8|uint32(nsClampLUT[uint(yy-co-cg)&1023])<<16|0xFF000000)
			}
		}
	}
}

// ycocgPlanesToRGBAAlpha converts Y, Co, Cg and A planes to RGBA into dst
// with row stride dstStride. Supports 2x2 chroma subsampling (cs=true) and
// vertical flip (vFlip=true). R = clamp(Y+Co-Cg), G = clamp(Y+Cg),
// B = clamp(Y-Co-Cg); alpha comes from the A plane.
func ycocgPlanesToRGBAAlpha(yPlane, coPlane, cgPlane, aPlane []byte, yStride, cStride, aStride, width, height int, dst []byte, dstStride int, shift uint, cs, vFlip bool) {
	n16 := width >> 4
	vecEnd := n16 << 4
	shift8 := uint64(8 + shift)

	if cs {
		// Process 2 rows at a time sharing the same subsampled Co/Cg chroma row.
		y := 0
		for ; y+1 < height; y += 2 {
			dstY0, dstY1 := y, y+1
			if vFlip {
				dstY0, dstY1 = height-1-y, height-2-y
			}
			yRow0 := yPlane[y*yStride : y*yStride+width]
			yRow1 := yPlane[(y+1)*yStride : (y+1)*yStride+width]
			aRow0 := aPlane[y*aStride : y*aStride+width]
			aRow1 := aPlane[(y+1)*aStride : (y+1)*aStride+width]
			cOff := (y >> 1) * cStride
			coRow := coPlane[cOff : cOff+(width+1)>>1]
			cgRow := cgPlane[cOff : cOff+(width+1)>>1]
			out0 := dst[dstY0*dstStride : dstY0*dstStride+width*4]
			out1 := dst[dstY1*dstStride : dstY1*dstStride+width*4]

			x := 0
			if useSIMD && n16 > 0 {
				yCoCg420Row2AlphaSIMD(&yRow0[0], &yRow1[0], &coRow[0], &cgRow[0], &aRow0[0], &aRow1[0], &out0[0], &out1[0], n16, shift8)
				x = vecEnd
			}
			for ; x+1 < width; x += 2 {
				cx := x >> 1
				co := int(int8(coRow[cx] << shift))
				cg := int(int8(cgRow[cx] << shift))
				rb, gb, bb := 512+co-cg, 512+cg, 512-co-cg
				ya0, ya1 := int(yRow0[x]), int(yRow0[x+1])
				p0 := uint64(nsClampLUT[uint(ya0+rb)&1023]) | uint64(nsClampLUT[uint(ya0+gb)&1023])<<8 | uint64(nsClampLUT[uint(ya0+bb)&1023])<<16 | uint64(aRow0[x])<<24
				p1 := uint64(nsClampLUT[uint(ya1+rb)&1023]) | uint64(nsClampLUT[uint(ya1+gb)&1023])<<8 | uint64(nsClampLUT[uint(ya1+bb)&1023])<<16 | uint64(aRow0[x+1])<<24
				binary.LittleEndian.PutUint64(out0[x*4:], p0|p1<<32)
				yb0, yb1 := int(yRow1[x]), int(yRow1[x+1])
				q0 := uint64(nsClampLUT[uint(yb0+rb)&1023]) | uint64(nsClampLUT[uint(yb0+gb)&1023])<<8 | uint64(nsClampLUT[uint(yb0+bb)&1023])<<16 | uint64(aRow1[x])<<24
				q1 := uint64(nsClampLUT[uint(yb1+rb)&1023]) | uint64(nsClampLUT[uint(yb1+gb)&1023])<<8 | uint64(nsClampLUT[uint(yb1+bb)&1023])<<16 | uint64(aRow1[x+1])<<24
				binary.LittleEndian.PutUint64(out1[x*4:], q0|q1<<32)
			}
			if x < width {
				cx := x >> 1
				co := int(int8(coRow[cx] << shift))
				cg := int(int8(cgRow[cx] << shift))
				ya := 512 + int(yRow0[x])
				yb := 512 + int(yRow1[x])
				binary.LittleEndian.PutUint32(out0[x*4:], uint32(nsClampLUT[uint(ya+co-cg)&1023])|uint32(nsClampLUT[uint(ya+cg)&1023])<<8|uint32(nsClampLUT[uint(ya-co-cg)&1023])<<16|uint32(aRow0[x])<<24)
				binary.LittleEndian.PutUint32(out1[x*4:], uint32(nsClampLUT[uint(yb+co-cg)&1023])|uint32(nsClampLUT[uint(yb+cg)&1023])<<8|uint32(nsClampLUT[uint(yb-co-cg)&1023])<<16|uint32(aRow1[x])<<24)
			}
		}
		// Odd trailing row if height is odd.
		if y < height {
			dstY := y
			if vFlip {
				dstY = height - 1 - y
			}
			yRow := yPlane[y*yStride : y*yStride+width]
			aRow := aPlane[y*aStride : y*aStride+width]
			cOff := (y >> 1) * cStride
			coRow := coPlane[cOff : cOff+(width+1)>>1]
			cgRow := cgPlane[cOff : cOff+(width+1)>>1]
			outRow := dst[dstY*dstStride : dstY*dstStride+width*4]
			x := 0
			if useSIMD && n16 > 0 {
				yCoCg420RowAlphaSIMD(&yRow[0], &coRow[0], &cgRow[0], &aRow[0], &outRow[0], n16, shift8)
				x = vecEnd
			}
			for ; x < width; x++ {
				cx := x >> 1
				co := int(int8(coRow[cx] << shift))
				cg := int(int8(cgRow[cx] << shift))
				yy := 512 + int(yRow[x])
				binary.LittleEndian.PutUint32(outRow[x*4:], uint32(nsClampLUT[uint(yy+co-cg)&1023])|uint32(nsClampLUT[uint(yy+cg)&1023])<<8|uint32(nsClampLUT[uint(yy-co-cg)&1023])<<16|uint32(aRow[x])<<24)
			}
		}
		return
	}

	// 4:4:4 YCoCg with alpha.
	for y := range height {
		dstY := y
		if vFlip {
			dstY = height - 1 - y
		}
		yRow := yPlane[y*yStride : y*yStride+width]
		coRow := coPlane[y*cStride : y*cStride+width]
		cgRow := cgPlane[y*cStride : y*cStride+width]
		aRow := aPlane[y*aStride : y*aStride+width]
		outRow := dst[dstY*dstStride : dstY*dstStride+width*4]
		x := 0
		if useSIMD && n16 > 0 {
			yCoCg444RowAlphaSIMD(&yRow[0], &coRow[0], &cgRow[0], &aRow[0], &outRow[0], n16, shift8)
			x = vecEnd
		}
		for ; x < width; x++ {
			yy := 512 + int(yRow[x])
			co := int(int8(coRow[x] << shift))
			cg := int(int8(cgRow[x] << shift))
			binary.LittleEndian.PutUint32(outRow[x*4:], uint32(nsClampLUT[uint(yy+co-cg)&1023])|uint32(nsClampLUT[uint(yy+cg)&1023])<<8|uint32(nsClampLUT[uint(yy-co-cg)&1023])<<16|uint32(aRow[x])<<24)
		}
	}
}

// DecompressPlanar decodes a planar bitmap from a 32 bpp bitmap update
// (TS_BITMAP_DATA), whose rows are stored bottom-up, and returns top-down
// RGBA (R, G, B, A per pixel, stride width*4; A from the alpha plane, or 255
// when there is none). It returns nil on corrupt or truncated data.
func DecompressPlanar(src []byte, width, height int) []byte {
	rgba, err := decodePlanar(src, width, height, true)
	if err != nil {
		return nil
	}
	return rgba
}

// planarDecodePlaneRLE decodes one RLE plane of w×h into dst (len >= w*h),
// in stream order, and returns the bytes consumed (FreeRDP
// planar_decompress_plane_rle_only).
//
// The first scanline holds absolute values. Every later scanline holds
// deltas to the scanline before it, sign-magnitude coded (even v: +v/2, odd
// v: -(v/2)-1), and added modulo 256: the encoder truncates the difference
// to 8 bits, so a delta of +255 arrives as -1.
func planarDecodePlaneRLE(src, dst []byte, w, h int) (int, error) {
	if len(dst) < w*h {
		return 0, errors.New("planar: plane buffer too small")
	}
	pos := 0
	srcLen := len(src)

	// Row 0: absolute values.
	{
		row := dst[:w]
		var pixel byte
		for x := 0; x < w; {
			if pos >= srcLen {
				return 0, errPlanarShort
			}
			ctrl := planarCtrlLUT[src[pos]]
			pos++
			run, raw := int(ctrl.run), int(ctrl.raw)
			if x+raw+run > w {
				return 0, errors.New("planar: too many pixels in scanline")
			}
			if srcLen-pos < raw {
				return 0, errPlanarShort
			}
			if raw > 0 {
				copy(row[x:x+raw], src[pos:pos+raw])
				pixel = row[x+raw-1]
				pos += raw
				x += raw
			}
			if run > 0 {
				rEnd := x + run
				if run <= 8 {
					for ; x < rEnd; x++ {
						row[x] = pixel
					}
				} else {
					v64 := uint64(pixel) * 0x0101010101010101
					for ; x+8 <= rEnd; x += 8 {
						binary.LittleEndian.PutUint64(row[x:], v64)
					}
					for ; x < rEnd; x++ {
						row[x] = pixel
					}
				}
			}
		}
	}

	// Rows 1..h-1: modulo-256 deltas to the scanline above.
	if h > 1 && useSIMD {
		if pos >= srcLen {
			return 0, errPlanarShort
		}
		n := planarDecodeDeltaRowsSIMD(&src[pos], srcLen-pos, &dst[0], w, h-1, &planarCtrlLUT[0].run, &planarZigZagLUT[0])
		if n >= 0 {
			return pos + n, nil
		}
		if n == -2 {
			return 0, errPlanarTooMany
		}
		return 0, errPlanarShort
	}

	for y := 1; y < h; y++ {
		row := dst[y*w : (y+1)*w]
		prev := dst[(y-1)*w : y*w]
		var dp byte
		for x := 0; x < w; {
			if pos >= srcLen {
				return 0, errPlanarShort
			}
			ctrl := planarCtrlLUT[src[pos]]
			pos++
			run, raw := int(ctrl.run), int(ctrl.raw)
			if x+raw+run > w {
				return 0, errPlanarTooMany
			}
			if srcLen-pos < raw {
				return 0, errPlanarShort
			}
			if raw > 0 {
				r := row[x : x+raw : x+raw]
				p := prev[x : x+raw : x+raw]
				s := src[pos : pos+raw : pos+raw]
				k := 0
				if raw >= 8 {
					v := binary.LittleEndian.Uint64(s)
					odd := v & 0x0101010101010101
					deltas := ((v >> 1) & 0x7f7f7f7f7f7f7f7f) ^ ((odd << 8) - odd)
					a := binary.LittleEndian.Uint64(p)
					lo := (a & 0x7f7f7f7f7f7f7f7f) + (deltas & 0x7f7f7f7f7f7f7f7f)
					binary.LittleEndian.PutUint64(r, lo^((a^deltas)&0x8080808080808080))
					dp = byte(deltas >> 56)
					k = 8
				}
				for ; k < raw; k++ {
					dp = planarZigZagLUT[s[k]]
					r[k] = p[k] + dp
				}
				pos += raw
				x += raw
			}
			if run > 0 {
				r := row[x : x+run : x+run]
				p := prev[x : x+run : x+run]
				if dp == 0 {
					if run <= 16 {
						k := 0
						for ; k+8 <= run; k += 8 {
							binary.LittleEndian.PutUint64(r[k:], binary.LittleEndian.Uint64(p[k:]))
						}
						for ; k < run; k++ {
							r[k] = p[k]
						}
					} else {
						copy(r, p)
					}
				} else if run >= 8 {
					dp8 := uint64(dp) * 0x0101010101010101
					dpLo := dp8 & 0x7f7f7f7f7f7f7f7f
					k := 0
					for ; k+8 <= run; k += 8 {
						a := binary.LittleEndian.Uint64(p[k:])
						lo := (a & 0x7f7f7f7f7f7f7f7f) + dpLo
						binary.LittleEndian.PutUint64(r[k:], lo^((a^dp8)&0x8080808080808080))
					}
					for ; k < run; k++ {
						r[k] = p[k] + dp
					}
				} else {
					for k := range run {
						r[k] = p[k] + dp
					}
				}
				x += run
			}
		}
	}
	return pos, nil
}
