// Package zgfx decompresses RDP 8.0 bulk data (MS-RDPEGFX 2.2.5, 3.1.9.1),
// which the graphics pipeline's channel carries: RDP_SEGMENTED_DATA, one
// segment or many, each compressed or not against a 2.5 MB history.
package zgfx

import (
	"encoding/binary"
	"errors"
	"math/bits"
)

const (
	segmentedSingle    = 0xe0
	segmentedMultipart = 0xe1

	packetCompressed = 0x20

	historySize = 2500000
	// maxSegment is the most a segment decompresses to.
	maxSegment = 65535
	// maxMultipartOutput bounds total multipart decompression output.
	maxMultipartOutput = 64 << 20
)

// ErrCorrupt is data that doesn't decode.
var ErrCorrupt = errors.New("zgfx: corrupt data")

// token is one of the prefix codes a segment's bits are made of
// (MS-RDPEGFX 3.1.9.1.1): a literal, given or with valueBits of it, or a
// match whose distance is valueBase plus valueBits of it.
type token struct {
	prefixLen  int
	prefixCode uint32
	valueBits  int
	match      bool
	valueBase  uint32
}

// tokens, in the order of their prefixes' lengths, as the spec lists them.
var tokens = [...]token{
	{1, 0, 8, false, 0},
	{5, 17, 5, true, 0},
	{5, 18, 7, true, 32},
	{5, 19, 9, true, 160},
	{5, 20, 10, true, 672},
	{5, 21, 12, true, 1696},
	{5, 24, 0, false, 0x00},
	{5, 25, 0, false, 0x01},
	{6, 44, 14, true, 5792},
	{6, 45, 15, true, 22176},
	{6, 52, 0, false, 0x02},
	{6, 53, 0, false, 0x03},
	{6, 54, 0, false, 0xff},
	{7, 92, 18, true, 54944},
	{7, 93, 20, true, 317088},
	{7, 110, 0, false, 0x04},
	{7, 111, 0, false, 0x05},
	{7, 112, 0, false, 0x06},
	{7, 113, 0, false, 0x07},
	{7, 114, 0, false, 0x08},
	{7, 115, 0, false, 0x09},
	{7, 116, 0, false, 0x0a},
	{7, 117, 0, false, 0x0b},
	{7, 118, 0, false, 0x3a},
	{7, 119, 0, false, 0x3b},
	{7, 120, 0, false, 0x3c},
	{7, 121, 0, false, 0x3d},
	{7, 122, 0, false, 0x3e},
	{7, 123, 0, false, 0x3f},
	{7, 124, 0, false, 0x40},
	{7, 125, 0, false, 0x80},
	{8, 188, 20, true, 1365664},
	{8, 189, 21, true, 2414240},
	{8, 252, 0, false, 0x0c},
	{8, 253, 0, false, 0x38},
	{8, 254, 0, false, 0x39},
	{8, 255, 0, false, 0x66},
	{9, 380, 22, true, 4511392},
	{9, 381, 23, true, 8705696},
	{9, 382, 24, true, 17094304},
}

// tokTable maps the 8 bits after a leading '1' bit to a packed token:
//   - bits 0..31:  valueBase (literal byte or match distance base)
//   - bits 32..39: prefixLen (0 = invalid, 5..9)
//   - bits 40..47: valueBits (0 for fixed literal, 5..24 for match)
//   - bit 48:      1 if match, 0 if fixed literal
//
// Tokens starting with '0' are handled directly (1-bit prefix + 8-bit literal)
// without touching tokTable.
var tokTable [256]uint64

func init() {
	var seen [512]bool
	for _, t := range tokens {
		shift := 9 - t.prefixLen
		base := int(t.prefixCode) << shift
		for j := range 1 << shift {
			idx := base + j
			if seen[idx] {
				panic("zgfx: ambiguous prefix")
			}
			seen[idx] = true
			if idx >= 256 {
				var entry uint64 = uint64(t.valueBase) |
					uint64(t.prefixLen)<<32 |
					uint64(t.valueBits)<<40
				if t.match {
					entry |= 1 << 48
				}
				tokTable[idx-256] = entry
			}
		}
	}
}

// Decompressor holds the history segments refer back to. One per channel;
// not safe for concurrent use.
type Decompressor struct {
	history []byte
	pos     int
}

// NewDecompressor returns a decompressor with an empty history.
func NewDecompressor() *Decompressor {
	return &Decompressor{history: make([]byte, historySize)}
}

// Reset clears the sliding history and position in place without reallocating
// the 2.5 MiB history buffer. Safe to call on a nil or zero-value Decompressor.
func (z *Decompressor) Reset() {
	if z == nil {
		return
	}
	if len(z.history) >= historySize {
		clear(z.history[:historySize])
	}
	z.pos = 0
}

func (z *Decompressor) ensureHistory() {
	if len(z.history) < historySize {
		z.history = make([]byte, historySize)
		z.pos = 0
	}
}

// Decompress returns the data of an RDP_SEGMENTED_DATA.
func (z *Decompressor) Decompress(data []byte) ([]byte, error) {
	return z.DecompressAppend(nil, data)
}

// DecompressAppend appends the decompressed data of an RDP_SEGMENTED_DATA to
// dst and returns the extended slice. Callers can pass dst[:0] to reuse backing
// storage across calls with zero steady-state allocations.
func (z *Decompressor) DecompressAppend(dst, data []byte) ([]byte, error) {
	if z == nil {
		return nil, errors.New("zgfx: nil decompressor")
	}
	z.ensureHistory()
	if len(data) < 1 {
		return nil, ErrCorrupt
	}
	switch data[0] {
	case segmentedSingle:
		return z.segment(dst, data[1:], true)
	case segmentedMultipart:
		if len(data) < 7 {
			return nil, ErrCorrupt
		}
		le := binary.LittleEndian
		count := int(le.Uint16(data[1:]))
		size := uint64(le.Uint32(data[3:]))
		if size > uint64(count)*maxSegment || size > maxMultipartOutput {
			return nil, ErrCorrupt
		}
		// Bound initial pre-allocation against tiny adversarial packets claiming huge size,
		// while avoiding slice regrowth on real compressed frames (up to 64:1 ratio).
		// Clamp before multiplying so len(data)*64 cannot overflow 32-bit int.
		initCap := int(min(size, max(uint64(min(len(data), maxMultipartOutput/64))*64, 4096)))
		if cap(dst)-len(dst) < initCap {
			grown := make([]byte, len(dst), len(dst)+initCap)
			copy(grown, dst)
			dst = grown
		}
		baseLen := len(dst)
		out := dst
		rest := data[7:]
		for range count {
			if len(rest) < 4 {
				return nil, ErrCorrupt
			}
			rawN := uint64(le.Uint32(rest))
			if rawN > uint64(len(rest)-4) {
				return nil, ErrCorrupt
			}
			n := int(rawN)
			var err error
			if out, err = z.segment(out, rest[4:4+n], false); err != nil {
				return nil, err
			}
			produced := len(out) - baseLen
			if uint64(produced) > size {
				return nil, ErrCorrupt
			}
			// Once real decoded output exists, reserve ahead in bounded
			// doubling steps so highly compressed multipart frames do not
			// pay for dozens of small append regrowths. Capacity never
			// exceeds the declared total, which was validated above.
			if produced >= 32768 && uint64(produced) < size {
				need := min(uint64(maxSegment), size-uint64(produced))
				if uint64(cap(out)-len(out)) < need {
					want := uint64(cap(out)) * 2
					if alt := uint64(len(out)) + need; alt > want {
						want = alt
					}
					if limit := uint64(baseLen) + size; want > limit {
						want = limit
					}
					grown := make([]byte, len(out), int(want))
					copy(grown, out)
					out = grown
				}
			}
			rest = rest[4+n:]
		}
		if uint64(len(out)-baseLen) != size {
			return nil, ErrCorrupt
		}
		return out, nil
	}
	return nil, ErrCorrupt
}

// appendHistory appends segLen bytes ending at endPos (which may have wrapped
// once past historySize from segStart) to out.
func appendHistory(out, h []byte, segStart, endPos, segLen int, exactAlloc bool) []byte {
	if segLen == 0 {
		if out == nil {
			return []byte{}
		}
		return out
	}
	if exactAlloc && cap(out)-len(out) < segLen {
		grown := make([]byte, len(out), len(out)+segLen)
		copy(grown, out)
		out = grown
	}
	if segStart+segLen <= len(h) {
		return append(out, h[segStart:segStart+segLen]...)
	}
	out = append(out, h[segStart:]...)
	return append(out, h[:endPos]...)
}

// segment decodes one RDP8_BULK_ENCODED_DATA directly into z.history and
// appends the decoded bytes to out in a single contiguous copy (two on ring wrap).
func (z *Decompressor) segment(out, seg []byte, exactAlloc bool) ([]byte, error) {
	if len(seg) < 1 {
		return nil, ErrCorrupt
	}
	flags, body := seg[0], seg[1:]
	if flags&packetCompressed == 0 {
		if len(body) > maxSegment {
			return nil, ErrCorrupt
		}
		z.write(body)
		if exactAlloc && cap(out)-len(out) < len(body) {
			grown := make([]byte, len(out), len(out)+len(body))
			copy(grown, out)
			out = grown
		}
		return append(out, body...), nil
	}
	// The last byte is how many bits of the one before are padding.
	if len(body) < 1 {
		return nil, ErrCorrupt
	}
	pad := int(body[len(body)-1])
	body = body[:len(body)-1]
	if pad > 7 || (len(body) == 0 && pad > 0) {
		return nil, ErrCorrupt
	}
	// Guard len(body)*8 and bi*8 against signed int overflow on 32-bit targets.
	const maxBodyBytes = int(^uint(0)>>1) / 8
	if len(body) > maxBodyBytes {
		return nil, ErrCorrupt
	}

	h := z.history[:historySize]
	pos := z.pos
	if uint(pos) >= historySize {
		pos = 0
	}
	segStart := pos
	segLen := 0

	// Register-local 64-bit MSB-aligned bit accumulator.
	var (
		buf   uint64
		nbits uint
		bi    int
		left  = len(body)*8 - pad
	)
	bodyLen := len(body)

	for left > 0 {
		if nbits < 33 {
			if bi+8 <= bodyLen {
				buf |= binary.BigEndian.Uint64(body[bi:]) >> nbits
				bi += int((63 - nbits) >> 3)
				nbits |= 56
			} else {
				for nbits <= 56 && bi < bodyLen {
					buf |= uint64(body[bi]) << (56 - nbits)
					bi++
					nbits += 8
				}
			}
		}

		// Fast path: MSB == 0 => 1-bit prefix + 8-bit raw literal.
		if int64(buf) >= 0 {
			if left < 9 {
				// Match reference side effect: if segment still has room,
				// truncated 8-bit read returns 0, puts 0 into history, then fails.
				if segLen < maxSegment {
					h[pos] = 0
					if pos++; pos == historySize {
						pos = 0
					}
				}
				z.pos = pos
				return nil, ErrCorrupt
			}
			if segLen >= maxSegment {
				z.pos = pos
				return nil, ErrCorrupt
			}
			h[pos] = byte(buf >> 55)
			if pos++; pos == historySize {
				pos = 0
			}
			segLen++
			buf <<= 9
			nbits -= 9
			left -= 9
			continue
		}

		// MSB == 1: single 256-entry L1 table lookup.
		entry := tokTable[(buf>>55)&0xFF]
		plen := uint(byte(entry >> 32))
		if plen == 0 || int(plen) > left {
			z.pos = pos
			return nil, ErrCorrupt
		}
		buf <<= plen
		nbits -= plen
		left -= int(plen)

		if entry&(1<<48) == 0 {
			// Fixed literal (valueBits == 0).
			if segLen >= maxSegment {
				z.pos = pos
				return nil, ErrCorrupt
			}
			h[pos] = byte(entry)
			if pos++; pos == historySize {
				pos = 0
			}
			segLen++
			continue
		}

		// Match token: read valueBits distance offset.
		vbits := uint(byte(entry >> 40))
		if int(vbits) > left {
			z.pos = pos
			return nil, ErrCorrupt
		}
		// Because nbits >= 33 before the token and plen <= 9, nbits >= 24 >= vbits
		// whenever enough input bytes exist.
		if nbits < vbits {
			if bi+8 <= bodyLen {
				buf |= binary.BigEndian.Uint64(body[bi:]) >> nbits
				bi += int((63 - nbits) >> 3)
				nbits |= 56
			} else {
				for nbits <= 56 && bi < bodyLen {
					buf |= uint64(body[bi]) << (56 - nbits)
					bi++
					nbits += 8
				}
			}
		}
		distance := int(uint32(entry) + uint32(buf>>(64-vbits)))
		buf <<= vbits
		nbits -= vbits
		left -= int(vbits)

		if distance == 0 {
			// Unencoded run: 15-bit count, byte-align, then raw bytes.
			if left < 15 {
				z.pos = pos
				return nil, ErrCorrupt
			}
			if nbits < 15 {
				if bi+8 <= bodyLen {
					buf |= binary.BigEndian.Uint64(body[bi:]) >> nbits
					bi += int((63 - nbits) >> 3)
					nbits |= 56
				} else {
					for nbits <= 56 && bi < bodyLen {
						buf |= uint64(body[bi]) << (56 - nbits)
						bi++
						nbits += 8
					}
				}
			}
			n := int(buf >> (64 - 15))
			buf <<= 15
			nbits -= 15
			left -= 15

			bitPos := bi*8 - int(nbits)
			if skip := (8 - bitPos&7) & 7; skip > 0 {
				bitPos += skip
				left -= skip
			}
			if left < 8*n || segLen+n > maxSegment {
				z.pos = pos
				return nil, ErrCorrupt
			}
			bytePos := bitPos >> 3
			raw := body[bytePos : bytePos+n]
			bi = bytePos + n
			buf = 0
			nbits = 0
			left -= 8 * n
			pos = writeHistory(h, pos, raw)
			segLen += n
			continue
		}

		if distance > historySize {
			z.pos = pos
			return nil, ErrCorrupt
		}

		// Decode match length using LeadingZeros64(^buf):
		// 0 -> 3; k ones + 0 + (k+1) extra bits -> (4<<(k-1)) + extra.
		if nbits < 32 {
			if bi+8 <= bodyLen {
				buf |= binary.BigEndian.Uint64(body[bi:]) >> nbits
				bi += int((63 - nbits) >> 3)
				nbits |= 56
			} else {
				for nbits <= 56 && bi < bodyLen {
					buf |= uint64(body[bi]) << (56 - nbits)
					bi++
					nbits += 8
				}
			}
		}
		if left < 1 {
			z.pos = pos
			return nil, ErrCorrupt
		}
		var n int
		if int64(buf) >= 0 {
			n = 3
			buf <<= 1
			nbits--
			left--
		} else {
			ones := uint(bits.LeadingZeros64(^buf))
			if ones > 15 {
				z.pos = pos
				return nil, ErrCorrupt
			}
			extra := ones + 1
			totalBits := extra + extra // ones + 1 (zero) + (ones+1) extra
			if int(totalBits) > left {
				z.pos = pos
				return nil, ErrCorrupt
			}
			buf <<= ones + 1
			n = (4 << (ones - 1)) + int(buf>>(64-extra))
			buf <<= extra
			nbits -= totalBits
			left -= int(totalBits)
		}

		if segLen+n > maxSegment {
			z.pos = pos
			return nil, ErrCorrupt
		}

		// Copy n bytes from distance back in h directly into h[pos:].
		src := pos - distance
		if src < 0 {
			src += historySize
		}
		if src < pos && pos+n <= historySize {
			if distance >= n {
				// Non-overlapping linear copy.
				if n <= 16 {
					d := h[pos : pos+n]
					s := h[src : src+n]
					if n >= 8 {
						binary.LittleEndian.PutUint64(d[0:], binary.LittleEndian.Uint64(s[0:]))
						binary.LittleEndian.PutUint64(d[n-8:], binary.LittleEndian.Uint64(s[n-8:]))
					} else if n >= 4 {
						binary.LittleEndian.PutUint32(d[0:], binary.LittleEndian.Uint32(s[0:]))
						binary.LittleEndian.PutUint32(d[n-4:], binary.LittleEndian.Uint32(s[n-4:]))
					} else {
						d[0], d[1], d[2] = s[0], s[1], s[2]
					}
				} else {
					copy(h[pos:pos+n], h[src:src+n])
				}
				pos += n
			} else {
				// Overlapping repeat (distance < n): seed an 8-byte repeated
				// pattern for distance 1/2/4 and double it with copy; other
				// distances double from the contiguous history prefix.
				end := pos + n
				d := h[pos:end]
				switch distance {
				case 1:
					b := h[src]
					if n >= 8 {
						binary.LittleEndian.PutUint64(d, uint64(b)*0x0101010101010101)
						copied := 8
						for copied < n {
							copied += copy(d[copied:], d[:copied])
						}
					} else {
						for i := range d {
							d[i] = b
						}
					}
					pos = end
				case 2:
					v16 := uint64(binary.LittleEndian.Uint16(h[src:]))
					if n >= 8 {
						v64 := v16 | v16<<16 | v16<<32 | v16<<48
						binary.LittleEndian.PutUint64(d, v64)
						copied := 8
						for copied < n {
							copied += copy(d[copied:], d[:copied])
						}
					} else {
						for i := range d {
							d[i] = byte(v16 >> ((i & 1) * 8))
						}
					}
					pos = end
				case 4:
					v32 := uint64(binary.LittleEndian.Uint32(h[src:]))
					if n >= 8 {
						binary.LittleEndian.PutUint64(d, v32|v32<<32)
						copied := 8
						for copied < n {
							copied += copy(d[copied:], d[:copied])
						}
					} else {
						for i := range d {
							d[i] = byte(v32 >> ((i & 3) * 8))
						}
					}
					pos = end
				default:
					for pos < end {
						pos += copy(h[pos:end], h[src:pos])
					}
				}
			}
			if pos == historySize {
				pos = 0
			}
		} else {
			rem := n
			if distance >= rem {
				// Non-overlapping match: copy contiguous runs, splitting
				// only where the source or destination wraps the ring.
				for rem > 0 {
					k := min(rem, historySize-src, historySize-pos)
					copy(h[pos:pos+k], h[src:src+k])
					rem -= k
					if src += k; src == historySize {
						src = 0
					}
					if pos += k; pos == historySize {
						pos = 0
					}
				}
			} else {
				// Overlapping repeat across one or more ring wraps: fill
				// each contiguous destination chunk from its pattern seed
				// and double it with copy.
				for rem > 0 {
					k := min(rem, historySize-pos)
					fillOverlapChunk(h[pos:pos+k], h, src, distance)
					rem -= k
					if pos += k; pos == historySize {
						pos = 0
						src = historySize - distance
						if src == historySize {
							src = 0
						}
					} else if src += k; src >= historySize {
						src -= historySize
					}
				}
			}
		}
		segLen += n
	}

	z.pos = pos
	return appendHistory(out, h, segStart, pos, segLen, exactAlloc), nil
}

// repeatPattern64 returns the 8-byte repeated pattern of an overlapping
// match with distance 1, 2, or 4 starting at src in h, wrapping cleanly.
func repeatPattern64(h []byte, src, distance int) uint64 {
	switch distance {
	case 1:
		return uint64(h[src]) * 0x0101010101010101
	case 2:
		var v uint64
		if src+2 <= len(h) {
			v = uint64(binary.LittleEndian.Uint16(h[src:]))
		} else {
			v = uint64(h[src]) | uint64(h[0])<<8
		}
		return v | v<<16 | v<<32 | v<<48
	case 4:
		var v uint64
		if src+4 <= len(h) {
			v = uint64(binary.LittleEndian.Uint32(h[src:]))
		} else {
			var b [4]byte
			for i := range b {
				p := src + i
				if p >= len(h) {
					p -= len(h)
				}
				b[i] = h[p]
			}
			v = uint64(binary.LittleEndian.Uint32(b[:]))
		}
		return v | v<<32
	}
	return 0
}

// copyCircular copies n bytes from h starting at src into dst[:n], wrapping
// at len(h).
func copyCircular(dst, h []byte, src, n int) {
	if src+n <= len(h) {
		copy(dst[:n], h[src:src+n])
		return
	}
	first := len(h) - src
	copy(dst[:first], h[src:])
	copy(dst[first:n], h[:n-first])
}

// fillOverlapChunk fills one contiguous destination chunk d with an
// overlapping repeat of the distance bytes before it in h starting at src.
func fillOverlapChunk(d, h []byte, src, distance int) {
	copied := 0
	if (distance == 1 || distance == 2 || distance == 4) && len(d) >= 8 {
		binary.LittleEndian.PutUint64(d, repeatPattern64(h, src, distance))
		copied = 8
	} else {
		copied = min(distance, len(d))
		copyCircular(d[:copied], h, src, copied)
	}
	for copied < len(d) {
		copied += copy(d[copied:], d[:copied])
	}
}

func writeHistory(h []byte, pos int, p []byte) int {
	if len(p) >= historySize {
		p = p[len(p)-historySize:]
	}
	for len(p) > 0 {
		n := copy(h[pos:], p)
		p = p[n:]
		if pos += n; pos == historySize {
			pos = 0
		}
	}
	return pos
}

func (z *Decompressor) write(p []byte) {
	z.pos = writeHistory(z.history[:historySize], z.pos, p)
}
