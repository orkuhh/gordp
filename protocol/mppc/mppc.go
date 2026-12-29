// Package mppc decompresses RDP bulk data compressed with MPPC
// (MS-RDPBCGR 3.1.8): RDP 4.0's, with an 8 KB history, and RDP 5.0's, with
// 64 KB.
package mppc

import (
	"encoding/binary"
	"errors"
	"math/bits"
)

// Compression flags (MS-RDPBCGR 2.2.9.1.2.1, compressionFlags): the type in
// the low four bits, then what the packet does to the history.
const (
	TypeMask   = 0x0f
	Type8K     = 0x00
	Type64K    = 0x01
	Compressed = 0x20
	AtFront    = 0x40
	Flushed    = 0x80
)

// ErrCorrupt is a packet that doesn't decode: it overruns the history, or
// refers to what isn't there.
var ErrCorrupt = errors.New("mppc: corrupt data")

// ErrType is a compression type other than MPPC.
var ErrType = errors.New("mppc: unsupported compression type")

// Decompressor holds the history packets refer back to; the server's
// compressor keeps the same. Not safe for concurrent use.
type Decompressor struct {
	history []byte
	pos     int
	valid   int  // history[0:valid] is valid; the rest is logically zero
	big     bool // 64 KB history
}

// Decompress returns the data of a packet with the compression flags
// given. The result is valid until the next call.
func (d *Decompressor) Decompress(data []byte, flags byte) ([]byte, error) {
	// Without a flag, the type means nothing: the packet goes as it is,
	// the history as it was.
	if flags&(Compressed|AtFront|Flushed) == 0 {
		return data, nil
	}
	switch flags & TypeMask {
	case Type8K:
		d.setType(false)
	case Type64K:
		d.setType(true)
	default:
		if flags&(Compressed|Flushed) == 0 {
			return data, nil
		}
		return nil, ErrType
	}
	if flags&AtFront != 0 {
		d.pos = 0
	}
	if flags&Flushed != 0 {
		d.pos = 0
		d.valid = 0
	}
	if flags&Compressed == 0 {
		return data, nil
	}

	start := d.pos
	pos := start
	h := d.history
	hLen := len(h)
	r := bitReader{data: data, rem: len(data) * 8}
	r.refill()
	if r.nbits == 64 && r.buf&0x8080808080808080 == 0 && pos < hLen {
		pos = r.bulkASCII(h, pos)
	}
	for r.rem >= 8 {
		if r.nbits < 32 {
			r.refill()
			if r.nbits == 64 && r.buf&0x8080808080808080 == 0 && pos < hLen {
				pos = r.bulkASCII(h, pos)
				continue
			}
		}
		// Bit 63 is 0 => 8-bit ASCII literal; 10 + 7 bits => 0x80|v.
		if int64(r.buf) >= 0 {
			if pos >= hLen {
				if pos > d.valid {
					d.valid = pos
				}
				return nil, ErrCorrupt
			}
			h[pos] = byte(r.readFast(8))
			pos++
			continue
		}
		if (r.buf >> 62) == 0b10 {
			if r.rem < 9 {
				if pos > d.valid {
					d.valid = pos
				}
				return nil, ErrCorrupt
			}
			lit := byte(r.readFast(9)&0x7f) | 0x80
			if pos >= hLen {
				if pos > d.valid {
					d.valid = pos
				}
				return nil, ErrCorrupt
			}
			h[pos] = lit
			pos++
			continue
		}

		offset, ok := d.offset(&r)
		if !ok || offset == 0 {
			if pos > d.valid {
				d.valid = pos
			}
			return nil, ErrCorrupt
		}
		length, ok := matchLength(&r, d.big)
		if !ok {
			if pos > d.valid {
				d.valid = pos
			}
			return nil, ErrCorrupt
		}
		if pos+length > hLen {
			if pos > d.valid {
				d.valid = pos
			}
			return nil, ErrCorrupt
		}
		mask := hLen - 1
		src := pos - offset
		if src >= 0 && offset > 0 {
			end := pos + length
			dst := h[pos:end]
			switch offset {
			case 1:
				fillByte(dst, h[src])
			case 2:
				if length >= 2 {
					dst[0], dst[1] = h[src], h[src+1]
					doubleCopy(dst, 2)
				} else {
					dst[0] = h[src]
				}
			case 4:
				if length >= 4 {
					copy(dst[:4], h[src:pos])
					doubleCopy(dst, 4)
				} else {
					copy(dst, h[src:src+length])
				}
			default:
				if offset >= length {
					copy(dst, h[src:src+length])
				} else {
					copied := copy(dst, h[src:pos])
					doubleCopy(dst, copied)
				}
			}
			pos = end
			continue
		}
		if d.valid < hLen {
			if pos > d.valid {
				d.valid = pos
			}
			clear(h[d.valid:])
			d.valid = hLen
		}
		if offset < hLen {
			src += hLen
			dst := h[pos : pos+length]
			if length <= offset {
				n1 := min(length, hLen-src)
				copy(dst[:n1], h[src:src+n1])
				if n1 < length {
					copy(dst[n1:], h[:length-n1])
				}
			} else {
				switch offset {
				case 1:
					fillByte(dst, h[src])
				case 2:
					n1 := min(2, hLen-src)
					copy(dst[:n1], h[src:src+n1])
					if n1 < 2 {
						copy(dst[n1:2], h[:2-n1])
					}
					if length >= 8 {
						v := uint64(binary.LittleEndian.Uint16(dst[:2])) * 0x0001000100010001
						binary.LittleEndian.PutUint64(dst, v)
						doubleCopy(dst, 8)
					} else {
						doubleCopy(dst, 2)
					}
				case 4:
					n1 := min(4, hLen-src)
					copy(dst[:n1], h[src:src+n1])
					if n1 < 4 {
						copy(dst[n1:4], h[:4-n1])
					}
					if length >= 8 {
						p := uint64(binary.LittleEndian.Uint32(dst[:4]))
						binary.LittleEndian.PutUint64(dst, p|p<<32)
						doubleCopy(dst, 8)
					} else {
						doubleCopy(dst, 4)
					}
				default:
					n1 := min(offset, hLen-src)
					copy(dst[:n1], h[src:src+n1])
					if n1 < offset {
						copy(dst[n1:offset], h[:offset-n1])
					}
					doubleCopy(dst, offset)
				}
			}
			pos += length
			continue
		}
		// Offsets past the history size keep the reference ring formula.
		for i := 0; i < length; i++ {
			h[pos] = h[(src+i)&mask]
			pos++
		}
	}
	d.pos = pos
	if pos > d.valid {
		d.valid = pos
	}
	return h[start:pos], nil
}

// fillByte fills dst with b.
func fillByte(dst []byte, b byte) {
	n := len(dst)
	if n < 8 {
		for i := range dst {
			dst[i] = b
		}
		return
	}
	v := uint64(b) * 0x0101010101010101
	binary.LittleEndian.PutUint64(dst, v)
	doubleCopy(dst, 8)
}

// doubleCopy repeats the already-filled prefix dst[:copied] across dst.
func doubleCopy(dst []byte, copied int) {
	for copied < len(dst) {
		copied += copy(dst[copied:], dst[:copied])
	}
}

func (d *Decompressor) setType(big bool) {
	size := 8 << 10
	if big {
		size = 64 << 10
	}
	if d.history == nil || d.big != big {
		d.history, d.pos, d.valid, d.big = make([]byte, size), 0, size, big
	}
}

// offset reads a copy offset, after the 11 that marks one.
func (d *Decompressor) offset(r *bitReader) (int, bool) {
	if r.nbits < 19 {
		return d.offsetSlow(r)
	}
	if d.big {
		p := r.buf >> 59
		if p == 0b11111 { // 6 bits: 0–63
			return int(r.readFast(11) & 0x3f), true
		}
		if p == 0b11110 { // 8 bits: 64–319
			return int(r.readFast(13)&0xff) + 64, true
		}
		if p>>1 == 0b1110 { // 11 bits: 320–2367
			return int(r.readFast(15)&0x7ff) + 320, true
		}
		return int(r.readFast(19)&0xffff) + 2368, true
	}
	p := r.buf >> 60
	if p == 0b1111 { // 6 bits: 0–63
		return int(r.readFast(10) & 0x3f), true
	}
	if p == 0b1110 { // 8 bits: 64–319
		return int(r.readFast(12)&0xff) + 64, true
	}
	return int(r.readFast(16)&0x1fff) + 320, true
}

//go:noinline
func (d *Decompressor) offsetSlow(r *bitReader) (int, bool) {
	if r.left() < 3 {
		return 0, false
	}
	if d.big {
		p := r.peek(5)
		switch {
		case p == 0b11111: // 6 bits: 0–63
			return int(r.read(11) & 0x3f), r.ok()
		case p == 0b11110: // 8 bits: 64–319
			return int(r.read(13)&0xff) + 64, r.ok()
		case p>>1 == 0b1110: // 11 bits: 320–2367
			return int(r.read(15)&0x7ff) + 320, r.ok()
		default: // 110 + 16 bits: 2368–65535
			return int(r.read(19)&0xffff) + 2368, r.ok()
		}
	}
	p := r.peek(4)
	switch {
	case p == 0b1111: // 6 bits: 0–63
		return int(r.read(10) & 0x3f), r.ok()
	case p == 0b1110: // 8 bits: 64–319
		return int(r.read(12)&0xff) + 64, r.ok()
	default: // 110 + 13 bits: 320–8191
		return int(r.read(16)&0x1fff) + 320, r.ok()
	}
}

// matchLength reads the length of a match: 0 is 3; k ones, a 0, then k+1
// bits are 2^(k+1) plus those bits.
func matchLength(r *bitReader, big bool) (int, bool) {
	maxOnes := 11 // up to 8191
	if big {
		maxOnes = 14 // up to 65535
	}
	if r.nbits < maxOnes+1 {
		r.refill()
	}
	k := bits.LeadingZeros64(^r.buf)
	if k > maxOnes || k+1 > r.rem {
		r.bad = true
		return 0, false
	}
	r.buf <<= uint(k + 1)
	r.nbits -= k + 1
	r.rem -= k + 1
	if k == 0 {
		return 3, true
	}
	if k+1 > r.rem {
		r.bad = true
		return 0, false
	}
	if r.nbits < k+1 {
		r.refill()
	}
	return 1<<(k+1) + int(r.readFast(k+1)), true
}

// bitReader reads bits most significant first using a 64-bit accumulator.
type bitReader struct {
	data  []byte
	pos   int
	buf   uint64
	nbits int
	rem   int  // remaining bits in data
	bad   bool // read past the end
}

func (r *bitReader) left() int { return r.rem }

func (r *bitReader) ok() bool { return !r.bad }

func (r *bitReader) refill() {
	if r.pos+8 <= len(r.data) {
		nbytes := (64 - r.nbits) >> 3
		r.buf |= (binary.BigEndian.Uint64(r.data[r.pos:]) >> uint(64-nbytes*8)) << uint(64-r.nbits-nbytes*8)
		r.pos += nbytes
		r.nbits += nbytes * 8
		return
	}
	r.refillTail()
}

//go:noinline
func (r *bitReader) refillTail() {
	for r.nbits <= 56 && r.pos < len(r.data) {
		r.buf |= uint64(r.data[r.pos]) << uint(56-r.nbits)
		r.pos++
		r.nbits += 8
	}
}

// bulkASCII copies a run of byte-aligned 8-bit ASCII literals into h at pos.
// The caller has checked that r.nbits is 64, all eight buffered bytes are
// below 0x80, and pos < len(h).
func (r *bitReader) bulkASCII(h []byte, pos int) int {
	src := r.pos - 8
	maxN := len(r.data) - src
	if room := len(h) - pos; room < maxN {
		maxN = room
	}
	n := 8
	if maxN < n {
		n = maxN
	}
	for n+8 <= maxN && binary.LittleEndian.Uint64(r.data[src+n:])&0x8080808080808080 == 0 {
		n += 8
	}
	for n < maxN && r.data[src+n] < 0x80 {
		n++
	}
	copy(h[pos:pos+n], r.data[src:src+n])
	pos += n
	r.pos = src + n
	r.rem -= n * 8
	r.nbits = 0
	r.buf = 0
	r.refill()
	return pos
}

// peek returns the next n (at most 32) bits, zeros past the end.
func (r *bitReader) peek(n int) uint32 {
	if n == 0 {
		return 0
	}
	if r.nbits < n {
		r.refill()
	}
	return uint32(r.buf >> (64 - uint(n)))
}

func (r *bitReader) readFast(n int) uint32 {
	v := uint32(r.buf >> (64 - uint(n)))
	r.buf <<= uint(n)
	r.nbits -= n
	r.rem -= n
	return v
}

// read returns the next n bits, marking the reader bad past the end.
func (r *bitReader) read(n int) uint32 {
	if n == 0 {
		return 0
	}
	if n > r.rem {
		r.bad = true
	}
	if r.nbits < n {
		r.refill()
	}
	v := uint32(r.buf >> (64 - uint(n)))
	if n >= r.nbits {
		r.buf = 0
		r.nbits = 0
	} else {
		r.buf <<= uint(n)
		r.nbits -= n
	}
	r.rem -= n
	return v
}
