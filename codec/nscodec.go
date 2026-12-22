package codec

import (
	"encoding/binary"
	"errors"
	"sync"
)

const maxNSCodecSide = 8192

var errNSCodecInvalid = errors.New("nscodec: invalid stream or destination")

var nsClampLUT = func() (t [1024]byte) {
	for i := range t {
		v := i - 512
		if v < 0 {
			t[i] = 0
		} else if v > 255 {
			t[i] = 255
		} else {
			t[i] = byte(v)
		}
	}
	return
}()

func clampByteNS(v int) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}

var nsScratchPool = sync.Pool{
	New: func() any { return &[]byte{} },
}

// NSCodecRLEDecompress decodes a plane of an NSCodec stream to expectedSize bytes.
// When len(data) >= expectedSize, the returned slice aliases data[:expectedSize].
func NSCodecRLEDecompress(data []byte, expectedSize int) []byte {
	if expectedSize <= 0 {
		return nil
	}
	if len(data) >= expectedSize {
		return data[:expectedSize]
	}
	if expectedSize < 4 {
		return nil
	}
	out := make([]byte, expectedSize)
	if !nsCodecRLEInto(out, data) {
		return nil
	}
	return out
}

func nsCodecRLEInto(out, data []byte) bool {
	expectedSize := len(out)
	inLen := len(data)
	si := 0
	pos := 0
	limit := expectedSize - 4
	for pos < limit {
		if si >= inLen {
			return false
		}
		v := data[si]
		si++
		if pos == limit-1 {
			out[pos] = v
			pos++
			break
		}
		if si < inLen && data[si] == v {
			si++
			if si >= inLen {
				return false
			}
			var run uint32
			c := data[si]
			if c < 0xff {
				run = uint32(c) + 2
				si++
			} else {
				if si+5 > inLen {
					return false
				}
				run = binary.LittleEndian.Uint32(data[si+1:])
				si += 5
			}
			if run > uint32(expectedSize-pos) {
				return false
			}
			n := int(run)
			dst := out[pos : pos+n : pos+n]
			if n <= 8 {
				for k := range n {
					dst[k] = v
				}
			} else if n <= 128 {
				v64 := uint64(v) * 0x0101010101010101
				k := 0
				for ; k+8 <= n; k += 8 {
					binary.LittleEndian.PutUint64(dst[k:], v64)
				}
				binary.LittleEndian.PutUint64(dst[n-8:], v64)
			} else {
				v64 := uint64(v) * 0x0101010101010101
				binary.LittleEndian.PutUint64(dst[0:], v64)
				binary.LittleEndian.PutUint64(dst[8:], v64)
				binary.LittleEndian.PutUint64(dst[16:], v64)
				binary.LittleEndian.PutUint64(dst[24:], v64)
				for w := 32; w < n; {
					w += copy(dst[w:], dst[:w])
				}
			}
			pos += n
		} else {
			out[pos] = v
			pos++
		}
	}
	if inLen-si < 4 || expectedSize-pos < 4 {
		return false
	}
	copy(out[pos:pos+4], data[si:si+4])
	return true
}

// DecodeNSCodecToRGBA decodes an NSCodec bitmap stream to RGBA pixels.
func DecodeNSCodecToRGBA(data []byte, width, height int) []byte {
	if len(data) < 20 || width <= 0 || height <= 0 || width > maxNSCodecSide || height > maxNSCodecSide {
		return nil
	}
	rgba := make([]byte, width*height*4)
	if err := DecodeNSCodecInto(rgba, width*4, data, width, height, false); err != nil {
		return nil
	}
	return rgba
}

// DecodeNSCodecInto decodes an NSCodec bitmap stream directly into dst (RGBA,
// 4 bytes per pixel) with row stride dstStride bytes, writing bottom-to-top
// when vFlip is true.
func DecodeNSCodecInto(dst []byte, dstStride int, data []byte, width, height int, vFlip bool) error {
	if len(data) < 20 || width <= 0 || height <= 0 || width > maxNSCodecSide || height > maxNSCodecSide {
		return errNSCodecInvalid
	}
	if dstStride < width*4 || uint64(len(dst)) < uint64(height-1)*uint64(dstStride)+uint64(width)*4 {
		return errNSCodecInvalid
	}
	var counts [4]uint32
	for i := range counts {
		counts[i] = binary.LittleEndian.Uint32(data[4*i:])
	}
	colorLoss, subsampling := int(data[16]), data[17] != 0
	if colorLoss < 1 || colorLoss > 7 {
		return errNSCodecInvalid
	}
	shift := uint(colorLoss - 1)
	rw := roundUpToMultiple(width, 8)
	sizes := [4]int{width * height, width * height, width * height, width * height}
	if subsampling {
		sizes[0] = rw * height
		sizes[1] = (rw / 2) * (roundUpToMultiple(height, 2) / 2)
		sizes[2] = sizes[1]
	}

	rem := uint64(len(data) - 20)
	needScratch := 0
	for i, rawN := range counts {
		if uint64(rawN) > rem {
			return errNSCodecInvalid
		}
		rem -= uint64(rawN)
		n := int(rawN)
		if (i < 3 && n == 0) || (n > 0 && n < sizes[i]) {
			if sizes[i] < 4 && n > 0 {
				return errNSCodecInvalid
			}
			needScratch += sizes[i]
		}
	}
	var slabPtr *[]byte
	var slab []byte
	if needScratch > 0 {
		slabPtr = nsScratchPool.Get().(*[]byte)
		if cap(*slabPtr) < needScratch {
			*slabPtr = make([]byte, needScratch)
		} else {
			*slabPtr = (*slabPtr)[:needScratch]
		}
		slab = *slabPtr
		defer putPooledBuf(&nsScratchPool, slabPtr)
	}

	var planes [4][]byte
	rest := data[20:]
	slabOff := 0
	for i, rawN := range counts {
		if uint64(rawN) > uint64(len(rest)) {
			return errNSCodecInvalid
		}
		n := int(rawN)
		sz := sizes[i]
		switch {
		case n == 0:
			if i < 3 {
				p := slab[slabOff : slabOff+sz]
				slabOff += sz
				fillBytesFF(p)
				planes[i] = p
			}
		case n >= sz:
			if sz <= 0 {
				return errNSCodecInvalid
			}
			planes[i] = rest[:sz]
		default:
			if sz < 4 {
				return errNSCodecInvalid
			}
			p := slab[slabOff : slabOff+sz]
			slabOff += sz
			if !nsCodecRLEInto(p, rest[:n]) {
				return errNSCodecInvalid
			}
			planes[i] = p
		}
		rest = rest[n:]
	}

	hasAlpha := counts[3] != 0
	yPlane, coPlane, cgPlane, aPlane := planes[0], planes[1], planes[2], planes[3]
	if !hasAlpha {
		yStride, cStride := width, width
		if subsampling {
			yStride = rw
			cStride = rw >> 1
		}
		ycocgPlanesToRGBAOpaque(yPlane, coPlane, cgPlane, yStride, cStride, width, height, dst, dstStride, shift, subsampling, vFlip, false)
		return nil
	}

	if subsampling {
		cw := rw >> 1
		for y := range height {
			dstY := y
			if vFlip {
				dstY = height - 1 - y
			}
			yRow := yPlane[y*rw : y*rw+width]
			coRow := coPlane[(y>>1)*cw : (y>>1)*cw+(width+1)>>1]
			cgRow := cgPlane[(y>>1)*cw : (y>>1)*cw+(width+1)>>1]
			aRow := aPlane[y*width : (y+1)*width]
			out := dst[dstY*dstStride : dstY*dstStride+width*4]
			x := 0
			for ; x+1 < width; x += 2 {
				ci := x >> 1
				co := int(int8(coRow[ci] << shift))
				cg := int(int8(cgRow[ci] << shift))
				rb, gb, bb := 512+co-cg, 512+cg, 512-co-cg
				yb := yRow[x : x+2 : x+2]
				ab := aRow[x : x+2 : x+2]
				y0, y1 := int(yb[0]), int(yb[1])
				p0 := uint64(nsClampLUT[uint(y0+rb)&1023]) | uint64(nsClampLUT[uint(y0+gb)&1023])<<8 | uint64(nsClampLUT[uint(y0+bb)&1023])<<16 | uint64(ab[0])<<24
				p1 := uint64(nsClampLUT[uint(y1+rb)&1023]) | uint64(nsClampLUT[uint(y1+gb)&1023])<<8 | uint64(nsClampLUT[uint(y1+bb)&1023])<<16 | uint64(ab[1])<<24
				binary.LittleEndian.PutUint64(out[x*4:], p0|p1<<32)
			}
			if x < width {
				ci := x >> 1
				co := int(int8(coRow[ci] << shift))
				cg := int(int8(cgRow[ci] << shift))
				yv := 512 + int(yRow[x])
				binary.LittleEndian.PutUint32(out[x*4:], uint32(nsClampLUT[uint(yv+co-cg)&1023])|uint32(nsClampLUT[uint(yv+cg)&1023])<<8|uint32(nsClampLUT[uint(yv-co-cg)&1023])<<16|uint32(aRow[x])<<24)
			}
		}
		return nil
	}

	for y := range height {
		dstY := y
		if vFlip {
			dstY = height - 1 - y
		}
		off := y * width
		yRow := yPlane[off : off+width]
		coRow := coPlane[off : off+width]
		cgRow := cgPlane[off : off+width]
		aRow := aPlane[off : off+width]
		out := dst[dstY*dstStride : dstY*dstStride+width*4]
		for x := range width {
			yv := 512 + int(yRow[x])
			co := int(int8(coRow[x] << shift))
			cg := int(int8(cgRow[x] << shift))
			binary.LittleEndian.PutUint32(out[x*4:], uint32(nsClampLUT[uint(yv+co-cg)&1023])|uint32(nsClampLUT[uint(yv+cg)&1023])<<8|uint32(nsClampLUT[uint(yv-co-cg)&1023])<<16|uint32(aRow[x])<<24)
		}
	}
	return nil
}

func fillBytesFF(p []byte) {
	n := len(p)
	if n >= 8 {
		const allFF = ^uint64(0)
		k := 0
		for ; k+8 <= n; k += 8 {
			binary.LittleEndian.PutUint64(p[k:], allFF)
		}
		binary.LittleEndian.PutUint64(p[n-8:], allFF)
		return
	}
	for i := range p {
		p[i] = 0xff
	}
}

func roundUpToMultiple(n, m int) int {
	if m == 0 {
		return n
	}
	if r := n % m; r != 0 {
		return n + m - r
	}
	return n
}
