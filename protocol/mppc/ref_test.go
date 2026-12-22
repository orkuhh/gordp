package mppc

// refDecompressor is the decompressor mppc.go replaced, kept to check the
// new one against.
//
// refDecompressor holds the history packets refer back to; the server's
// compressor keeps the same. Not safe for concurrent use.
type refDecompressor struct {
	history []byte
	pos     int
	big     bool // 64 KB history
}

// Decompress returns the data of a packet with the compression flags
// given. The result is valid until the next call.
func (d *refDecompressor) Decompress(data []byte, flags byte) ([]byte, error) {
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
		clear(d.history)
	}
	if flags&Compressed == 0 {
		return data, nil
	}

	start := d.pos
	pos := start
	h := d.history
	r := refBitReader{data: data}
	// Padding to the byte is under 8 bits; anything shorter than a
	// literal is done.
	for r.left() >= 8 {
		var lit int
		switch {
		case r.peek(1) == 0: // 0 + 7 bits
			lit = int(r.read(8))
		case r.peek(2) == 0b10: // 10 + 7 bits, plus 0x80
			lit = int(r.read(9)&0x7f) | 0x80
			if !r.ok() {
				return nil, ErrCorrupt
			}
		default:
			lit = -1
		}
		if lit >= 0 {
			if pos >= len(h) {
				return nil, ErrCorrupt
			}
			h[pos] = byte(lit)
			pos++
			continue
		}

		offset, ok := d.offset(&r)
		if !ok || offset == 0 {
			return nil, ErrCorrupt
		}
		length, ok := refMatchLength(&r, d.big)
		if !ok {
			return nil, ErrCorrupt
		}
		if pos+length > len(h) {
			return nil, ErrCorrupt
		}
		// The history is a ring: once the server has gone back to its
		// front, a match may start behind it, at the end. Byte by byte: a
		// match may overlap what it writes.
		mask := len(h) - 1
		src := pos - offset
		for i := 0; i < length; i++ {
			h[pos] = h[(src+i)&mask]
			pos++
		}
	}
	d.pos = pos
	return h[start:pos], nil
}

func (d *refDecompressor) setType(big bool) {
	size := 8 << 10
	if big {
		size = 64 << 10
	}
	if d.history == nil || d.big != big {
		d.history, d.pos, d.big = make([]byte, size), 0, big
	}
}

// offset reads a copy offset, after the 11 that marks one.
func (d *refDecompressor) offset(r *refBitReader) (int, bool) {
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

// refMatchLength reads the length of a match: 0 is 3; k ones, a 0, then k+1
// bits are 2^(k+1) plus those bits.
func refMatchLength(r *refBitReader, big bool) (int, bool) {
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

// refBitReader reads bits most significant first.
type refBitReader struct {
	data []byte
	bit  int  // bits read
	bad  bool // read past the end
}

func (r *refBitReader) left() int { return len(r.data)*8 - r.bit }

func (r *refBitReader) ok() bool { return !r.bad }

// peek returns the next n bits, zeros past the end.
func (r *refBitReader) peek(n int) uint32 {
	var v uint32
	for i := 0; i < n; i++ {
		v <<= 1
		b := r.bit + i
		if b < len(r.data)*8 {
			v |= uint32(r.data[b>>3]>>(7-b&7)) & 1
		}
	}
	return v
}

// read returns the next n bits, marking the reader bad past the end.
func (r *refBitReader) read(n int) uint32 {
	if n > r.left() {
		r.bad = true
	}
	v := r.peek(n)
	r.bit += n
	return v
}
