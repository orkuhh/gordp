package progressive

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"

	"github.com/orkuhh/gordp/codec/rfx"
)

// Tile flags and region flags (MS-RDPEGFX 2.2.4.2.1.4, 2.2.4.2.1.5).
const (
	tileDifference       = 0x01 // RFX_TILE_DIFFERENCE, on a tile
	dwtReduceExtrapolate = 0x01 // RFX_DWT_REDUCE_EXTRAPOLATE, on a region
	subbandDiffing       = 0x01 // RFX_SUBBAND_DIFFING, on the context
)

// quant is an RFX_COMPONENT_CODEC_QUANT unpacked, in its wire nibble
// order. The names are FreeRDP progressive.c's (which differ from
// MS-RDPRFX's TS_RFX_CODEC_QUANT names: there HL and LH are swapped);
// what matters is which nibble shifts which coefficients, and that is
// progressive.c's: nibble 7 the first 1023 (or 1024), and so on.
type quant [10]uint8

const (
	qLL3 = iota
	qHL3
	qLH3
	qHH3
	qHL2
	qLH2
	qHH2
	qHL1
	qLH1
	qHH1
)

// readQuant reads a 5-byte RFX_COMPONENT_CODEC_QUANT, low nibble first.
func readQuant(b []byte) quant {
	var q quant
	for i := 0; i < 5; i++ {
		q[2*i] = b[i] & 0x0F
		q[2*i+1] = b[i] >> 4
	}
	return q
}

func (q quant) add(p quant) quant {
	for i := range q {
		q[i] += p[i]
	}
	return q
}

// sub returns q - p, or false when some value of p is larger.
func (q quant) sub(p quant) (quant, bool) {
	for i := range q {
		if q[i] < p[i] {
			return q, false
		}
		q[i] -= p[i]
	}
	return q, true
}

// progQuant is an RFX_PROGRESSIVE_CODEC_QUANT.
type progQuant struct {
	quality uint8
	q       [3]quant // Y, Cb, Cr
}

// fullQuality is the progressive quant of a tile whose quality is 0xFF
// (every TILE_SIMPLE): no extra quantization.
var fullQuality = progQuant{quality: 100}

// Sign encodings in tile.sign: 0 = zero, 1 = positive, 2 = negative.
// Storing 1 byte per coefficient (instead of int16) halves sign memory and
// lets upgradeBand skip 8 zero signs at once via uint64 SWAR checks.
const (
	signZero byte = 0
	signPos  byte = 1
	signNeg  byte = 2
)

// tile is one 64×64 tile of a surface and what later upgrades need:
// the dequantized coefficients (current), the signs of the coefficients
// sent so far (sign), and the bit positions reached so far.
// Decoded RGBA pixels live transiently on each worker's scratch.
type tile struct {
	x, y   int // pixel origin in the surface
	pass   uint16
	bitPos [3]quant
	quant  [3]quant
	prog   [3]quant

	sign    [3][rfx.TilePixels]byte
	current [3][rfx.TilePixels]int16
}

// tileBlock is a parsed TILE_SIMPLE, TILE_FIRST or TILE_UPGRADE.
type tileBlock struct {
	typ            uint16
	quantIdx       [3]uint8 // Y, Cb, Cr
	xIdx, yIdx     uint16
	flags, quality uint8
	data           [3][]byte // simple/first: Y, Cb, Cr; upgrade: the SRL streams
	raw            [3][]byte // upgrade: the RAW streams
	next           int32     // next block for the same tile in this region, or -1
	zIdx           int       // the tile's index in the surface's grid
}

// Tile errors.
var (
	ErrQuantIndex  = errors.New("progressive: tile quant index out of range")
	ErrQuality     = errors.New("progressive: tile quality index out of range")
	ErrUpgrade     = errors.New("progressive: tile upgrade does not refine the tile")
	ErrShift       = errors.New("progressive: quantization shift too large")
	ErrDifferental = errors.New("progressive: LL3 differential overflow")
	ErrCoefficient = errors.New("progressive: upgraded coefficient out of range")
)

// parseTile parses a tile block's body (after the 6-byte header).
// It checks that the body is exactly as long as its fields say.
func parseTile(typ uint16, body []byte, b *tileBlock) error {
	*b = tileBlock{typ: typ, next: -1}
	n := 16 // TILE_SIMPLE
	switch typ {
	case blockTileFirst:
		n = 17
	case blockTileUpgrade:
		n = 20
	}
	if len(body) < n {
		return fmt.Errorf("progressive: tile block 0x%04X: %d bytes, header needs %d", typ, len(body), n)
	}
	b.quantIdx = [3]uint8{body[0], body[1], body[2]}
	b.xIdx = binary.LittleEndian.Uint16(body[3:])
	b.yIdx = binary.LittleEndian.Uint16(body[5:])
	var lensArr [6]int
	var lens []int
	switch typ {
	case blockTileSimple, blockTileFirst:
		b.flags = body[7]
		p := 8
		if typ == blockTileFirst {
			b.quality = body[8]
			p = 9
		} else {
			b.quality = 0xFF
		}
		lensArr[0] = int(binary.LittleEndian.Uint16(body[p:]))
		lensArr[1] = int(binary.LittleEndian.Uint16(body[p+2:]))
		lensArr[2] = int(binary.LittleEndian.Uint16(body[p+4:]))
		lensArr[3] = int(binary.LittleEndian.Uint16(body[p+6:])) // tail, unused
		lens = lensArr[:4]
	default:
		b.quality = body[7]
		lensArr[0] = int(binary.LittleEndian.Uint16(body[8:]))  // Y SRL
		lensArr[1] = int(binary.LittleEndian.Uint16(body[10:])) // Y RAW
		lensArr[2] = int(binary.LittleEndian.Uint16(body[12:])) // Cb SRL
		lensArr[3] = int(binary.LittleEndian.Uint16(body[14:])) // Cb RAW
		lensArr[4] = int(binary.LittleEndian.Uint16(body[16:])) // Cr SRL
		lensArr[5] = int(binary.LittleEndian.Uint16(body[18:])) // Cr RAW
		lens = lensArr[:6]
	}
	total := n
	for _, l := range lens {
		total += l
	}
	if total != len(body) {
		return fmt.Errorf("progressive: tile block 0x%04X: fields say %d bytes, block has %d", typ, total, len(body))
	}
	p := n
	next := func(l int) []byte {
		s := body[p : p+l : p+l]
		p += l
		return s
	}
	if typ == blockTileUpgrade {
		for c := 0; c < 3; c++ {
			b.data[c] = next(lens[2*c])
			b.raw[c] = next(lens[2*c+1])
		}
	} else {
		for c := 0; c < 3; c++ {
			b.data[c] = next(lens[c])
		}
	}
	return nil
}

// quants looks up a tile's quant and progressive quant values in the
// region.
func (r *region) quants(b *tileBlock) (q [3]quant, p [3]quant, err error) {
	for c := 0; c < 3; c++ {
		if int(b.quantIdx[c]) >= len(r.quant) {
			return q, p, ErrQuantIndex
		}
		q[c] = r.quant[b.quantIdx[c]]
	}
	pq := &fullQuality
	if b.quality != 0xFF {
		if int(b.quality) >= len(r.prog) {
			return q, p, ErrQuality
		}
		pq = &r.prog[b.quality]
	}
	return q, pq.q, nil
}

// scratch is one tile decoder's reusable working memory (~84 KiB plus clipScratch).
// sign and current stage per-tile updates so a failure on component 1 or 2
// never leaves the target tile partially mutated.
type scratch struct {
	buf     [3][rfx.TilePixels]int16
	tmp     [rfx.TilePixels]int16
	sign    [3][rfx.TilePixels]byte
	current [3][rfx.TilePixels]int16
	rgba    [rfx.TileRGBASize]byte
	clip    clipScratch
}

// decodeFirst decodes a TILE_SIMPLE or TILE_FIRST into t and s.rgba, as
// progressive_decompress_tile_first.
func decodeFirst(t *tile, b *tileBlock, r *region, s *scratch) error {
	q, p, err := r.quants(b)
	if err != nil {
		return err
	}
	extrapolate := r.flags&dwtReduceExtrapolate != 0
	diff := b.flags&tileDifference != 0
	bands := &bandsClassic
	if extrapolate {
		bands = &bandsExtrapolate
	}

	// Validate quantization shifts before mutating tile state so a malformed
	// tile cannot poison t.bitPos for subsequent upgrades.
	var bitPos [3]quant
	for c := 0; c < 3; c++ {
		bitPos[c] = q[c].add(p[c])
		for _, bd := range bands {
			v := bitPos[c][bd.q]
			if v == 0 || uint(v)-1 >= 16 {
				return ErrShift
			}
		}
	}

	for c := 0; c < 3; c++ {
		shift := bitPos[c]
		buf := s.buf[c][:]
		if err := rfx.RLGRDecode(rfx.RLGR1, b.data[c], buf); err != nil {
			return err
		}
		// Record compact signs (0=zero, 1=pos, 2=neg) before LL3 differential decode.
		sg := s.sign[c][:]
		if useAVX2 {
			extractSignsAVX2(&buf[0], &sg[0], rfx.TilePixels)
		} else {
			for i, v := range buf {
				if v == 0 {
					sg[i] = signZero
				} else if v > 0 {
					sg[i] = signPos
				} else {
					sg[i] = signNeg
				}
			}
		}
		ll3 := bands[9]
		if err := differentialDecode(buf[ll3.off : ll3.off+ll3.n]); err != nil {
			return err
		}
		for _, bd := range bands {
			sh := uint(shift[bd.q]) - 1
			if sh == 0 {
				continue
			}
			sub := buf[bd.off : bd.off+bd.n]
			i := 0
			if useAVX2 && len(sub) >= 16 {
				n16 := len(sub) >> 4
				shlInt16AVX2(&sub[0], n16, uint64(sh))
				i = n16 << 4
			}
			for ; i < len(sub); i++ {
				sub[i] = int16(uint16(sub[i]) << sh) // #nosec G115 -- wraps as FreeRDP's
			}
		}
		cur := s.current[c][:]
		if diff {
			copy(cur, t.current[c][:])
			if useAVX2 {
				addSaturateInt16AVX2(&buf[0], &cur[0], rfx.TilePixels)
			} else {
				for i := range buf {
					v := clamp16(int(buf[i]) + int(cur[i]))
					buf[i], cur[i] = v, v
				}
			}
		} else {
			copy(cur, buf)
		}
		inverseDWT(buf, s.tmp[:], extrapolate)
	}
	t.pass = 1
	t.quant, t.prog, t.bitPos = q, p, bitPos
	t.sign = s.sign
	t.current = s.current
	rfx.YCbCrToRGBA(s.buf[0][:], s.buf[1][:], s.buf[2][:], s.rgba[:])
	return nil
}

// decodeUpgrade refines t with a TILE_UPGRADE into s.rgba, as
// progressive_decompress_tile_upgrade.
func decodeUpgrade(t *tile, b *tileBlock, r *region, s *scratch) error {
	q, p, err := r.quants(b)
	if err != nil {
		return err
	}
	extrapolate := r.flags&dwtReduceExtrapolate != 0

	var bitPos, numBits, shift [3]quant
	for c := 0; c < 3; c++ {
		bitPos[c] = q[c].add(p[c])
		nb, ok := t.bitPos[c].sub(bitPos[c])
		if !ok {
			return ErrUpgrade
		}
		numBits[c] = nb
		shift[c] = bitPos[c]
		for i := range shift[c] {
			if shift[c][i] == 0 || shift[c][i]-1 >= 16 {
				return ErrShift
			}
			shift[c][i]--
		}
	}
	for c := 0; c < 3; c++ {
		cur := s.current[c][:]
		sg := s.sign[c][:]
		copy(cur, t.current[c][:])
		copy(sg, t.sign[c][:])
		if err := upgradeComponent(cur, sg, &shift[c], &numBits[c], b.data[c], b.raw[c]); err != nil {
			return err
		}
		buf := s.buf[c][:]
		copy(buf, cur)
		inverseDWT(buf, s.tmp[:], extrapolate)
	}
	t.pass++
	t.bitPos, t.quant, t.prog = bitPos, q, p
	t.sign = s.sign
	t.current = s.current
	rfx.YCbCrToRGBA(s.buf[0][:], s.buf[1][:], s.buf[2][:], s.rgba[:])
	return nil
}

func inverseDWT(buf, tmp []int16, extrapolate bool) {
	if extrapolate {
		inverseDWTExtrapolate(buf, tmp)
	} else {
		rfx.InverseDWT(buf, tmp)
	}
}

// differentialDecode undoes LL3's differential coding, failing on
// overflow as FreeRDP's rfx_differential_decode.
func differentialDecode(ll3 []int16) error {
	for i := 1; i < len(ll3); i++ {
		v := int(ll3[i-1]) + int(ll3[i])
		if v < -32768 || v > 32767 {
			return ErrDifferental
		}
		ll3[i] = int16(v) // #nosec G115 -- checked
	}
	return nil
}

// upgradeComponent applies one component's SRL and RAW streams to its
// coefficients, as progressive_rfx_upgrade_component. It always uses
// the reduce-extrapolate band layout, as FreeRDP does.
func upgradeComponent(cur []int16, sign []byte, shift, numBits *quant, srlData, rawData []byte) error {
	st := upgradeState{
		srl: bitReader{data: srlData, end: uint(len(srlData)) * 8},
		raw: bitReader{data: rawData, end: uint(len(rawData)) * 8},
		kp:  8,
	}
	for i, bd := range bandsExtrapolate {
		nonLL := i < 9
		c := cur[bd.off : bd.off+bd.n]
		sg := sign[bd.off : bd.off+bd.n]
		if err := st.upgradeBand(c, sg, uint(shift[bd.q]), uint(numBits[bd.q]), nonLL); err != nil {
			return err
		}
	}
	return nil
}

// upgradeState is RFX_PROGRESSIVE_UPGRADE_STATE.
type upgradeState struct {
	srl, raw bitReader
	kp       uint32
	nz       int
	mode     bool
}

// upgradeBand is progressive_rfx_upgrade_block.
func (st *upgradeState) upgradeBand(cur []int16, sign []byte, shift, numBits uint, nonLL bool) error {
	if numBits < 1 {
		return nil
	}
	n := len(cur)
	sign = sign[:n]
	raw := &st.raw
	rawData := raw.data
	rawLen := uint(len(rawData))
	rBuf, rAvail, rByteI, rPos := raw.buf, raw.avail, raw.byteI, raw.pos

	if !nonLL {
		for i := range n {
			if rAvail < numBits {
				if rByteI+8 <= rawLen {
					rBuf |= binary.BigEndian.Uint64(rawData[rByteI:]) >> rAvail
					rByteI += (63 - rAvail) >> 3
					rAvail |= 56
				} else {
					for rAvail <= 56 {
						var b byte
						if rByteI < rawLen {
							b = rawData[rByteI]
						}
						rByteI++
						rBuf |= uint64(b) << (56 - rAvail)
						rAvail += 8
					}
				}
			}
			in := int32(int16(uint16(rBuf >> (64 - numBits)))) // #nosec G115
			rBuf <<= numBits
			rAvail -= numBits
			rPos += numBits
			v := int32(cur[i]) + (in << shift)
			if v < -32768 || v > 32767 {
				raw.buf, raw.avail, raw.byteI, raw.pos = rBuf, rAvail, rByteI, rPos
				return ErrCoefficient
			}
			cur[i] = int16(v) // #nosec G115 -- checked
		}
		raw.buf, raw.avail, raw.byteI, raw.pos = rBuf, rAvail, rByteI, rPos
		return nil
	}

	for i := 0; i < n; {
		// SWAR fast-skip: when inside a zero run of >=8 and the next 8 signs are
		// all zero, skip 8 coefficients in a single 64-bit load.
		if st.nz >= 8 && i+8 <= n && binary.LittleEndian.Uint64(sign[i:]) == 0 {
			st.nz -= 8
			i += 8
			continue
		}
		s := sign[i]
		var input int32
		if s == signZero {
			if st.nz > 0 {
				st.nz--
				i++
				continue
			}
			v := st.srlRead(numBits)
			if v == 0 {
				i++
				continue
			}
			if v > 0 {
				sign[i] = signPos
			} else {
				sign[i] = signNeg
			}
			input = int32(v)
		} else {
			if rAvail < numBits {
				if rByteI+8 <= rawLen {
					rBuf |= binary.BigEndian.Uint64(rawData[rByteI:]) >> rAvail
					rByteI += (63 - rAvail) >> 3
					rAvail |= 56
				} else {
					for rAvail <= 56 {
						var b byte
						if rByteI < rawLen {
							b = rawData[rByteI]
						}
						rByteI++
						rBuf |= uint64(b) << (56 - rAvail)
						rAvail += 8
					}
				}
			}
			in := int32(int16(uint16(rBuf >> (64 - numBits)))) // #nosec G115
			rBuf <<= numBits
			rAvail -= numBits
			rPos += numBits
			if s == signNeg {
				input = -in
			} else {
				input = in
			}
		}
		v := int32(cur[i]) + (input << shift)
		if v < -32768 || v > 32767 {
			raw.buf, raw.avail, raw.byteI, raw.pos = rBuf, rAvail, rByteI, rPos
			return ErrCoefficient
		}
		cur[i] = int16(v) // #nosec G115 -- checked
		i++
	}
	raw.buf, raw.avail, raw.byteI, raw.pos = rBuf, rAvail, rByteI, rPos
	return nil
}

// srlRead reads one coefficient of the SRL stream (a run-length
// adaptive coding of the coefficients that were zero so far), as
// progressive_rfx_srl_read.
func (st *upgradeState) srlRead(numBits uint) int16 {
	bs := &st.srl
	if st.nz > 0 {
		st.nz--
		return 0
	}
	k := uint(st.kp >> 3)
	if !st.mode {
		// Zero run coding.
		if bs.read1() == 0 {
			// A '0': a run of 1<<k zeros.
			st.nz = 1<<k - 1
			st.kp += 4
			if st.kp > 80 {
				st.kp = 80
			}
			return 0
		}
		// A '1': fewer than 1<<k zeros (k bits), then a nonzero value.
		st.nz = 0
		st.mode = true
		if k > 0 {
			st.nz = int(bs.read(k))
		}
		if st.nz > 0 {
			st.nz--
			return 0
		}
	}
	// Unary coding of the nonzero value's magnitude, after its sign.
	st.mode = false
	sign := bs.read1()
	if st.kp < 6 {
		st.kp = 0
	} else {
		st.kp -= 6
	}
	if numBits == 1 {
		if sign != 0 {
			return -1
		}
		return 1
	}
	mag := uint32(1)
	limit := uint32(1)<<numBits - 1
	for mag < limit {
		if bs.pos >= bs.end {
			mag = limit
			break
		}
		if bs.avail < 32 {
			bs.refill()
		}
		// Count consecutive '0' bits in one LeadingZeros64 instruction.
		z := uint32(bits.LeadingZeros64(bs.buf))
		maxSteps := min(limit-mag, uint32(bs.end-bs.pos))
		if uint(z) < bs.avail && z < maxSteps {
			// Found terminating '1' bit after z zero bits.
			bs.buf <<= uint(z + 1)
			bs.avail -= uint(z + 1)
			bs.pos += uint(z + 1)
			mag += z
			break
		}
		step := min(z, min(uint32(bs.avail), maxSteps))
		bs.buf <<= uint(step)
		bs.avail -= uint(step)
		bs.pos += uint(step)
		mag += step
	}
	if mag > 32767 {
		mag = 32767
	}
	if sign != 0 {
		return -int16(mag) // #nosec G115 -- clamped
	}
	return int16(mag) // #nosec G115 -- clamped
}

// bitReader reads bits MSB first, as winpr's wBitStream: bits past the
// end read as zero and the position keeps counting.
type bitReader struct {
	data  []byte
	pos   uint   // total bits consumed (tracks bs.end boundary)
	end   uint   // len(data)*8
	byteI uint   // next unread byte index in data
	buf   uint64 // MSB-aligned bit buffer
	avail uint   // valid bits in buf
}

// refill tops up buf with at least 56 valid bits when 8 bytes remain (zero-padded past end).
func (r *bitReader) refill() {
	if r.byteI+8 <= uint(len(r.data)) {
		r.buf |= binary.BigEndian.Uint64(r.data[r.byteI:]) >> r.avail
		r.byteI += (63 - r.avail) >> 3
		r.avail |= 56
		return
	}
	for r.avail <= 56 {
		var b byte
		if r.byteI < uint(len(r.data)) {
			b = r.data[r.byteI]
		}
		r.byteI++
		r.buf |= uint64(b) << (56 - r.avail)
		r.avail += 8
	}
}

// read1 returns the next bit.
func (r *bitReader) read1() uint32 {
	if r.avail == 0 {
		r.refill()
	}
	out := uint32(r.buf >> 63)
	r.buf <<= 1
	r.avail--
	r.pos++
	return out
}

// read returns the next n bits (n <= 32).
func (r *bitReader) read(n uint) uint32 {
	if n == 0 {
		return 0
	}
	if r.avail < n {
		r.refill()
	}
	out := uint32(r.buf >> (64 - n))
	r.buf <<= n
	r.avail -= n
	r.pos += n
	return out
}
