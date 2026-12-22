package codec

import "encoding/binary"

// PixelFormat defines the operations for a specific pixel bit depth in RLE decompression.
type PixelFormat[T uint8 | uint16 | uint32] struct {
	BytesPerPixel int
	WhitePixel    T
	BlackPixel    T
	ReadPixel     func(data []byte, idx int) T
	WritePixel    func(data []byte, idx int, pixel T)
}

// Pixel8 defines the 8-bit pixel format (1 byte per pixel).
var Pixel8 = PixelFormat[uint8]{
	BytesPerPixel: 1,
	WhitePixel:    0xFF,
	BlackPixel:    0x00,
	ReadPixel: func(data []byte, idx int) uint8 {
		if idx >= len(data) {
			return 0
		}
		return data[idx]
	},
	WritePixel: func(data []byte, idx int, pixel uint8) {
		if idx >= len(data) {
			return
		}
		data[idx] = pixel
	},
}

// Pixel15 defines the 15-bit pixel format (2 bytes per pixel, RGB555).
var Pixel15 = PixelFormat[uint16]{
	BytesPerPixel: 2,
	WhitePixel:    0x7FFF,
	BlackPixel:    0x0000,
	ReadPixel: func(data []byte, idx int) uint16 {
		if idx+1 >= len(data) {
			return 0
		}
		return uint16(data[idx]) | (uint16(data[idx+1]) << 8)
	},
	WritePixel: func(data []byte, idx int, pixel uint16) {
		if idx+1 >= len(data) {
			return
		}
		data[idx] = byte(pixel & 0xFF)
		data[idx+1] = byte((pixel >> 8) & 0xFF)
	},
}

// Pixel16 defines the 16-bit pixel format (2 bytes per pixel, RGB565).
var Pixel16 = PixelFormat[uint16]{
	BytesPerPixel: 2,
	WhitePixel:    0xFFFF,
	BlackPixel:    0x0000,
	ReadPixel: func(data []byte, idx int) uint16 {
		if idx+1 >= len(data) {
			return 0
		}
		return uint16(data[idx]) | (uint16(data[idx+1]) << 8)
	},
	WritePixel: func(data []byte, idx int, pixel uint16) {
		if idx+1 >= len(data) {
			return
		}
		data[idx] = byte(pixel & 0xFF)
		data[idx+1] = byte((pixel >> 8) & 0xFF)
	},
}

// Pixel24 defines the 24-bit pixel format (3 bytes per pixel, RGB888).
var Pixel24 = PixelFormat[uint32]{
	BytesPerPixel: 3,
	WhitePixel:    0xFFFFFF,
	BlackPixel:    0x000000,
	ReadPixel: func(data []byte, idx int) uint32 {
		if idx+2 >= len(data) {
			return 0
		}
		return uint32(data[idx]) | (uint32(data[idx+1]) << 8) | (uint32(data[idx+2]) << 16)
	},
	WritePixel: func(data []byte, idx int, pixel uint32) {
		if idx+2 >= len(data) {
			return
		}
		data[idx] = byte(pixel & 0xFF)
		data[idx+1] = byte((pixel >> 8) & 0xFF)
		data[idx+2] = byte((pixel >> 16) & 0xFF)
	},
}

// Pixel32 defines the 32-bit pixel format (4 bytes per pixel, RGBA8888).
var Pixel32 = PixelFormat[uint32]{
	BytesPerPixel: 4,
	WhitePixel:    0xFFFFFFFF,
	BlackPixel:    0x00000000,
	ReadPixel: func(data []byte, idx int) uint32 {
		if idx+3 >= len(data) {
			return 0
		}
		return uint32(data[idx]) | (uint32(data[idx+1]) << 8) |
			(uint32(data[idx+2]) << 16) | (uint32(data[idx+3]) << 24)
	},
	WritePixel: func(data []byte, idx int, pixel uint32) {
		if idx+3 >= len(data) {
			return
		}
		data[idx] = byte(pixel & 0xFF)
		data[idx+1] = byte((pixel >> 8) & 0xFF)
		data[idx+2] = byte((pixel >> 16) & 0xFF)
		data[idx+3] = byte((pixel >> 24) & 0xFF)
	},
}

// Compact RLE order opcodes for 256-entry header lookup.
const (
	rleOpUnknown uint8 = iota
	rleOpBgRun
	rleOpFgRun
	rleOpSetFgRun
	rleOpDither
	rleOpColorRun
	rleOpColorImg
	rleOpFgBg
	rleOpSetFgBg
	rleOpSpecFgBg1
	rleOpSpecFgBg2
	rleOpWhite
	rleOpBlack
)

type rleOrderEntry struct {
	op     uint8
	hdrLen uint8 // 1, 2, or 3
	val    uint8 // immediate run length (hdrLen==1) or additive bias (hdrLen==2)
	_      uint8
}

var rleOrderTable = func() [256]rleOrderEntry {
	var t [256]rleOrderEntry
	for b := 0; b < 256; b++ {
		hdr := byte(b)
		code := ExtractCodeID(hdr)
		switch code {
		case RegularBgRun:
			if l := hdr & maskRegularRunLength; l == 0 {
				t[b] = rleOrderEntry{op: rleOpBgRun, hdrLen: 2, val: 32}
			} else {
				t[b] = rleOrderEntry{op: rleOpBgRun, hdrLen: 1, val: l}
			}
		case RegularFgRun:
			if l := hdr & maskRegularRunLength; l == 0 {
				t[b] = rleOrderEntry{op: rleOpFgRun, hdrLen: 2, val: 32}
			} else {
				t[b] = rleOrderEntry{op: rleOpFgRun, hdrLen: 1, val: l}
			}
		case RegularFgBgImage:
			if l := hdr & maskRegularRunLength; l == 0 {
				t[b] = rleOrderEntry{op: rleOpFgBg, hdrLen: 2, val: 1}
			} else {
				t[b] = rleOrderEntry{op: rleOpFgBg, hdrLen: 1, val: l * 8}
			}
		case RegularColorRun:
			if l := hdr & maskRegularRunLength; l == 0 {
				t[b] = rleOrderEntry{op: rleOpColorRun, hdrLen: 2, val: 32}
			} else {
				t[b] = rleOrderEntry{op: rleOpColorRun, hdrLen: 1, val: l}
			}
		case RegularColorImage:
			if l := hdr & maskRegularRunLength; l == 0 {
				t[b] = rleOrderEntry{op: rleOpColorImg, hdrLen: 2, val: 32}
			} else {
				t[b] = rleOrderEntry{op: rleOpColorImg, hdrLen: 1, val: l}
			}
		case LiteSetFgFgRun:
			if l := hdr & maskLiteRunLength; l == 0 {
				t[b] = rleOrderEntry{op: rleOpSetFgRun, hdrLen: 2, val: 16}
			} else {
				t[b] = rleOrderEntry{op: rleOpSetFgRun, hdrLen: 1, val: l}
			}
		case LiteSetFgFgBgImage:
			if l := hdr & maskLiteRunLength; l == 0 {
				t[b] = rleOrderEntry{op: rleOpSetFgBg, hdrLen: 2, val: 1}
			} else {
				t[b] = rleOrderEntry{op: rleOpSetFgBg, hdrLen: 1, val: l * 8}
			}
		case LiteDitheredRun:
			if l := hdr & maskLiteRunLength; l == 0 {
				t[b] = rleOrderEntry{op: rleOpDither, hdrLen: 2, val: 16}
			} else {
				t[b] = rleOrderEntry{op: rleOpDither, hdrLen: 1, val: l}
			}
		case MegaMegaBgRun:
			t[b] = rleOrderEntry{op: rleOpBgRun, hdrLen: 3}
		case MegaMegaFgRun:
			t[b] = rleOrderEntry{op: rleOpFgRun, hdrLen: 3}
		case MegaMegaFgBgImage:
			t[b] = rleOrderEntry{op: rleOpFgBg, hdrLen: 3}
		case MegaMegaColorRun:
			t[b] = rleOrderEntry{op: rleOpColorRun, hdrLen: 3}
		case MegaMegaColorImage:
			t[b] = rleOrderEntry{op: rleOpColorImg, hdrLen: 3}
		case MegaMegaSetFgRun:
			t[b] = rleOrderEntry{op: rleOpSetFgRun, hdrLen: 3}
		case MegaMegaSetFgBgImage:
			t[b] = rleOrderEntry{op: rleOpSetFgBg, hdrLen: 3}
		case MegaMegaDitheredRun:
			t[b] = rleOrderEntry{op: rleOpDither, hdrLen: 3}
		case SpecialFgBg1:
			t[b] = rleOrderEntry{op: rleOpSpecFgBg1, hdrLen: 1}
		case SpecialFgBg2:
			t[b] = rleOrderEntry{op: rleOpSpecFgBg2, hdrLen: 1}
		case White:
			t[b] = rleOrderEntry{op: rleOpWhite, hdrLen: 1}
		case Black:
			t[b] = rleOrderEntry{op: rleOpBlack, hdrLen: 1}
		default:
			t[b] = rleOrderEntry{op: rleOpUnknown, hdrLen: 1}
		}
	}
	return t
}()

// SWAR bitmask-to-pixel-lane expansion tables for branchless FgBgImage decoding.
var (
	fgBgMask8 = func() [16]uint32 {
		var t [16]uint32
		for m := 0; m < 16; m++ {
			var v uint32
			for k := 0; k < 4; k++ {
				if m&(1<<k) != 0 {
					v |= 0xFF << (8 * k)
				}
			}
			t[m] = v
		}
		return t
	}()

	fgBgMask16 = func() [16]uint64 {
		var t [16]uint64
		for m := 0; m < 16; m++ {
			var v uint64
			for k := 0; k < 4; k++ {
				if m&(1<<k) != 0 {
					v |= 0xFFFF << (16 * k)
				}
			}
			t[m] = v
		}
		return t
	}()

	fgBgMask24_0 = func() [8]uint64 {
		var t [8]uint64
		for m := 0; m < 8; m++ {
			var v uint64
			if m&1 != 0 {
				v |= 0x0000000000FFFFFF
			}
			if m&2 != 0 {
				v |= 0x0000FFFFFF000000
			}
			if m&4 != 0 {
				v |= 0xFFFF000000000000
			}
			t[m] = v
		}
		return t
	}()

	fgBgMask24_1 = func() [16]uint64 {
		var t [16]uint64
		for m := 0; m < 16; m++ {
			var v uint64
			if m&1 != 0 {
				v |= 0x00000000000000FF
			}
			if m&2 != 0 {
				v |= 0x00000000FFFFFF00
			}
			if m&4 != 0 {
				v |= 0x00FFFFFF00000000
			}
			if m&8 != 0 {
				v |= 0xFF00000000000000
			}
			t[m] = v
		}
		return t
	}()

	fgBgMask24_2 = func() [8]uint64 {
		var t [8]uint64
		for m := 0; m < 8; m++ {
			var v uint64
			if m&1 != 0 {
				v |= 0x000000000000FFFF
			}
			if m&2 != 0 {
				v |= 0x000000FFFFFF0000
			}
			if m&4 != 0 {
				v |= 0xFFFFFF0000000000
			}
			t[m] = v
		}
		return t
	}()

	fgBgMask32 = [4]uint64{
		0x0000000000000000,
		0x00000000FFFFFFFF,
		0xFFFFFFFF00000000,
		0xFFFFFFFFFFFFFFFF,
	}
)

// RLEDecompress decompresses RLE-encoded bitmap data using the specified
// pixel format (MS-RDPBCGR 2.2.9.1.1.3.1.2.4). It reports false for data
// that ends inside an order, as FreeRDP's decoder does: a truncated
// bitmap is dropped rather than drawn partly black.
func RLEDecompress[T uint8 | uint16 | uint32](pf PixelFormat[T], src []byte, dest []byte, rowDelta int) bool {
	_, ok := rleDecodeTo(src, dest, rowDelta, pf.BytesPerPixel, uint32(pf.WhitePixel))
	return ok
}

// rleDecodeTo decodes RLE orders and returns the number of destination bytes
// written along with whether the input stream was well-formed.
func rleDecodeTo(src, dest []byte, rowDelta, bpp int, white uint32) (int, bool) {
	if bpp < 1 || bpp > 4 || rowDelta < 0 {
		return 0, false
	}
	switch bpp {
	case 1:
		return rleDecode1(src, dest, rowDelta, byte(white))
	case 2:
		return rleDecode2(src, dest, rowDelta, uint16(white))
	case 3:
		return rleDecode3(src, dest, rowDelta, white)
	default:
		return rleDecode4(src, dest, rowDelta, white)
	}
}

// rleCopyPrevRowShort copies rem bytes (0..16) from dest[d-rowDelta:] to
// dest[d:] with no overlap and no runtime.memmove overhead.
// Caller guarantees !first, 0 <= rem <= rowDelta, rem <= 16, and d+rem <= len(dest).
func rleCopyPrevRowShort(dest []byte, d, rowDelta, rem int) int {
	s := d - rowDelta
	db := dest[d : d+rem : d+rem]
	sb := dest[s : s+rem : s+rem]
	if rem >= 8 {
		binary.LittleEndian.PutUint64(db[0:], binary.LittleEndian.Uint64(sb[0:]))
		binary.LittleEndian.PutUint64(db[rem-8:], binary.LittleEndian.Uint64(sb[rem-8:]))
		return d + rem
	}
	for i := range rem {
		db[i] = sb[i]
	}
	return d + rem
}

//go:noinline
func rleCopyPrevRowSlow(dest []byte, d, rowDelta, rem int) int {
	if rem <= rowDelta {
		copy(dest[d:d+rem], dest[d-rowDelta:d-rowDelta+rem])
		return d + rem
	}
	for rem > 0 {
		chunk := min(rem, rowDelta)
		copy(dest[d:d+chunk], dest[d-rowDelta:d-rowDelta+chunk])
		d += chunk
		rem -= chunk
	}
	return d
}

// rleDecode1 decodes 8-bit (1 byte/pixel) interleaved RLE.
func rleDecode1(src, dest []byte, rowDelta int, white byte) (int, bool) {
	destLimit := len(dest)
	s, d := 0, 0
	fg := white
	fg32 := uint32(fg) * 0x01010101
	insertFg := false
	first := true

	fgbg1 := func(d int, mask byte, n int, first bool) int {
		if n >= 8 && d+8 <= destLimit {
			db := dest[d : d+8 : d+8]
			if first {
				binary.LittleEndian.PutUint32(db[0:], fgBgMask8[mask&0xF]&fg32)
				binary.LittleEndian.PutUint32(db[4:], fgBgMask8[mask>>4]&fg32)
				return d + 8
			}
			if rowDelta >= 4 {
				pb := dest[d-rowDelta : d-rowDelta+8 : d-rowDelta+8]
				binary.LittleEndian.PutUint32(db[0:], binary.LittleEndian.Uint32(pb[0:])^(fgBgMask8[mask&0xF]&fg32))
				binary.LittleEndian.PutUint32(db[4:], binary.LittleEndian.Uint32(pb[4:])^(fgBgMask8[mask>>4]&fg32))
				return d + 8
			}
		}
		if n > 8 {
			n = 8
		}
		if d+n > destLimit {
			n = destLimit - d
		}
		if first {
			for b := 0; b < n; b++ {
				if mask&(1<<b) != 0 {
					dest[d] = fg
				} else {
					dest[d] = 0
				}
				d++
			}
		} else {
			for b := 0; b < n; b++ {
				p := dest[d-rowDelta]
				if mask&(1<<b) != 0 {
					p ^= fg
				}
				dest[d] = p
				d++
			}
		}
		return d
	}

	for s < len(src) && d < destLimit {
		if first && d >= rowDelta {
			first, insertFg = false, false
		}
		e := rleOrderTable[src[s]]
		var n int
		switch e.hdrLen {
		case 1:
			n = int(e.val)
			s++
		case 2:
			if s+1 >= len(src) {
				return d, false
			}
			n = int(src[s+1]) + int(e.val)
			s += 2
		default:
			if s+2 >= len(src) {
				return d, false
			}
			sb := src[s+1 : s+3 : s+3]
			n = int(sb[0]) | int(sb[1])<<8
			s += 3
		}

		switch e.op {
		case rleOpBgRun:
			if insertFg && d < destLimit {
				if first {
					dest[d] = fg
				} else {
					dest[d] = dest[d-rowDelta] ^ fg
				}
				d++
				n--
			}
			if n > 0 {
				rem := min(n, destLimit-d)
				if first {
					clear(dest[d : d+rem])
					d += rem
				} else if rowDelta == 0 {
					d += rem
				} else if rem <= rowDelta && rem <= 16 {
					d = rleCopyPrevRowShort(dest, d, rowDelta, rem)
				} else {
					d = rleCopyPrevRowSlow(dest, d, rowDelta, rem)
				}
			}
			insertFg = true
			continue

		case rleOpSetFgRun:
			if s >= len(src) {
				return d, false
			}
			fg = src[s]
			fg32 = uint32(fg) * 0x01010101
			s++
			fallthrough
		case rleOpFgRun:
			rem := min(n, destLimit-d)
			if first {
				if rem >= 8 {
					w := uint64(fg32) | uint64(fg32)<<32
					end := d + rem
					for d+8 <= end {
						binary.LittleEndian.PutUint64(dest[d:], w)
						d += 8
					}
					for d < end {
						dest[d] = fg
						d++
					}
				} else {
					for range rem {
						dest[d] = fg
						d++
					}
				}
			} else if rowDelta >= 8 && rem >= 8 {
				w := uint64(fg32) | uint64(fg32)<<32
				end := d + rem
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], binary.LittleEndian.Uint64(dest[d-rowDelta:])^w)
					d += 8
				}
				for d < end {
					dest[d] = dest[d-rowDelta] ^ fg
					d++
				}
			} else {
				for range rem {
					dest[d] = dest[d-rowDelta] ^ fg
					d++
				}
			}

		case rleOpDither:
			if s+2 > len(src) {
				return d, false
			}
			sb := src[s : s+2 : s+2]
			a, b := sb[0], sb[1]
			s += 2
			pairs := min(n, (destLimit-d)>>1)
			if pairs >= 4 {
				ab16 := uint64(a) | uint64(b)<<8
				w := ab16 | ab16<<16 | ab16<<32 | ab16<<48
				end := d + pairs*2
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], w)
					d += 8
				}
				for d < end {
					db := dest[d : d+2 : d+2]
					db[0], db[1] = a, b
					d += 2
				}
			} else {
				for range pairs {
					db := dest[d : d+2 : d+2]
					db[0], db[1] = a, b
					d += 2
				}
			}

		case rleOpColorRun:
			if s >= len(src) {
				return d, false
			}
			p := src[s]
			s++
			rem := min(n, destLimit-d)
			if rem >= 8 {
				w := uint64(p) * 0x0101010101010101
				end := d + rem
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], w)
					d += 8
				}
				for d < end {
					dest[d] = p
					d++
				}
			} else {
				for range rem {
					dest[d] = p
					d++
				}
			}

		case rleOpColorImg:
			if s+n > len(src) {
				return d, false
			}
			m := min(n, destLimit-d)
			if m <= 8 {
				db := dest[d : d+m : d+m]
				sb := src[s : s+m : s+m]
				for i := range m {
					db[i] = sb[i]
				}
			} else {
				copy(dest[d:d+m], src[s:s+m])
			}
			d += m
			s += n

		case rleOpSetFgBg:
			if s >= len(src) {
				return d, false
			}
			fg = src[s]
			fg32 = uint32(fg) * 0x01010101
			s++
			fallthrough
		case rleOpFgBg:
			if s+(n+7)>>3 > len(src) {
				return d, false
			}
			for ; n > 0 && d < destLimit; n -= 8 {
				d = fgbg1(d, src[s], n, first)
				s++
			}

		case rleOpSpecFgBg1:
			d = fgbg1(d, maskSpecialFgBg1, 8, first)

		case rleOpSpecFgBg2:
			d = fgbg1(d, maskSpecialFgBg2, 8, first)

		case rleOpWhite:
			if d < destLimit {
				dest[d] = white
				d++
			}

		case rleOpBlack:
			if d < destLimit {
				dest[d] = 0
				d++
			}
		}
		insertFg = false
	}
	return d, true
}

// rleDecode2 decodes 15/16-bit (2 bytes/pixel) interleaved RLE.
func rleDecode2(src, dest []byte, rowDelta int, white uint16) (int, bool) {
	destLimit := len(dest) &^ 1
	s, d := 0, 0
	fg := white
	fg64 := uint64(fg) * 0x0001000100010001
	insertFg := false
	first := true

	fgbg2 := func(d int, mask byte, n int, first bool) int {
		if n >= 8 && d+16 <= destLimit {
			db := dest[d : d+16 : d+16]
			if first {
				binary.LittleEndian.PutUint64(db[0:], fgBgMask16[mask&0xF]&fg64)
				binary.LittleEndian.PutUint64(db[8:], fgBgMask16[mask>>4]&fg64)
				return d + 16
			}
			if rowDelta >= 8 {
				pb := dest[d-rowDelta : d-rowDelta+16 : d-rowDelta+16]
				binary.LittleEndian.PutUint64(db[0:], binary.LittleEndian.Uint64(pb[0:])^(fgBgMask16[mask&0xF]&fg64))
				binary.LittleEndian.PutUint64(db[8:], binary.LittleEndian.Uint64(pb[8:])^(fgBgMask16[mask>>4]&fg64))
				return d + 16
			}
		}
		if n > 8 {
			n = 8
		}
		if remPix := (destLimit - d) >> 1; n > remPix {
			n = remPix
		}
		if first {
			for b := 0; b < n; b++ {
				var p uint16
				if mask&(1<<b) != 0 {
					p = fg
				}
				dest[d], dest[d+1] = byte(p), byte(p>>8)
				d += 2
			}
		} else {
			for b := 0; b < n; b++ {
				p := uint16(dest[d-rowDelta]) | uint16(dest[d-rowDelta+1])<<8
				if mask&(1<<b) != 0 {
					p ^= fg
				}
				dest[d], dest[d+1] = byte(p), byte(p>>8)
				d += 2
			}
		}
		return d
	}

	for s < len(src) && d < destLimit {
		if first && d >= rowDelta {
			first, insertFg = false, false
		}
		e := rleOrderTable[src[s]]
		var n int
		switch e.hdrLen {
		case 1:
			n = int(e.val)
			s++
		case 2:
			if s+1 >= len(src) {
				return d, false
			}
			n = int(src[s+1]) + int(e.val)
			s += 2
		default:
			if s+2 >= len(src) {
				return d, false
			}
			sb := src[s+1 : s+3 : s+3]
			n = int(sb[0]) | int(sb[1])<<8
			s += 3
		}

		switch e.op {
		case rleOpBgRun:
			if insertFg && d < destLimit {
				p := fg
				if !first {
					p ^= uint16(dest[d-rowDelta]) | uint16(dest[d-rowDelta+1])<<8
				}
				dest[d], dest[d+1] = byte(p), byte(p>>8)
				d += 2
				n--
			}
			if n > 0 {
				rem := min(n*2, destLimit-d)
				if first {
					if rem <= 16 {
						end := d + rem
						for d+8 <= end {
							binary.LittleEndian.PutUint64(dest[d:], 0)
							d += 8
						}
						for d < end {
							dest[d], dest[d+1] = 0, 0
							d += 2
						}
					} else {
						clear(dest[d : d+rem])
						d += rem
					}
				} else if rowDelta == 0 {
					d += rem
				} else if rowDelta >= 2 {
					if rem <= rowDelta && rem <= 16 {
						d = rleCopyPrevRowShort(dest, d, rowDelta, rem)
					} else {
						d = rleCopyPrevRowSlow(dest, d, rowDelta, rem)
					}
				} else {
					for end := d + rem; d < end; d += 2 {
						dest[d], dest[d+1] = dest[d-rowDelta], dest[d-rowDelta+1]
					}
				}
			}
			insertFg = true
			continue

		case rleOpSetFgRun:
			if s+2 > len(src) {
				return d, false
			}
			fg = uint16(src[s]) | uint16(src[s+1])<<8
			fg64 = uint64(fg) * 0x0001000100010001
			s += 2
			fallthrough
		case rleOpFgRun:
			rem := min(n*2, destLimit-d)
			end := d + rem
			if first {
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], fg64)
					d += 8
				}
				b0, b1 := byte(fg), byte(fg>>8)
				for d < end {
					dest[d], dest[d+1] = b0, b1
					d += 2
				}
			} else if rowDelta >= 8 {
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], binary.LittleEndian.Uint64(dest[d-rowDelta:])^fg64)
					d += 8
				}
				for d < end {
					p := (uint16(dest[d-rowDelta]) | uint16(dest[d-rowDelta+1])<<8) ^ fg
					dest[d], dest[d+1] = byte(p), byte(p>>8)
					d += 2
				}
			} else {
				for d < end {
					p := (uint16(dest[d-rowDelta]) | uint16(dest[d-rowDelta+1])<<8) ^ fg
					dest[d], dest[d+1] = byte(p), byte(p>>8)
					d += 2
				}
			}

		case rleOpDither:
			if s+4 > len(src) {
				return d, false
			}
			ab := binary.LittleEndian.Uint32(src[s:])
			s += 4
			pairs := min(n, (destLimit-d)>>2)
			end := d + pairs*4
			if pairs >= 2 {
				ab64 := uint64(ab) | uint64(ab)<<32
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], ab64)
					d += 8
				}
			}
			for d < end {
				binary.LittleEndian.PutUint32(dest[d:], ab)
				d += 4
			}

		case rleOpColorRun:
			if s+2 > len(src) {
				return d, false
			}
			b0, b1 := src[s], src[s+1]
			s += 2
			rem := min(n*2, destLimit-d)
			end := d + rem
			if rem >= 8 {
				p16 := uint64(b0) | uint64(b1)<<8
				w := p16 * 0x0001000100010001
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], w)
					d += 8
				}
			}
			for d < end {
				dest[d], dest[d+1] = b0, b1
				d += 2
			}

		case rleOpColorImg:
			nb := n * 2
			if s+nb > len(src) {
				return d, false
			}
			m := min(nb, destLimit-d)
			if m <= 16 {
				end := d + m
				si := s
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], binary.LittleEndian.Uint64(src[si:]))
					d += 8
					si += 8
				}
				for d < end {
					dest[d], dest[d+1] = src[si], src[si+1]
					d += 2
					si += 2
				}
			} else {
				copy(dest[d:d+m], src[s:s+m])
				d += m
			}
			s += nb

		case rleOpSetFgBg:
			if s+2 > len(src) {
				return d, false
			}
			fg = uint16(src[s]) | uint16(src[s+1])<<8
			fg64 = uint64(fg) * 0x0001000100010001
			s += 2
			fallthrough
		case rleOpFgBg:
			if s+(n+7)>>3 > len(src) {
				return d, false
			}
			for ; n > 0 && d < destLimit; n -= 8 {
				d = fgbg2(d, src[s], n, first)
				s++
			}

		case rleOpSpecFgBg1:
			d = fgbg2(d, maskSpecialFgBg1, 8, first)

		case rleOpSpecFgBg2:
			d = fgbg2(d, maskSpecialFgBg2, 8, first)

		case rleOpWhite:
			if d < destLimit {
				dest[d], dest[d+1] = byte(white), byte(white>>8)
				d += 2
			}

		case rleOpBlack:
			if d < destLimit {
				dest[d], dest[d+1] = 0, 0
				d += 2
			}
		}
		insertFg = false
	}
	return d, true
}

// pack24x8 packs a 24-bit pixel repeated 8 times into three little-endian uint64 words (24 bytes).
func pack24x8(p uint32) (w0, w1, w2 uint64) {
	p24 := uint64(p & 0xFFFFFF)
	w0 = p24 | (p24 << 24) | (p24 << 48)
	w1 = (p24 >> 16) | (p24 << 8) | (p24 << 32) | (p24 << 56)
	w2 = (p24 >> 8) | (p24 << 16) | (p24 << 40)
	return
}

// rleDecode3 decodes 24-bit (3 bytes/pixel, also used by 32-bit RLE) interleaved RLE.
func rleDecode3(src, dest []byte, rowDelta int, white uint32) (int, bool) {
	destLimit := (len(dest) / 3) * 3
	s, d := 0, 0
	fg := white & 0xFFFFFF
	fgW0, fgW1, fgW2 := pack24x8(fg)
	insertFg := false
	first := true

	fgbg3 := func(d int, mask byte, n int, first bool) int {
		if n >= 8 && d+24 <= destLimit {
			x0 := fgBgMask24_0[mask&7] & fgW0
			x1 := fgBgMask24_1[(mask>>2)&15] & fgW1
			x2 := fgBgMask24_2[mask>>5] & fgW2
			db := dest[d : d+24 : d+24]
			if first {
				binary.LittleEndian.PutUint64(db[0:], x0)
				binary.LittleEndian.PutUint64(db[8:], x1)
				binary.LittleEndian.PutUint64(db[16:], x2)
				return d + 24
			}
			if rowDelta >= 8 {
				pb := dest[d-rowDelta : d-rowDelta+24 : d-rowDelta+24]
				binary.LittleEndian.PutUint64(db[0:], binary.LittleEndian.Uint64(pb[0:])^x0)
				binary.LittleEndian.PutUint64(db[8:], binary.LittleEndian.Uint64(pb[8:])^x1)
				binary.LittleEndian.PutUint64(db[16:], binary.LittleEndian.Uint64(pb[16:])^x2)
				return d + 24
			}
		}
		if n > 8 {
			n = 8
		}
		fb0, fb1, fb2 := byte(fg), byte(fg>>8), byte(fg>>16)
		if first {
			for b := 0; b < n && d < destLimit; b++ {
				if mask&(1<<b) != 0 {
					dest[d], dest[d+1], dest[d+2] = fb0, fb1, fb2
				} else {
					dest[d], dest[d+1], dest[d+2] = 0, 0, 0
				}
				d += 3
			}
		} else {
			for b := 0; b < n && d < destLimit; b++ {
				p0, p1, p2 := dest[d-rowDelta], dest[d-rowDelta+1], dest[d-rowDelta+2]
				if mask&(1<<b) != 0 {
					p0 ^= fb0
					p1 ^= fb1
					p2 ^= fb2
				}
				dest[d], dest[d+1], dest[d+2] = p0, p1, p2
				d += 3
			}
		}
		return d
	}

	for s < len(src) && d < destLimit {
		if first && d >= rowDelta {
			first, insertFg = false, false
		}
		e := rleOrderTable[src[s]]
		var n int
		switch e.hdrLen {
		case 1:
			n = int(e.val)
			s++
		case 2:
			if s+1 >= len(src) {
				return d, false
			}
			n = int(src[s+1]) + int(e.val)
			s += 2
		default:
			if s+2 >= len(src) {
				return d, false
			}
			sb := src[s+1 : s+3 : s+3]
			n = int(sb[0]) | int(sb[1])<<8
			s += 3
		}

		switch e.op {
		case rleOpBgRun:
			if insertFg && d < destLimit {
				fb0, fb1, fb2 := byte(fg), byte(fg>>8), byte(fg>>16)
				if first {
					dest[d], dest[d+1], dest[d+2] = fb0, fb1, fb2
				} else {
					p0, p1, p2 := dest[d-rowDelta], dest[d-rowDelta+1], dest[d-rowDelta+2]
					dest[d], dest[d+1], dest[d+2] = p0^fb0, p1^fb1, p2^fb2
				}
				d += 3
				n--
			}
			if n > 0 {
				rem := min(n*3, destLimit-d)
				if first {
					if rem <= 16 {
						end := d + rem
						for d+8 <= end {
							binary.LittleEndian.PutUint64(dest[d:], 0)
							d += 8
						}
						for d < end {
							dest[d] = 0
							d++
						}
					} else {
						clear(dest[d : d+rem])
						d += rem
					}
				} else if rowDelta == 0 {
					d += rem
				} else if rowDelta >= 3 {
					if rem <= rowDelta && rem <= 16 {
						d = rleCopyPrevRowShort(dest, d, rowDelta, rem)
					} else {
						d = rleCopyPrevRowSlow(dest, d, rowDelta, rem)
					}
				} else {
					for end := d + rem; d < end; d += 3 {
						dest[d], dest[d+1], dest[d+2] = dest[d-rowDelta], dest[d-rowDelta+1], dest[d-rowDelta+2]
					}
				}
			}
			insertFg = true
			continue

		case rleOpSetFgRun:
			if s+3 > len(src) {
				return d, false
			}
			fg = uint32(src[s]) | uint32(src[s+1])<<8 | uint32(src[s+2])<<16
			fgW0, fgW1, fgW2 = pack24x8(fg)
			s += 3
			fallthrough
		case rleOpFgRun:
			rem := min(n*3, destLimit-d)
			end := d + rem
			fb0, fb1, fb2 := byte(fg), byte(fg>>8), byte(fg>>16)
			if first {
				for d+24 <= end {
					binary.LittleEndian.PutUint64(dest[d:], fgW0)
					binary.LittleEndian.PutUint64(dest[d+8:], fgW1)
					binary.LittleEndian.PutUint64(dest[d+16:], fgW2)
					d += 24
				}
				for d < end {
					dest[d], dest[d+1], dest[d+2] = fb0, fb1, fb2
					d += 3
				}
			} else if rowDelta >= 8 {
				for d+24 <= end {
					binary.LittleEndian.PutUint64(dest[d:], binary.LittleEndian.Uint64(dest[d-rowDelta:])^fgW0)
					binary.LittleEndian.PutUint64(dest[d+8:], binary.LittleEndian.Uint64(dest[d+8-rowDelta:])^fgW1)
					binary.LittleEndian.PutUint64(dest[d+16:], binary.LittleEndian.Uint64(dest[d+16-rowDelta:])^fgW2)
					d += 24
				}
				for d < end {
					p0, p1, p2 := dest[d-rowDelta], dest[d-rowDelta+1], dest[d-rowDelta+2]
					dest[d], dest[d+1], dest[d+2] = p0^fb0, p1^fb1, p2^fb2
					d += 3
				}
			} else {
				for d < end {
					p0, p1, p2 := dest[d-rowDelta], dest[d-rowDelta+1], dest[d-rowDelta+2]
					dest[d], dest[d+1], dest[d+2] = p0^fb0, p1^fb1, p2^fb2
					d += 3
				}
			}

		case rleOpDither:
			if s+6 > len(src) {
				return d, false
			}
			sb := src[s : s+6 : s+6]
			a0, a1, a2 := sb[0], sb[1], sb[2]
			b0, b1, b2 := sb[3], sb[4], sb[5]
			s += 6
			if n >= 4 && d+24 <= destLimit {
				ab := uint64(a0) | uint64(a1)<<8 | uint64(a2)<<16 | uint64(b0)<<24 | uint64(b1)<<32 | uint64(b2)<<40
				w0 := ab | (ab << 48)
				w1 := (ab >> 16) | (ab << 32)
				w2 := (ab >> 32) | (ab << 16)
				for ; n >= 4 && d+24 <= destLimit; n -= 4 {
					db := dest[d : d+24 : d+24]
					binary.LittleEndian.PutUint64(db[0:], w0)
					binary.LittleEndian.PutUint64(db[8:], w1)
					binary.LittleEndian.PutUint64(db[16:], w2)
					d += 24
				}
			}
			for ; n > 0 && d+6 <= destLimit; n-- {
				db := dest[d : d+6 : d+6]
				db[0], db[1], db[2] = a0, a1, a2
				db[3], db[4], db[5] = b0, b1, b2
				d += 6
			}

		case rleOpColorRun:
			if s+3 > len(src) {
				return d, false
			}
			sb := src[s : s+3 : s+3]
			b0, b1, b2 := sb[0], sb[1], sb[2]
			s += 3
			rem := min(n*3, destLimit-d)
			end := d + rem
			if rem >= 24 {
				w0, w1, w2 := pack24x8(uint32(b0) | uint32(b1)<<8 | uint32(b2)<<16)
				for d+24 <= end {
					db := dest[d : d+24 : d+24]
					binary.LittleEndian.PutUint64(db[0:], w0)
					binary.LittleEndian.PutUint64(db[8:], w1)
					binary.LittleEndian.PutUint64(db[16:], w2)
					d += 24
				}
			}
			for d < end {
				db := dest[d : d+3 : d+3]
				db[0], db[1], db[2] = b0, b1, b2
				d += 3
			}

		case rleOpColorImg:
			nb := n * 3
			if s+nb > len(src) {
				return d, false
			}
			m := min(nb, destLimit-d)
			if m <= 16 {
				end := d + m
				si := s
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], binary.LittleEndian.Uint64(src[si:]))
					d += 8
					si += 8
				}
				for d < end {
					dest[d] = src[si]
					d++
					si++
				}
			} else {
				copy(dest[d:d+m], src[s:s+m])
				d += m
			}
			s += nb

		case rleOpSetFgBg:
			if s+3 > len(src) {
				return d, false
			}
			fg = uint32(src[s]) | uint32(src[s+1])<<8 | uint32(src[s+2])<<16
			fgW0, fgW1, fgW2 = pack24x8(fg)
			s += 3
			fallthrough
		case rleOpFgBg:
			if s+(n+7)>>3 > len(src) {
				return d, false
			}
			for ; n > 0 && d < destLimit; n -= 8 {
				d = fgbg3(d, src[s], n, first)
				s++
			}

		case rleOpSpecFgBg1:
			d = fgbg3(d, maskSpecialFgBg1, 8, first)

		case rleOpSpecFgBg2:
			d = fgbg3(d, maskSpecialFgBg2, 8, first)

		case rleOpWhite:
			if d < destLimit {
				dest[d], dest[d+1], dest[d+2] = byte(white), byte(white>>8), byte(white>>16)
				d += 3
			}

		case rleOpBlack:
			if d < destLimit {
				dest[d], dest[d+1], dest[d+2] = 0, 0, 0
				d += 3
			}
		}
		insertFg = false
	}
	return d, true
}

// rleDecode4 decodes 32-bit (4 bytes/pixel) interleaved RLE.
func rleDecode4(src, dest []byte, rowDelta int, white uint32) (int, bool) {
	destLimit := len(dest) &^ 3
	s, d := 0, 0
	fg := white
	fg64 := uint64(fg) | uint64(fg)<<32
	insertFg := false
	first := true

	fgbg4 := func(d int, mask byte, n int, first bool) int {
		if n >= 8 && d+32 <= destLimit {
			db := dest[d : d+32 : d+32]
			if first {
				binary.LittleEndian.PutUint64(db[0:], fgBgMask32[mask&3]&fg64)
				binary.LittleEndian.PutUint64(db[8:], fgBgMask32[(mask>>2)&3]&fg64)
				binary.LittleEndian.PutUint64(db[16:], fgBgMask32[(mask>>4)&3]&fg64)
				binary.LittleEndian.PutUint64(db[24:], fgBgMask32[mask>>6]&fg64)
				return d + 32
			}
			if rowDelta >= 8 {
				pb := dest[d-rowDelta : d-rowDelta+32 : d-rowDelta+32]
				binary.LittleEndian.PutUint64(db[0:], binary.LittleEndian.Uint64(pb[0:])^(fgBgMask32[mask&3]&fg64))
				binary.LittleEndian.PutUint64(db[8:], binary.LittleEndian.Uint64(pb[8:])^(fgBgMask32[(mask>>2)&3]&fg64))
				binary.LittleEndian.PutUint64(db[16:], binary.LittleEndian.Uint64(pb[16:])^(fgBgMask32[(mask>>4)&3]&fg64))
				binary.LittleEndian.PutUint64(db[24:], binary.LittleEndian.Uint64(pb[24:])^(fgBgMask32[mask>>6]&fg64))
				return d + 32
			}
		}
		if n > 8 {
			n = 8
		}
		if remPix := (destLimit - d) >> 2; n > remPix {
			n = remPix
		}
		if first {
			for b := 0; b < n; b++ {
				var p uint32
				if mask&(1<<b) != 0 {
					p = fg
				}
				binary.LittleEndian.PutUint32(dest[d:], p)
				d += 4
			}
		} else {
			for b := 0; b < n; b++ {
				p := binary.LittleEndian.Uint32(dest[d-rowDelta:])
				if mask&(1<<b) != 0 {
					p ^= fg
				}
				binary.LittleEndian.PutUint32(dest[d:], p)
				d += 4
			}
		}
		return d
	}

	for s < len(src) && d < destLimit {
		if first && d >= rowDelta {
			first, insertFg = false, false
		}
		e := rleOrderTable[src[s]]
		var n int
		switch e.hdrLen {
		case 1:
			n = int(e.val)
			s++
		case 2:
			if s+1 >= len(src) {
				return d, false
			}
			n = int(src[s+1]) + int(e.val)
			s += 2
		default:
			if s+2 >= len(src) {
				return d, false
			}
			sb := src[s+1 : s+3 : s+3]
			n = int(sb[0]) | int(sb[1])<<8
			s += 3
		}

		switch e.op {
		case rleOpBgRun:
			if insertFg && d < destLimit {
				p := fg
				if !first {
					p ^= binary.LittleEndian.Uint32(dest[d-rowDelta:])
				}
				binary.LittleEndian.PutUint32(dest[d:], p)
				d += 4
				n--
			}
			if n > 0 {
				rem := min(n*4, destLimit-d)
				if first {
					if rem <= 16 {
						end := d + rem
						for d < end {
							binary.LittleEndian.PutUint32(dest[d:], 0)
							d += 4
						}
					} else {
						clear(dest[d : d+rem])
						d += rem
					}
				} else if rowDelta == 0 {
					d += rem
				} else if rowDelta >= 4 {
					if rem <= rowDelta && rem <= 16 {
						d = rleCopyPrevRowShort(dest, d, rowDelta, rem)
					} else {
						d = rleCopyPrevRowSlow(dest, d, rowDelta, rem)
					}
				} else {
					for end := d + rem; d < end; d += 4 {
						binary.LittleEndian.PutUint32(dest[d:], binary.LittleEndian.Uint32(dest[d-rowDelta:]))
					}
				}
			}
			insertFg = true
			continue

		case rleOpSetFgRun:
			if s+4 > len(src) {
				return d, false
			}
			fg = binary.LittleEndian.Uint32(src[s:])
			fg64 = uint64(fg) | uint64(fg)<<32
			s += 4
			fallthrough
		case rleOpFgRun:
			rem := min(n*4, destLimit-d)
			end := d + rem
			if first {
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], fg64)
					d += 8
				}
				if d < end {
					binary.LittleEndian.PutUint32(dest[d:], fg)
					d += 4
				}
			} else if rowDelta >= 8 {
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], binary.LittleEndian.Uint64(dest[d-rowDelta:])^fg64)
					d += 8
				}
				if d < end {
					binary.LittleEndian.PutUint32(dest[d:], binary.LittleEndian.Uint32(dest[d-rowDelta:])^fg)
					d += 4
				}
			} else {
				for d < end {
					binary.LittleEndian.PutUint32(dest[d:], binary.LittleEndian.Uint32(dest[d-rowDelta:])^fg)
					d += 4
				}
			}

		case rleOpDither:
			if s+8 > len(src) {
				return d, false
			}
			ab64 := binary.LittleEndian.Uint64(src[s:])
			s += 8
			pairs := min(n, (destLimit-d)>>3)
			for range pairs {
				binary.LittleEndian.PutUint64(dest[d:], ab64)
				d += 8
			}

		case rleOpColorRun:
			if s+4 > len(src) {
				return d, false
			}
			p := binary.LittleEndian.Uint32(src[s:])
			s += 4
			rem := min(n*4, destLimit-d)
			end := d + rem
			if rem >= 8 {
				w := uint64(p) | uint64(p)<<32
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], w)
					d += 8
				}
			}
			if d < end {
				binary.LittleEndian.PutUint32(dest[d:], p)
				d += 4
			}

		case rleOpColorImg:
			nb := n * 4
			if s+nb > len(src) {
				return d, false
			}
			m := min(nb, destLimit-d)
			if m <= 16 {
				end := d + m
				si := s
				for d+8 <= end {
					binary.LittleEndian.PutUint64(dest[d:], binary.LittleEndian.Uint64(src[si:]))
					d += 8
					si += 8
				}
				if d < end {
					binary.LittleEndian.PutUint32(dest[d:], binary.LittleEndian.Uint32(src[si:]))
					d += 4
				}
			} else {
				copy(dest[d:d+m], src[s:s+m])
				d += m
			}
			s += nb

		case rleOpSetFgBg:
			if s+4 > len(src) {
				return d, false
			}
			fg = binary.LittleEndian.Uint32(src[s:])
			fg64 = uint64(fg) | uint64(fg)<<32
			s += 4
			fallthrough
		case rleOpFgBg:
			if s+(n+7)>>3 > len(src) {
				return d, false
			}
			for ; n > 0 && d < destLimit; n -= 8 {
				d = fgbg4(d, src[s], n, first)
				s++
			}

		case rleOpSpecFgBg1:
			d = fgbg4(d, maskSpecialFgBg1, 8, first)

		case rleOpSpecFgBg2:
			d = fgbg4(d, maskSpecialFgBg2, 8, first)

		case rleOpWhite:
			if d < destLimit {
				binary.LittleEndian.PutUint32(dest[d:], white)
				d += 4
			}

		case rleOpBlack:
			if d < destLimit {
				binary.LittleEndian.PutUint32(dest[d:], 0)
				d += 4
			}
		}
		insertFg = false
	}
	return d, true
}

// ReadPixel16 reads a little-endian 16-bit pixel from data at idx.
func ReadPixel16(data []byte, idx int) uint16 { return Pixel16.ReadPixel(data, idx) }

// WritePixel16 writes a little-endian 16-bit pixel p to data at idx.
func WritePixel16(data []byte, idx int, p uint16) { Pixel16.WritePixel(data, idx, p) }

// ReadPixel24 reads a little-endian 24-bit pixel from data at idx.
func ReadPixel24(data []byte, idx int) uint32 { return Pixel24.ReadPixel(data, idx) }

// WritePixel24 writes a little-endian 24-bit pixel p to data at idx.
func WritePixel24(data []byte, idx int, p uint32) { Pixel24.WritePixel(data, idx, p) }

// ReadPixel32 reads a little-endian 32-bit pixel from data at idx.
func ReadPixel32(data []byte, idx int) uint32 { return Pixel32.ReadPixel(data, idx) }

// WritePixel32 writes a little-endian 32-bit pixel p to data at idx.
func WritePixel32(data []byte, idx int, p uint32) { Pixel32.WritePixel(data, idx, p) }

// RLEDecompress8 decompresses 8-bit RLE-encoded bitmap data into dest.
func RLEDecompress8(src, dest []byte, rowDelta int) bool {
	return RLEDecompress(Pixel8, src, dest, rowDelta)
}

// RLEDecompress15 decompresses 15-bit RLE-encoded bitmap data into dest.
func RLEDecompress15(src, dest []byte, rowDelta int) bool {
	return RLEDecompress(Pixel15, src, dest, rowDelta)
}

// RLEDecompress16 decompresses 16-bit RLE-encoded bitmap data into dest.
func RLEDecompress16(src, dest []byte, rowDelta int) bool {
	return RLEDecompress(Pixel16, src, dest, rowDelta)
}

// RLEDecompress24 decompresses 24-bit RLE-encoded bitmap data into dest.
func RLEDecompress24(src, dest []byte, rowDelta int) bool {
	return RLEDecompress(Pixel24, src, dest, rowDelta)
}

// RLEDecompress32 decompresses 32-bit RLE-encoded bitmap data into dest.
func RLEDecompress32(src, dest []byte, rowDelta int) bool {
	return RLEDecompress(Pixel32, src, dest, rowDelta)
}
