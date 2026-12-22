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
	_ = b[4]
	for i := 0; i < 5; i++ {
		v := b[i]
		q[2*i] = v & 0x0F
		q[2*i+1] = v >> 4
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
	// ErrQuantIndex indicates a tile referenced a quantization index out of range.
	ErrQuantIndex = errors.New("progressive: tile quant index out of range")
	// ErrQuality indicates a tile referenced a progressive quality index out of range.
	ErrQuality = errors.New("progressive: tile quality index out of range")
	// ErrUpgrade indicates a tile upgrade does not refine the tile's bit positions.
	ErrUpgrade = errors.New("progressive: tile upgrade does not refine the tile")
	// ErrShift indicates a tile quantization shift is zero or exceeds 16.
	ErrShift = errors.New("progressive: quantization shift too large")
	// ErrDifferential indicates an int16 overflow during LL3 differential decoding.
	ErrDifferential = errors.New("progressive: LL3 differential overflow")
	// ErrDifferental is a misspelled alias for ErrDifferential.
	//
	// Deprecated: Use ErrDifferential.
	ErrDifferental = ErrDifferential
	// ErrCoefficient indicates an upgraded coefficient overflowed int16.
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
		if useSIMD {
			extractSignsSIMD(&buf[0], &sg[0], rfx.TilePixels)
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
			if useSIMD && len(sub) >= 16 {
				n16 := len(sub) >> 4
				shlInt16SIMD(&sub[0], n16, uint64(sh))
				i = n16 << 4
			}
			for ; i < len(sub); i++ {
				sub[i] = int16(uint16(sub[i]) << sh) // #nosec G115 -- wraps as FreeRDP's
			}
		}
		cur := s.current[c][:]
		if diff {
			copy(cur, t.current[c][:])
			if useSIMD {
				addSaturateInt16SIMD(&buf[0], &cur[0], rfx.TilePixels)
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
			return ErrDifferential
		}
		ll3[i] = int16(v) // #nosec G115 -- checked
	}
	return nil
}

// upgradeComponent applies one component's SRL and RAW streams to its
// coefficients, as progressive_rfx_upgrade_component. It always uses
// the reduce-extrapolate band layout, as FreeRDP does.
func upgradeComponent(cur []int16, sign []byte, shift, numBits *quant, srlData, rawData []byte) error {
	cur = cur[:4096]
	sign = sign[:4096]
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
	cur = cur[:n]
	sign = sign[:n]
	raw := &st.raw
	rawData := raw.data
	rBuf, rAvail, rByteI, rPos := raw.buf, raw.avail, raw.byteI, raw.pos

	if !nonLL {
		for i := range cur {
			if rAvail < numBits {
				if uint(len(rawData)) >= 8 && rByteI <= uint(len(rawData))-8 {
					rBuf |= binary.BigEndian.Uint64(rawData[rByteI:rByteI+8]) >> rAvail
					rByteI += (63 - rAvail) >> 3
					rAvail |= 56
				} else {
					rBuf, rAvail, rByteI = refillBitReaderTail(rawData, rByteI, rBuf, rAvail)
				}
			}
			in := int32(rBuf >> (64 - numBits)) // #nosec G115 -- numBits is in [1, 15]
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

	srl := &st.srl
	sData := srl.data
	sBuf, sAvail, sByteI, sPos, sEnd := srl.buf, srl.avail, srl.byteI, srl.pos, srl.end
	kp, nz, mode := st.kp, st.nz, st.mode

	for i := 0; i < n; {
		// SWAR fast-skip: when inside a zero run of >=8 and the next 8 signs are
		// all zero, skip 8 coefficients in a single 64-bit load.
		if nz >= 8 && i+8 <= n {
			if binary.LittleEndian.Uint64(sign[i:i+8]) == 0 {
				nz -= 8
				i += 8
				continue
			}
		}
		s := sign[i]
		var input int32
		if s == signZero {
			if nz > 0 {
				nz--
				i++
				continue
			}
			if !mode {
				// Inline zero-run fast path of progressive_rfx_srl_read.
				if sAvail == 0 {
					if uint(len(sData)) >= 8 && sByteI <= uint(len(sData))-8 {
						sBuf = binary.BigEndian.Uint64(sData[sByteI : sByteI+8])
						sByteI += 8
						sAvail = 64
					} else {
						sBuf, sAvail, sByteI = refillBitReaderTail(sData, sByteI, sBuf, sAvail)
					}
				}
				bit := sBuf >> 63
				sBuf <<= 1
				sAvail--
				sPos++
				k := uint(kp >> 3)
				if bit == 0 {
					// A '0': a run of 1<<k zeros.
					nz = 1<<k - 1
					kp += 4
					if kp > 80 {
						kp = 80
					}
					i++
					continue
				}
				// A '1': fewer than 1<<k zeros (k bits), then a nonzero value.
				mode = true
				if k > 0 {
					if sAvail < k {
						if uint(len(sData)) >= 8 && sByteI <= uint(len(sData))-8 {
							sBuf |= binary.BigEndian.Uint64(sData[sByteI:sByteI+8]) >> sAvail
							sByteI += (63 - sAvail) >> 3
							sAvail |= 56
						} else {
							sBuf, sAvail, sByteI = refillBitReaderTail(sData, sByteI, sBuf, sAvail)
						}
					}
					nz = int(sBuf >> (64 - k))
					sBuf <<= k
					sAvail -= k
					sPos += k
				}
				if nz > 0 {
					nz--
					i++
					continue
				}
			}
			// Cold nonzero/unary SRL coefficient decode.
			mode = false
			if kp < 6 {
				kp = 0
			} else {
				kp -= 6
			}
			var sv int16
			sv, sBuf, sAvail, sByteI, sPos = srlDecodeNonZero(sData, sBuf, sAvail, sByteI, sPos, sEnd, numBits)
			if sv > 0 {
				sign[i] = signPos
			} else {
				sign[i] = signNeg
			}
			input = int32(sv)
		} else {
			if rAvail < numBits {
				if uint(len(rawData)) >= 8 && rByteI <= uint(len(rawData))-8 {
					rBuf |= binary.BigEndian.Uint64(rawData[rByteI:rByteI+8]) >> rAvail
					rByteI += (63 - rAvail) >> 3
					rAvail |= 56
				} else {
					rBuf, rAvail, rByteI = refillBitReaderTail(rawData, rByteI, rBuf, rAvail)
				}
			}
			in := int32(rBuf >> (64 - numBits)) // #nosec G115 -- numBits is in [1, 15]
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
			srl.buf, srl.avail, srl.byteI, srl.pos = sBuf, sAvail, sByteI, sPos
			st.kp, st.nz, st.mode = kp, nz, mode
			return ErrCoefficient
		}
		cur[i] = int16(v) // #nosec G115 -- checked
		i++
	}
	raw.buf, raw.avail, raw.byteI, raw.pos = rBuf, rAvail, rByteI, rPos
	srl.buf, srl.avail, srl.byteI, srl.pos = sBuf, sAvail, sByteI, sPos
	st.kp, st.nz, st.mode = kp, nz, mode
	return nil
}

// srlDecodeNonZero decodes the sign bit and unary magnitude of a nonzero SRL
// coefficient (the cold path of progressive_rfx_srl_read) with bit-reader state
// kept in registers.
func srlDecodeNonZero(data []byte, buf uint64, avail, byteI, pos, end, numBits uint) (int16, uint64, uint, uint, uint) {
	if avail == 0 {
		if uint(len(data)) >= 8 && byteI <= uint(len(data))-8 {
			buf = binary.BigEndian.Uint64(data[byteI : byteI+8])
			byteI += 8
			avail = 64
		} else {
			buf, avail, byteI = refillBitReaderTail(data, byteI, buf, avail)
		}
	}
	sign := buf >> 63
	buf <<= 1
	avail--
	pos++
	if numBits == 1 {
		if sign != 0 {
			return -1, buf, avail, byteI, pos
		}
		return 1, buf, avail, byteI, pos
	}
	mag := uint32(1)
	limit := uint32(1)<<numBits - 1
	for mag < limit {
		if pos >= end {
			mag = limit
			break
		}
		if avail < 32 {
			if uint(len(data)) >= 8 && byteI <= uint(len(data))-8 {
				buf |= binary.BigEndian.Uint64(data[byteI:byteI+8]) >> avail
				byteI += (63 - avail) >> 3
				avail |= 56
			} else {
				buf, avail, byteI = refillBitReaderTail(data, byteI, buf, avail)
			}
		}
		// Count consecutive '0' bits in one LeadingZeros64 instruction.
		z := uint32(bits.LeadingZeros64(buf))
		maxSteps := min(limit-mag, uint32(end-pos))
		if uint(z) < avail && z < maxSteps {
			// Found terminating '1' bit after z zero bits.
			buf <<= uint(z + 1)
			avail -= uint(z + 1)
			pos += uint(z + 1)
			mag += z
			break
		}
		step := min(z, min(uint32(avail), maxSteps))
		buf <<= uint(step)
		avail -= uint(step)
		pos += uint(step)
		mag += step
	}
	if mag > 32767 {
		mag = 32767
	}
	if sign != 0 {
		return -int16(mag), buf, avail, byteI, pos // #nosec G115 -- clamped
	}
	return int16(mag), buf, avail, byteI, pos // #nosec G115 -- clamped
}

// refillBitReaderTail handles bit-buffer refills with fewer than 8 bytes remaining
// (zero-padding past the end of data). Kept out of line so hot loops stay compact.
//
//go:noinline
func refillBitReaderTail(data []byte, byteI uint, buf uint64, avail uint) (uint64, uint, uint) {
	n := uint(len(data))
	for avail <= 56 {
		var b byte
		if byteI < n {
			b = data[byteI]
		}
		byteI++
		buf |= uint64(b) << (56 - avail)
		avail += 8
	}
	return buf, avail, byteI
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
