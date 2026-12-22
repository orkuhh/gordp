package rfx

import (
	"encoding/binary"
	"math/bits"
)

// The RLGR decoder rlgr.go replaced, kept to check the new one against.

// refBitReader reads bits MSB first; bits past the end read as zero.
type refBitReader struct {
	data []byte
	pos  uint // in bits
	end  uint // len(data)*8
}

// peek returns the next 32 bits, left aligned.
func (r *refBitReader) peek() uint32 {
	i := r.pos >> 3
	sh := r.pos & 7
	if i+5 <= uint(len(r.data)) {
		v := uint64(binary.BigEndian.Uint32(r.data[i:]))<<8 | uint64(r.data[i+4])
		return uint32(v >> (8 - sh))
	}
	var v uint64
	for j := uint(0); j < 5; j++ {
		v <<= 8
		if i+j < uint(len(r.data)) {
			v |= uint64(r.data[i+j])
		}
	}
	return uint32(v >> (8 - sh))
}

func (r *refBitReader) left() uint { return r.end - r.pos }

// read returns the next n bits (n <= 25, n <= left()).
func (r *refBitReader) read(n uint) uint32 {
	if n == 0 {
		return 0
	}
	v := r.peek() >> (32 - n)
	r.pos += n
	return v
}

// run counts and skips the bits equal to bit up to the next different
// one or the end, without consuming the different one.
func (r *refBitReader) run(bit uint32) uint {
	var n uint
	for r.left() > 0 {
		w := r.peek()
		if bit != 0 {
			w = ^w
		}
		c := uint(bits.LeadingZeros32(w))
		if l := r.left(); c > l {
			c = l
		}
		n += c
		r.pos += c
		if c < 32 {
			break
		}
	}
	return n
}

// rlgrDecode decodes an RLGR1 or RLGR3 stream into out (4096
// coefficients), as FreeRDP's rfx_rlgr_decode: the stream may end at
// any point and the rest of out is zero. Coefficients that do not fit
// in an int16 are an error.
func rlgrDecodeRef(mode uint8, data []byte, out []int16) error {
	out = out[:TilePixels]
	if len(data) == 0 {
		return ErrRLGRDecodeError // FreeRDP rejects an empty component
	}
	r := refBitReader{data: data, end: uint(len(data)) * 8}
	k, kp := uint32(1), uint32(1<<lsGR)
	kr, krp := uint32(1), uint32(1<<lsGR)
	o := 0

	// grCode reads a Golomb-Rice code with parameter kr and adapts kr.
	// ok is false when the stream ended.
	grCode := func() (code uint32, ok bool) {
		vk := r.run(1)
		if r.left() < 1 {
			return 0, false
		}
		r.pos++
		if r.left() < uint(kr) {
			return 0, false
		}
		rem := r.read(uint(kr))
		if vk > 0xFFFF {
			vk = 0xFFFF // anything this long overflows below
		}
		code = uint32(vk)<<kr | rem
		switch {
		case vk == 0:
			if krp > 2 {
				krp -= 2
			} else {
				krp = 0
			}
		case vk != 1:
			krp += uint32(vk)
			if krp > kpMax {
				krp = kpMax
			}
		}
		kr = krp >> lsGR
		return code, true
	}

	for r.left() > 0 && o < TilePixels {
		if k != 0 {
			// Run-length mode: a run of zeros, then a nonzero value.
			vk := r.run(0)
			if r.left() < 1 {
				break
			}
			r.pos++
			run := 0
			for ; vk > 0 && kp < kpMax; vk-- {
				run += 1 << k
				kp += upGR
				if kp > kpMax {
					kp = kpMax
				}
				k = kp >> lsGR
			}
			if vk > 0 { // k is now fixed at kpMax>>lsGR
				if vk > TilePixels {
					vk = TilePixels
				}
				run += int(vk) << k
			}
			if r.left() < uint(k) {
				break
			}
			run += int(r.read(uint(k)))
			if r.left() < 1 {
				break
			}
			sign := r.read(1)
			code, ok := grCode()
			if !ok {
				break
			}
			if kp > dnGR {
				kp -= dnGR
			} else {
				kp = 0
			}
			k = kp >> lsGR
			if code+1 > 0x7FFF {
				return ErrRLGRDecodeError
			}
			mag := int16(code + 1)
			if sign != 0 {
				mag = -mag
			}
			if run > TilePixels-o {
				run = TilePixels - o
			}
			clear(out[o : o+run])
			o += run
			if o < TilePixels {
				out[o] = mag
				o++
			}
			continue
		}

		// Golomb-Rice mode.
		code, ok := grCode()
		if !ok {
			break
		}
		if mode == RLGR3 {
			// Two values whose sum is code; the first in bitlen(code) bits.
			n := uint(bits.Len32(code))
			if r.left() < n {
				break
			}
			v1 := r.read(n)
			if v1 > code {
				return ErrRLGRDecodeError
			}
			v2 := code - v1
			switch {
			case v1 != 0 && v2 != 0:
				if kp > 2*dqGR {
					kp -= 2 * dqGR
				} else {
					kp = 0
				}
			case v1 == 0 && v2 == 0:
				kp += 2 * uqGR
				if kp > kpMax {
					kp = kpMax
				}
			}
			k = kp >> lsGR
			for _, v := range [2]uint32{v1, v2} {
				m, ok := unmapSign(v)
				if !ok {
					return ErrRLGRDecodeError
				}
				if o < TilePixels {
					out[o] = m
					o++
				}
			}
			continue
		}
		// RLGR1: one value.
		if code == 0 {
			kp += uqGR
			if kp > kpMax {
				kp = kpMax
			}
		} else if kp > dqGR {
			kp -= dqGR
		} else {
			kp = 0
		}
		k = kp >> lsGR
		m, ok := unmapSign(code)
		if !ok {
			return ErrRLGRDecodeError
		}
		out[o] = m
		o++
	}
	clear(out[o:])
	return nil
}

// unmapSign turns code = 2*|v| - (v<0) back into v.
func unmapSign(code uint32) (int16, bool) {
	if code >= 0xFFFF {
		return 0, false
	}
	return int16((code >> 1) ^ -(code & 1)), true
}
