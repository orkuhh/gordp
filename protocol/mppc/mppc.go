// Package mppc decompresses RDP bulk data compressed with MPPC
// (MS-RDPBCGR 3.1.8): RDP 4.0's, with an 8 KB history, and RDP 5.0's, with
// 64 KB.
package mppc

import (
	"encoding/binary"
	"errors"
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
		if flags&Compressed == 0 {
			return data, nil
		}
		return nil, ErrType
	}
	if flags&AtFront != 0 {
		d.pos = 0
	}
	if flags&Flushed != 0 {
		d.pos = 0
		clear(d.history)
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
	for r.rem >= 8 {
		if r.nbits < 24 {
			r.refill()
		}
		// Bit 63 is 0 => 8-bit ASCII literal; 10 + 7 bits => 0x80|v.
		if int64(r.buf) >= 0 {
			if pos >= hLen {
				d.pos = pos
				return nil, ErrCorrupt
			}
			h[pos] = byte(r.readFast(8))
			pos++
			continue
		}
		if (r.buf >> 62) == 0b10 {
			if r.rem < 9 {
				d.pos = pos
				return nil, ErrCorrupt
			}
			lit := byte(r.readFast(9)&0x7f) | 0x80
			if pos >= hLen {
				d.pos = pos
				return nil, ErrCorrupt
			}
			h[pos] = lit
			pos++
			continue
		}

		offset, ok := d.offset(&r)
		if !ok {
			d.pos = pos
			return nil, ErrCorrupt
		}
		length, ok := matchLength(&r, d.big)
		if !ok {
			d.pos = pos
			return nil, ErrCorrupt
		}
		if pos+length > hLen {
			d.pos = pos
			return nil, ErrCorrupt
		}
		mask := hLen - 1
		src := pos - offset
		if src >= 0 && offset > 0 {
			end := pos + length
			for pos < end {
				pos += copy(h[pos:end], h[src:pos])
			}
			continue
		}
		for i := 0; i < length; i++ {
			h[pos] = h[(src+i)&mask]
			pos++
		}
	}
	d.pos = pos
	return h[start:pos], nil
}

func (d *Decompressor) setType(big bool) {
	size := 8 << 10
	if big {
		size = 64 << 10
	}
	if d.history == nil || d.big != big {
		d.history, d.pos, d.big = make([]byte, size), 0, big
	}
}

// offset reads a copy offset, after the 11 that marks one.
func (d *Decompressor) offset(r *bitReader) (int, bool) {
	if r.left() < 3 {
		return 0, false
	}
	if d.big {
		switch {
		case r.peek(5) == 0b11111: // 6 bits: 0–63
			return int(r.read(11) & 0x3f), r.ok()
		case r.peek(5) == 0b11110: // 8 bits: 64–319
			return int(r.read(13)&0xff) + 64, r.ok()
		case r.peek(4) == 0b1110: // 11 bits: 320–2367
			return int(r.read(15)&0x7ff) + 320, r.ok()
		default: // 110 + 16 bits: 2368–65535
			return int(r.read(19)&0xffff) + 2368, r.ok()
		}
	}
	switch {
	case r.peek(4) == 0b1111: // 6 bits: 0–63
		return int(r.read(10) & 0x3f), r.ok()
	case r.peek(4) == 0b1110: // 8 bits: 64–319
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
	k := 0
	for r.read(1) == 1 {
		k++
		if k > maxOnes || !r.ok() {
			return 0, false
		}
	}
	if !r.ok() {
		return 0, false
	}
	if k == 0 {
		return 3, true
	}
	n := 1<<(k+1) + int(r.read(k+1))
	return n, r.ok()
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
	if r.nbits <= 32 && r.pos+4 <= len(r.data) {
		u := binary.BigEndian.Uint32(r.data[r.pos:])
		r.buf |= uint64(u) << uint(32-r.nbits)
		r.pos += 4
		r.nbits += 32
		return
	}
	for r.nbits <= 56 && r.pos < len(r.data) {
		r.buf |= uint64(r.data[r.pos]) << uint(56-r.nbits)
		r.pos++
		r.nbits += 8
	}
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
