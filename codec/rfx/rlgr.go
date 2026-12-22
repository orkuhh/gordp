package rfx

import (
	"encoding/binary"
	"math/bits"
)

// RLGR adaptive coding constants (MS-RDPRFX 3.1.8.1.7.1, rfx_rlgr.c).
const (
	kpMax = 80 // max value of kp and krp
	lsGR  = 3  // kp >> lsGR is k
	upGR  = 4  // kp increase after a zero run in RL mode
	dnGR  = 6  // kp decrease after a nonzero symbol in RL mode
	uqGR  = 3  // kp increase after a zero symbol in GR mode
	dqGR  = 3  // kp decrease after a nonzero symbol in GR mode
)

// rlRunSum[kp][vk] is the cumulative zero-run length for vk leading '0' bits
// starting from parameter kp (0..80), up to vk=18 (after which kp is guaranteed
// to be kpMax=80 and k=10 for every starting kp >= 8).
// Padded to 128 rows so kp&127 proves in-bounds access without a runtime check.
var rlRunSum [128][19]uint16

// krpNext[krp][gvk] gives the updated krp (clamped to [0, kpMax]) for gvk < 16,
// eliminating unpredictable per-coefficient branches in GR parameter adaptation.
// Padded to 128 rows so krp&127 proves in-bounds access without a runtime check.
var krpNext [128][16]uint8

func init() {
	for startKP := 0; startKP <= kpMax; startKP++ {
		kp := uint32(startKP)
		run := 0
		for vk := 1; vk <= 18; vk++ {
			k := kp >> lsGR
			run += 1 << k
			kp += upGR
			if kp > kpMax {
				kp = kpMax
			}
			rlRunSum[startKP][vk] = uint16(run)
		}
		for gvk := 0; gvk < 16; gvk++ {
			v := startKP
			if gvk == 0 {
				v -= 2
				if v < 0 {
					v = 0
				}
			} else if gvk != 1 {
				v += gvk
				if v > kpMax {
					v = kpMax
				}
			}
			krpNext[startKP][gvk] = uint8(v)
		}
	}
}

// rlgrDecode decodes a tile component's RLGR1 or RLGR3 coefficients
// (MS-RDPRFX 3.1.8.1.7) into out, TilePixels of them, as FreeRDP's
// rfx_rlgr_decode does; what the data doesn't reach is zero.
func rlgrDecode(mode uint8, data []byte, out []int16) error {
	out = out[:TilePixels]
	if len(data) == 0 {
		return ErrRLGRDecodeError
	}
	clear(out)
	if mode == RLGR3 {
		return rlgr3Decode(data, out)
	}
	return rlgr1Decode(data, out)
}

// refillRLGR tops up the 64-bit MSB-aligned bit accumulator to at least 56 valid
// bits when 8 bytes remain in data, or loads remaining bytes zero-padded.
func refillRLGR(data []byte, i uint, acc uint64, n uint) (uint, uint64, uint) {
	if len(data) >= 8 && i <= uint(len(data)-8) {
		acc |= binary.BigEndian.Uint64(data[i:i+8]) >> n
		i += (63 - n) >> 3
		n |= 56
		return i, acc, n
	}
	for n <= 56 && i < uint(len(data)) {
		acc |= uint64(data[i]) << (56 - n)
		i++
		n += 8
	}
	return i, acc, n
}

// runSlow counts a run of identical bits (bit=0 or bit=1) when the run spans
// past the currently buffered bits or reaches EOF, returning the run count and
// updated bit-reader state (without consuming the terminating opposite bit).
func runSlow(data []byte, i uint, acc uint64, n, left uint, bit uint64) (uint, uint, uint64, uint, uint) {
	var total uint
	inv := 0 - bit
	for left > 0 {
		if n < 32 {
			i, acc, n = refillRLGR(data, i, acc, n)
		}
		c := uint(bits.LeadingZeros64(acc ^ inv))
		avail := min(n, left)
		if c > avail {
			c = avail
		}
		acc <<= c
		n -= c
		left -= c
		total += c
		if c < avail {
			break
		}
	}
	return total, i, acc, n, left
}

func rlgr1Decode(data []byte, out []int16) error {
	out = out[:TilePixels]
	dataLen := uint(len(data))
	var (
		has8 = dataLen >= 8
		lim  uint
		i    uint
		acc  uint64
		n    uint
		left = dataLen * 8
		k    = uint32(1)
		kp   = uint32(1 << lsGR)
		kr   = uint32(1)
		krp  = uint32(1 << lsGR)
		o    uint
	)
	if has8 {
		lim = dataLen - 8
	}

	for left > 0 && o < TilePixels {
		if n < 32 {
			if has8 && i <= lim {
				acc |= binary.BigEndian.Uint64(data[i:i+8]) >> n
				i += (63 - n) >> 3
				n |= 56
			} else {
				i, acc, n = refillRLGR(data, i, acc, n)
			}
		}

		if k != 0 {
			// Run-length mode: leading '0's, terminating '1', k-bit rem, 1-bit sign.
			vk := uint(bits.LeadingZeros64(acc))
			if vk < n && vk < left {
				acc <<= vk + 1
				n -= vk + 1
				left -= vk + 1
			} else {
				vk, i, acc, n, left = runSlow(data, i, acc, n, left, 0)
				if left < 1 {
					break
				}
				if n < 1 {
					i, acc, n = refillRLGR(data, i, acc, n)
				}
				acc <<= 1
				n--
				left--
			}

			var run uint
			if vk > 0 {
				if vk <= 18 {
					run = uint(rlRunSum[kp&127][vk])
					kp += uint32(vk) * upGR
					if kp > kpMax {
						kp = kpMax
					}
				} else {
					extra := vk - 18
					if extra > TilePixels {
						extra = TilePixels
					}
					run = uint(rlRunSum[kp&127][18]) + extra<<(kpMax>>lsGR)
					kp = kpMax
				}
				k = kp >> lsGR
			}

			need := uint(k) + 1
			if left < need {
				break
			}
			if n < need {
				if has8 && i <= lim {
					acc |= binary.BigEndian.Uint64(data[i:i+8]) >> n
					i += (63 - n) >> 3
					n |= 56
				} else {
					i, acc, n = refillRLGR(data, i, acc, n)
				}
			}
			ks := uint32(acc >> (64 - need))
			acc <<= need
			n -= need
			left -= need
			run += uint(ks >> 1)
			sign := ks & 1

			// GR code: leading '1's, terminating '0', kr-bit remainder.
			if n < 32 {
				if has8 && i <= lim {
					acc |= binary.BigEndian.Uint64(data[i:i+8]) >> n
					i += (63 - n) >> 3
					n |= 56
				} else {
					i, acc, n = refillRLGR(data, i, acc, n)
				}
			}
			gvk := uint(bits.LeadingZeros64(^acc))
			if gvk < n && gvk < left {
				acc <<= gvk + 1
				n -= gvk + 1
				left -= gvk + 1
			} else {
				gvk, i, acc, n, left = runSlow(data, i, acc, n, left, 1)
				if left < 1 {
					break
				}
				if n < 1 {
					i, acc, n = refillRLGR(data, i, acc, n)
				}
				acc <<= 1
				n--
				left--
			}
			var rem uint32
			if kr > 0 {
				if left < uint(kr) {
					break
				}
				if n < uint(kr) {
					if has8 && i <= lim {
						acc |= binary.BigEndian.Uint64(data[i:i+8]) >> n
						i += (63 - n) >> 3
						n |= 56
					} else {
						i, acc, n = refillRLGR(data, i, acc, n)
					}
				}
				rem = uint32(acc >> (64 - uint(kr)))
				acc <<= uint(kr)
				n -= uint(kr)
				left -= uint(kr)
			}
			if gvk > 0xFFFF {
				gvk = 0xFFFF
			}
			code := uint32(gvk)<<kr | rem
			if gvk < 16 {
				krp = uint32(krpNext[krp&127][gvk])
			} else {
				krp += uint32(gvk)
				if krp > kpMax {
					krp = kpMax
				}
			}
			kr = krp >> lsGR

			if kp > dnGR {
				kp -= dnGR
			} else {
				kp = 0
			}
			k = kp >> lsGR
			if code >= 0x7FFF {
				return ErrRLGRDecodeError
			}
			mag := int16(code + 1)
			if sign != 0 {
				mag = -mag
			}
			if run < TilePixels-o {
				o += run
				out[o] = mag
				o++
			} else {
				o = TilePixels
			}
			continue
		}

		// Fast interior Golomb-Rice loop (k == 0, >= 8 bytes remaining):
		// avoids per-symbol left tracking, second refill checks, and kr==0 branching.
		if k == 0 && i < dataLen {
			cur := data[i:]
			for len(cur) >= 8 && o < TilePixels {
				if n < 32 {
					acc |= binary.BigEndian.Uint64(cur) >> n
					cur = cur[(63-n)>>3:]
					n |= 56
				}
				gvk := uint(bits.LeadingZeros64(^acc))
				krU := uint(kr) & 15
				tot := gvk + 1 + krU
				if tot > n {
					break
				}
				// n <= 63 when len(cur) >= 8 (n |= 56 never sets bit 6), so tot <= n implies gvk+1 <= 63.
				acc <<= (gvk + 1) & 63
				rem := uint32((acc >> (63 - krU)) >> 1)
				acc <<= krU
				n -= tot
				code := uint32(gvk)<<krU | rem
				if gvk < 16 {
					krp = uint32(krpNext[krp&127][gvk])
				} else {
					krp += uint32(gvk)
					if krp > kpMax {
						krp = kpMax
					}
				}
				kr = krp >> lsGR
				if code == 0 {
					kp += uqGR // kp < 8 in k==0 mode, so kp+3 <= 10 <= kpMax
					k = kp >> lsGR
					o++
					if k != 0 {
						break
					}
					continue
				}
				if kp > dqGR {
					kp -= dqGR
				} else {
					kp = 0
				}
				// k remains 0 because kp <= 7 and dqGR == 3.
				if code >= 0xFFFF {
					return ErrRLGRDecodeError
				}
				out[o] = int16((code >> 1) ^ -(code & 1))
				o++
			}
			i = dataLen - uint(len(cur))
		}
		left = (dataLen-i)*8 + n
		if k != 0 || left == 0 || o >= TilePixels {
			continue
		}

		// Tail / long-unary Golomb-Rice mode (k == 0), RLGR1: one value.
		if n < 32 {
			i, acc, n = refillRLGR(data, i, acc, n)
		}
		gvk := uint(bits.LeadingZeros64(^acc))
		if gvk < n && gvk < left {
			acc <<= gvk + 1
			n -= gvk + 1
			left -= gvk + 1
		} else {
			gvk, i, acc, n, left = runSlow(data, i, acc, n, left, 1)
			if left < 1 {
				break
			}
			if n < 1 {
				i, acc, n = refillRLGR(data, i, acc, n)
			}
			acc <<= 1
			n--
			left--
		}
		var rem uint32
		if kr > 0 {
			if left < uint(kr) {
				break
			}
			if n < uint(kr) {
				i, acc, n = refillRLGR(data, i, acc, n)
			}
			rem = uint32(acc >> (64 - uint(kr)))
			acc <<= uint(kr)
			n -= uint(kr)
			left -= uint(kr)
		}
		if gvk > 0xFFFF {
			gvk = 0xFFFF
		}
		code := uint32(gvk)<<kr | rem
		if gvk < 16 {
			krp = uint32(krpNext[krp&127][gvk])
		} else {
			krp += uint32(gvk)
			if krp > kpMax {
				krp = kpMax
			}
		}
		kr = krp >> lsGR

		if code == 0 {
			kp += uqGR
		} else if kp > dqGR {
			kp -= dqGR
		} else {
			kp = 0
		}
		k = kp >> lsGR
		if code >= 0xFFFF {
			return ErrRLGRDecodeError
		}
		out[o] = int16((code >> 1) ^ -(code & 1))
		o++
	}
	return nil
}

func rlgr3Decode(data []byte, out []int16) error {
	out = out[:TilePixels]
	dataLen := uint(len(data))
	var (
		has8 = dataLen >= 8
		lim  uint
		i    uint
		acc  uint64
		n    uint
		left = dataLen * 8
		k    = uint32(1)
		kp   = uint32(1 << lsGR)
		kr   = uint32(1)
		krp  = uint32(1 << lsGR)
		o    uint
	)
	if has8 {
		lim = dataLen - 8
	}

	for left > 0 && o < TilePixels {
		if n < 32 {
			if has8 && i <= lim {
				acc |= binary.BigEndian.Uint64(data[i:i+8]) >> n
				i += (63 - n) >> 3
				n |= 56
			} else {
				i, acc, n = refillRLGR(data, i, acc, n)
			}
		}

		if k != 0 {
			// Run-length mode: leading '0's, terminating '1', k-bit rem, 1-bit sign.
			vk := uint(bits.LeadingZeros64(acc))
			if vk < n && vk < left {
				acc <<= vk + 1
				n -= vk + 1
				left -= vk + 1
			} else {
				vk, i, acc, n, left = runSlow(data, i, acc, n, left, 0)
				if left < 1 {
					break
				}
				if n < 1 {
					i, acc, n = refillRLGR(data, i, acc, n)
				}
				acc <<= 1
				n--
				left--
			}

			var run uint
			if vk > 0 {
				if vk <= 18 {
					run = uint(rlRunSum[kp&127][vk])
					kp += uint32(vk) * upGR
					if kp > kpMax {
						kp = kpMax
					}
				} else {
					extra := vk - 18
					if extra > TilePixels {
						extra = TilePixels
					}
					run = uint(rlRunSum[kp&127][18]) + extra<<(kpMax>>lsGR)
					kp = kpMax
				}
				k = kp >> lsGR
			}

			need := uint(k) + 1
			if left < need {
				break
			}
			if n < need {
				if has8 && i <= lim {
					acc |= binary.BigEndian.Uint64(data[i:i+8]) >> n
					i += (63 - n) >> 3
					n |= 56
				} else {
					i, acc, n = refillRLGR(data, i, acc, n)
				}
			}
			ks := uint32(acc >> (64 - need))
			acc <<= need
			n -= need
			left -= need
			run += uint(ks >> 1)
			sign := ks & 1

			// GR code: leading '1's, terminating '0', kr-bit remainder.
			if n < 32 {
				if has8 && i <= lim {
					acc |= binary.BigEndian.Uint64(data[i:i+8]) >> n
					i += (63 - n) >> 3
					n |= 56
				} else {
					i, acc, n = refillRLGR(data, i, acc, n)
				}
			}
			gvk := uint(bits.LeadingZeros64(^acc))
			if gvk < n && gvk < left {
				acc <<= gvk + 1
				n -= gvk + 1
				left -= gvk + 1
			} else {
				gvk, i, acc, n, left = runSlow(data, i, acc, n, left, 1)
				if left < 1 {
					break
				}
				if n < 1 {
					i, acc, n = refillRLGR(data, i, acc, n)
				}
				acc <<= 1
				n--
				left--
			}
			var rem uint32
			if kr > 0 {
				if left < uint(kr) {
					break
				}
				if n < uint(kr) {
					if has8 && i <= lim {
						acc |= binary.BigEndian.Uint64(data[i:i+8]) >> n
						i += (63 - n) >> 3
						n |= 56
					} else {
						i, acc, n = refillRLGR(data, i, acc, n)
					}
				}
				rem = uint32(acc >> (64 - uint(kr)))
				acc <<= uint(kr)
				n -= uint(kr)
				left -= uint(kr)
			}
			if gvk > 0xFFFF {
				gvk = 0xFFFF
			}
			code := uint32(gvk)<<kr | rem
			if gvk < 16 {
				krp = uint32(krpNext[krp&127][gvk])
			} else {
				krp += uint32(gvk)
				if krp > kpMax {
					krp = kpMax
				}
			}
			kr = krp >> lsGR

			if kp > dnGR {
				kp -= dnGR
			} else {
				kp = 0
			}
			k = kp >> lsGR
			if code >= 0x7FFF {
				return ErrRLGRDecodeError
			}
			mag := int16(code + 1)
			if sign != 0 {
				mag = -mag
			}
			if run < TilePixels-o {
				o += run
				out[o] = mag
				o++
			} else {
				o = TilePixels
			}
			continue
		}

		// Fast interior Golomb-Rice loop (k == 0, >= 8 bytes remaining), RLGR3:
		// two values summing to code.
		if k == 0 && i < dataLen {
			cur := data[i:]
			for len(cur) >= 8 && o < TilePixels-1 {
				if n < 40 {
					acc |= binary.BigEndian.Uint64(cur) >> n
					cur = cur[(63-n)>>3:]
					n |= 56
				}
				gvk := uint(bits.LeadingZeros64(^acc))
				krU := uint(kr) & 15
				tot := gvk + 1 + krU
				if tot > n {
					break
				}
				// n <= 63 when len(cur) >= 8 (n |= 56 never sets bit 6), so tot <= n implies gvk+1 <= 63.
				acc2 := acc << ((gvk + 1) & 63)
				rem := uint32((acc2 >> (63 - krU)) >> 1)
				acc2 <<= krU
				n2 := n - tot
				code := uint32(gvk)<<krU | rem

				if code == 0 {
					acc = acc2
					n = n2
					if gvk < 16 {
						krp = uint32(krpNext[krp&127][gvk])
					} else {
						krp += uint32(gvk)
						if krp > kpMax {
							krp = kpMax
						}
					}
					kr = krp >> lsGR
					kp += 2 * uqGR // kp < 8 in k==0 mode, so kp+6 <= 13 <= kpMax
					k = kp >> lsGR
					o += 2
					if k != 0 {
						break
					}
					continue
				}

				nb := uint(bits.Len32(code))
				if nb > n2 {
					break // rare: refill/tail handled by slow path (acc/n untouched)
				}
				v1 := uint32(acc2 >> (64 - nb))
				acc = acc2 << nb
				n = n2 - nb
				if v1 > code {
					return ErrRLGRDecodeError
				}
				v2 := code - v1
				if v1 >= 0xFFFF || v2 >= 0xFFFF {
					return ErrRLGRDecodeError
				}
				if gvk < 16 {
					krp = uint32(krpNext[krp&127][gvk])
				} else {
					krp += uint32(gvk)
					if krp > kpMax {
						krp = kpMax
					}
				}
				kr = krp >> lsGR

				if v1 != 0 && v2 != 0 {
					if kp > 2*dqGR {
						kp -= 2 * dqGR
					} else {
						kp = 0
					}
				}
				// k remains 0 because kp <= 7 and 2*dqGR == 6.
				out[o] = int16((v1 >> 1) ^ -(v1 & 1))
				out[o+1] = int16((v2 >> 1) ^ -(v2 & 1))
				o += 2
			}
			i = dataLen - uint(len(cur))
		}
		left = (dataLen-i)*8 + n
		if k != 0 || left == 0 || o >= TilePixels {
			continue
		}

		// Tail / long-unary Golomb-Rice mode (k == 0), RLGR3: two values summing to code.
		if n < 32 {
			i, acc, n = refillRLGR(data, i, acc, n)
		}
		gvk := uint(bits.LeadingZeros64(^acc))
		if gvk < n && gvk < left {
			acc <<= gvk + 1
			n -= gvk + 1
			left -= gvk + 1
		} else {
			gvk, i, acc, n, left = runSlow(data, i, acc, n, left, 1)
			if left < 1 {
				break
			}
			if n < 1 {
				i, acc, n = refillRLGR(data, i, acc, n)
			}
			acc <<= 1
			n--
			left--
		}
		var rem uint32
		if kr > 0 {
			if left < uint(kr) {
				break
			}
			if n < uint(kr) {
				i, acc, n = refillRLGR(data, i, acc, n)
			}
			rem = uint32(acc >> (64 - uint(kr)))
			acc <<= uint(kr)
			n -= uint(kr)
			left -= uint(kr)
		}
		if gvk > 0xFFFF {
			gvk = 0xFFFF
		}
		code := uint32(gvk)<<kr | rem
		if gvk < 16 {
			krp = uint32(krpNext[krp&127][gvk])
		} else {
			krp += uint32(gvk)
			if krp > kpMax {
				krp = kpMax
			}
		}
		kr = krp >> lsGR

		var v1 uint32
		if code != 0 {
			nb := uint(bits.Len32(code))
			if left < nb {
				break
			}
			if n < nb {
				i, acc, n = refillRLGR(data, i, acc, n)
			}
			v1 = uint32(acc >> (64 - nb))
			acc <<= nb
			n -= nb
			left -= nb
			if v1 > code {
				return ErrRLGRDecodeError
			}
		}
		v2 := code - v1
		if v1 != 0 && v2 != 0 {
			if kp > 2*dqGR {
				kp -= 2 * dqGR
			} else {
				kp = 0
			}
		} else if v1 == 0 && v2 == 0 {
			kp += 2 * uqGR
		}
		k = kp >> lsGR
		if v1 >= 0xFFFF || v2 >= 0xFFFF {
			return ErrRLGRDecodeError
		}
		out[o] = int16((v1 >> 1) ^ -(v1 & 1))
		o++
		if o < TilePixels {
			out[o] = int16((v2 >> 1) ^ -(v2 & 1))
			o++
		}
	}
	return nil
}

// unmapSign turns code = 2*|v| - (v<0) back into v.
func unmapSign(code uint32) (int16, bool) {
	if code >= 0xFFFF {
		return 0, false
	}
	return int16((code >> 1) ^ -(code & 1)), true
}
