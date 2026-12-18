package zgfx

import "encoding/binary"

// refDecompressor is the decompressor zgfx.go replaced, kept to check
// the new one against. It holds the history segments refer back to; not
// safe for concurrent use.
type refDecompressor struct {
	history []byte
	pos     int
}

// newRefDecompressor returns a decompressor with an empty history.
func newRefDecompressor() *refDecompressor {
	return &refDecompressor{history: make([]byte, historySize)}
}

// Decompress returns the data of an RDP_SEGMENTED_DATA.
func (z *refDecompressor) Decompress(data []byte) ([]byte, error) {
	if len(data) < 1 {
		return nil, ErrCorrupt
	}
	switch data[0] {
	case segmentedSingle:
		return z.segment(nil, data[1:])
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
		out := make([]byte, 0, min(int(size), 1<<20))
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
			if out, err = z.segment(out, rest[4:4+n]); err != nil {
				return nil, err
			}
			if uint64(len(out)) > size {
				return nil, ErrCorrupt
			}
			rest = rest[4+n:]
		}
		if uint64(len(out)) != size {
			return nil, ErrCorrupt
		}
		return out, nil
	}
	return nil, ErrCorrupt
}

// segment appends what an RDP8_BULK_ENCODED_DATA decodes to to out.
func (z *refDecompressor) segment(out, seg []byte) ([]byte, error) {
	if len(seg) < 1 {
		return nil, ErrCorrupt
	}
	flags, body := seg[0], seg[1:]
	if flags&packetCompressed == 0 {
		if len(body) > maxSegment {
			return nil, ErrCorrupt
		}
		z.write(body)
		return append(out, body...), nil
	}
	// The last byte is how many refBits of the one before are padding.
	if len(body) < 1 {
		return nil, ErrCorrupt
	}
	pad := int(body[len(body)-1])
	body = body[:len(body)-1]
	if pad > 7 || (len(body) == 0 && pad > 0) {
		return nil, ErrCorrupt
	}
	r := refBits{data: body, left: len(body)*8 - pad, ok: true}
	start := len(out)
	for r.left > 0 {
		t, ok := r.token()
		if !ok {
			return nil, ErrCorrupt
		}
		if !t.match {
			c := byte(t.valueBase)
			if t.valueBits > 0 {
				c = byte(t.valueBase + r.read(t.valueBits))
			}
			if len(out)-start >= maxSegment {
				return nil, ErrCorrupt
			}
			out = append(out, c)
			z.put(c)
			continue
		}
		distance := int(t.valueBase + r.read(t.valueBits))
		if distance == 0 {
			// Unencoded: a count, then that many bytes from the next
			// whole byte on.
			n := int(r.read(15))
			raw, ok := r.bytes(n)
			if !ok || len(out)-start+n > maxSegment {
				return nil, ErrCorrupt
			}
			out = append(out, raw...)
			z.write(raw)
			continue
		}
		if distance > len(z.history) {
			return nil, ErrCorrupt
		}
		// The length: 0 is 3; otherwise 4, doubling for each further 1,
		// plus as many refBits as the 1s and two more.
		n := 3
		if r.read(1) == 1 {
			n = 4
			extra := 2
			for r.read(1) == 1 {
				n *= 2
				extra++
				if extra > 16 {
					return nil, ErrCorrupt
				}
			}
			n += int(r.read(extra))
		}
		if !r.ok || len(out)-start+n > maxSegment {
			return nil, ErrCorrupt
		}
		out = z.copyMatch(out, distance, n)
	}
	if !r.ok {
		return nil, ErrCorrupt
	}
	return out, nil
}

// copyMatch appends n bytes from distance back in the history, which
// repeats when the match is longer than the distance.
func (z *refDecompressor) copyMatch(out []byte, distance, n int) []byte {
	src := z.pos - distance
	if src < 0 {
		src += len(z.history)
	}
	for range n {
		c := z.history[src]
		if src++; src == len(z.history) {
			src = 0
		}
		out = append(out, c)
		z.put(c)
	}
	return out
}

func (z *refDecompressor) put(c byte) {
	z.history[z.pos] = c
	if z.pos++; z.pos == len(z.history) {
		z.pos = 0
	}
}

func (z *refDecompressor) write(p []byte) {
	if len(p) >= len(z.history) {
		p = p[len(p)-len(z.history):]
	}
	for len(p) > 0 {
		n := copy(z.history[z.pos:], p)
		p = p[n:]
		if z.pos += n; z.pos == len(z.history) {
			z.pos = 0
		}
	}
}

// refBits reads a segment's refBits, most significant first, up to its padding.
type refBits struct {
	data []byte
	bit  int  // refBits read
	left int  // refBits left before the padding
	ok   bool // not read past the end
}

func (r *refBits) read(n int) uint32 {
	if n > r.left {
		r.left, r.ok = 0, false
		return 0
	}
	var v uint32
	for range n {
		v = v<<1 | uint32(r.data[r.bit>>3]>>(7-r.bit&7))&1
		r.bit++
	}
	r.left -= n
	return v
}

// token reads the next token's prefix.
func (r *refBits) token() (token, bool) {
	var code uint32
	have := 0
	for _, t := range tokens {
		for have < t.prefixLen {
			if r.left == 0 {
				return token{}, false
			}
			code = code<<1 | r.read(1)
			have++
		}
		if code == t.prefixCode {
			return t, true
		}
	}
	return token{}, false
}

// bytes skips to the next whole byte and returns the n after it.
func (r *refBits) bytes(n int) ([]byte, bool) {
	if skip := (8 - r.bit&7) & 7; skip > 0 {
		r.bit += skip
		r.left -= skip
	}
	if r.left < 8*n || r.left < 0 {
		r.ok = false
		return nil, false
	}
	b := r.data[r.bit>>3 : r.bit>>3+n]
	r.bit += 8 * n
	r.left -= 8 * n
	return b, true
}
