package progressive

// Test-side encoders: progressive streams, RLGR1, the SRL/RAW upgrade
// passes and the forward reduce-extrapolate DWT. There are no public
// progressive test vectors (FreeRDP's TestFreeRDPCodecProgressive uses
// Microsoft samples available under NDA only), so the tests encode
// with these and check what the decoder must agree with.

import (
	"encoding/binary"
)

func le16(v int) []byte { return binary.LittleEndian.AppendUint16(nil, uint16(v)) }
func le32(v int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(v)) }

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// block wraps a body in a block header.
func block(typ uint16, body ...[]byte) []byte {
	b := cat(body...)
	return cat(le16(int(typ)), le32(6+len(b)), b)
}

func syncBlock() []byte { return block(blockSync, le32(int(syncMagic)), le16(int(syncVersion))) }
func contextBlock(flags byte) []byte {
	return block(blockContext, []byte{0}, le16(64), []byte{flags})
}
func frameBeginBlock(idx, regions int) []byte {
	return block(blockFrameBegin, le32(idx), le16(regions))
}
func frameEndBlock() []byte { return block(blockFrameEnd) }

func packQuant(q quant) []byte {
	b := make([]byte, 5)
	for i := 0; i < 5; i++ {
		b[i] = q[2*i]&0x0F | q[2*i+1]<<4
	}
	return b
}

func uniformQuant(v uint8) quant {
	var q quant
	for i := range q {
		q[i] = v
	}
	return q
}

type xywh struct{ x, y, w, h int }

type regionSpec struct {
	rects  []xywh
	quants []quant
	progs  []progQuant
	flags  byte
	tiles  [][]byte
}

func regionBlock(r regionSpec) []byte {
	var rects, quants, progs, tiles []byte
	for _, rc := range r.rects {
		rects = cat(rects, le16(rc.x), le16(rc.y), le16(rc.w), le16(rc.h))
	}
	for _, q := range r.quants {
		quants = cat(quants, packQuant(q))
	}
	for _, p := range r.progs {
		progs = cat(progs, []byte{p.quality}, packQuant(p.q[0]), packQuant(p.q[1]), packQuant(p.q[2]))
	}
	for _, t := range r.tiles {
		tiles = cat(tiles, t)
	}
	return block(blockRegion,
		[]byte{64}, le16(len(r.rects)), []byte{byte(len(r.quants)), byte(len(r.progs)), r.flags},
		le16(len(r.tiles)), le32(len(tiles)), rects, quants, progs, tiles)
}

// subbandDiffing is RFX_SUBBAND_DIFFING, sent in TS_RFX_PROGRESSIVE_CONTEXT.
const subbandDiffing = 0x01

// message is a whole bitmapData: sync, context, frame, regions.
func message(regions ...[]byte) []byte {
	return cat(syncBlock(), contextBlock(subbandDiffing), frameBeginBlock(1, len(regions)), cat(regions...), frameEndBlock())
}

func simpleTile(qi [3]uint8, x, y int, flags byte, comp [3][]byte) []byte {
	return block(blockTileSimple, qi[:], le16(x), le16(y), []byte{flags},
		le16(len(comp[0])), le16(len(comp[1])), le16(len(comp[2])), le16(0), comp[0], comp[1], comp[2])
}

func firstTile(qi [3]uint8, x, y int, flags, quality byte, comp [3][]byte) []byte {
	return block(blockTileFirst, qi[:], le16(x), le16(y), []byte{flags, quality},
		le16(len(comp[0])), le16(len(comp[1])), le16(len(comp[2])), le16(0), comp[0], comp[1], comp[2])
}

func upgradeTile(qi [3]uint8, x, y int, quality byte, srl, raw [3][]byte) []byte {
	return block(blockTileUpgrade, qi[:], le16(x), le16(y), []byte{quality},
		le16(len(srl[0])), le16(len(raw[0])), le16(len(srl[1])), le16(len(raw[1])),
		le16(len(srl[2])), le16(len(raw[2])),
		srl[0], raw[0], srl[1], raw[1], srl[2], raw[2])
}

// bitWriter writes bits MSB first.
type bitWriter struct {
	out  []byte
	acc  byte
	nacc uint
}

func (w *bitWriter) put(n uint, v uint32) {
	for ; n > 0; n-- {
		w.acc = w.acc<<1 | byte(v>>(n-1)&1)
		w.nacc++
		if w.nacc == 8 {
			w.out = append(w.out, w.acc)
			w.acc, w.nacc = 0, 0
		}
	}
}

func (w *bitWriter) bytes() []byte {
	out := w.out
	if w.nacc > 0 {
		out = append(out, w.acc<<(8-w.nacc))
	}
	return out
}

// rlgr1Encode is FreeRDP's rfx_rlgr_encode in RLGR1 mode (as package
// rfx's test copy of it).
func rlgr1Encode(data []int16) []byte {
	const (
		kpMax = 80
		lsGR  = 3
		upGR  = 4
		dnGR  = 6
		uqGR  = 3
		dqGR  = 3
	)
	var w bitWriter
	putBit := func(count uint32, bit uint32) {
		for ; count > 0; count-- {
			w.put(1, bit)
		}
	}
	update := func(p *uint32, d int) uint32 {
		v := int(*p) + d
		v = max(0, min(v, kpMax))
		*p = uint32(v)
		return *p >> lsGR
	}
	codeGR := func(krp *uint32, val uint32) {
		kr := *krp >> lsGR
		vk := val >> kr
		putBit(vk, 1)
		putBit(1, 0)
		if kr > 0 {
			w.put(uint(kr), val&(1<<kr-1))
		}
		if vk == 0 {
			update(krp, -2)
		} else if vk > 1 {
			update(krp, int(vk))
		}
	}
	twoMS := func(v int16) uint32 {
		if v >= 0 {
			return 2 * uint32(v)
		}
		return uint32(-2*int32(v) - 1)
	}
	k, kp, krp := uint32(1), uint32(8), uint32(8)
	i := 0
	next := func() int16 {
		if i < len(data) {
			i++
			return data[i-1]
		}
		return 0
	}
	for i < len(data) {
		if k != 0 {
			zeros := uint32(0)
			in := next()
			for in == 0 && i < len(data) {
				zeros++
				in = next()
			}
			if in == 0 && i == len(data) {
				zeros++
			}
			for runmax := uint32(1) << k; zeros >= runmax; runmax = 1 << k {
				putBit(1, 0)
				zeros -= runmax
				k = update(&kp, upGR)
			}
			putBit(1, 1)
			w.put(uint(k), zeros)
			mag := uint32(in)
			sign := uint32(0)
			if in < 0 {
				mag, sign = uint32(-int32(in)), 1
			}
			putBit(1, sign)
			if mag > 0 {
				mag--
			}
			codeGR(&krp, mag)
			k = update(&kp, -dnGR)
		} else {
			v := twoMS(next())
			codeGR(&krp, v)
			if v != 0 {
				k = update(&kp, -dqGR)
			} else {
				k = update(&kp, uqGR)
			}
		}
	}
	return w.bytes()
}

// encodeComponent RLGR1-encodes quantized coefficients, LL3
// differentially, as a first pass sends them.
func encodeComponent(c []int16, extrapolate bool) []byte {
	ll3 := bandsClassic[9]
	if extrapolate {
		ll3 = bandsExtrapolate[9]
	}
	d := append([]int16(nil), c...)
	for i := ll3.off + ll3.n - 1; i > ll3.off; i-- {
		d[i] -= d[i-1]
	}
	return rlgr1Encode(d)
}

// progressiveCoder makes the passes of one component of one tile:
// target holds its quantized coefficients (extrapolate layout) and
// sent what the passes so far have sent of each (the decoder's sign
// buffer), prev the progressive quant of the last pass.
type progressiveCoder struct {
	target, sent []int16
	prev         quant
}

func truncShift(v int16, p uint8) int16 {
	if v < 0 {
		return -((-v) >> p)
	}
	return v >> p
}

// first returns the first pass at progressive quant p.
func (e *progressiveCoder) first(p quant) []byte {
	e.sent = make([]int16, len(e.target))
	for i, bd := range bandsExtrapolate {
		for j := bd.off; j < bd.off+bd.n; j++ {
			if i == 9 {
				e.sent[j] = e.target[j] >> p[bd.q] // LL3: floor
			} else {
				e.sent[j] = truncShift(e.target[j], p[bd.q])
			}
		}
	}
	e.prev = p
	return encodeComponent(e.sent, true)
}

// upgrade returns the SRL and RAW streams of an upgrade to p.
func (e *progressiveCoder) upgrade(p quant) (srl, raw []byte) {
	type item struct {
		v  int16
		nb uint
	}
	var items []item
	var rw bitWriter
	for i, bd := range bandsExtrapolate {
		nb := uint(e.prev[bd.q] - p[bd.q])
		if nb == 0 {
			continue
		}
		mask := uint32(1)<<nb - 1
		for j := bd.off; j < bd.off+bd.n; j++ {
			t := e.target[j]
			if i == 9 {
				rw.put(nb, uint32(int32(t>>p[bd.q]))&mask)
				continue
			}
			if e.sent[j] != 0 {
				m := t
				if m < 0 {
					m = -m
				}
				rw.put(nb, uint32(m>>p[bd.q])&mask)
				continue
			}
			v := truncShift(t, p[bd.q])
			items = append(items, item{v, nb})
			e.sent[j] = v
		}
	}
	e.prev = p

	var sw bitWriter
	kp := uint32(8)
	for i := 0; i < len(items); {
		k := kp / 8
		r := 0
		for i+r < len(items) && items[i+r].v == 0 {
			r++
		}
		if r >= 1<<k {
			sw.put(1, 0)
			i += 1 << k
			kp = min(kp+4, 80)
			continue
		}
		sw.put(1, 1)
		sw.put(uint(k), uint32(r))
		i += r
		if i == len(items) {
			break
		}
		it := items[i]
		mag := int(it.v)
		if mag < 0 {
			sw.put(1, 1)
			mag = -mag
		} else {
			sw.put(1, 0)
		}
		if kp < 6 {
			kp = 0
		} else {
			kp -= 6
		}
		if it.nb > 1 {
			limit := 1<<it.nb - 1
			for m := 1; m < mag; m++ {
				sw.put(1, 0)
			}
			if mag < limit {
				sw.put(1, 1)
			}
		}
		i++
	}
	return sw.bytes(), rw.bytes()
}

// forwardLine is the inverse of idwtLine's lifting (up to the rounding
// of the high-pass halving): nL+nH samples into nL low and nH high.
func forwardLine(x []int, nL, nH int) (low, high []int) {
	low, high = make([]int, nL), make([]int, nH)
	for j := 0; j < nH; j++ {
		high[j] = (x[2*j+1] - (x[2*j]+x[2*j+2])/2) / 2
	}
	low[0] = x[0] + high[0]
	for j := 1; j < nH; j++ {
		low[j] = x[2*j] + (high[j-1]+high[j])/2
	}
	if nL == nH+1 {
		low[nH] = x[2*nH] + high[nH-1]
	} else {
		low[nH] = x[2*nH] + high[nH-1]/2
		low[nH+1] = 2*x[2*nH+1] - x[2*nH]
	}
	return low, high
}

// forwardDWTExtrapolate transforms a 64×64 picture into the
// reduce-extrapolate band layout (unquantized).
func forwardDWTExtrapolate(pix []int) []int {
	out := make([]int, 4096)
	cur := append([]int(nil), pix...)
	n := 64
	offs := [3]int{0, 3007, 3807}
	for level := uint(1); level <= 3; level++ {
		nL := (64 >> level) + 1
		nH := 31
		if level != 1 {
			nH = (64 + (1 << (level - 1))) >> level
		}
		// Vertical: columns into L rows (nL) and H rows (nH).
		lRows := make([]int, nL*n)
		hRows := make([]int, nH*n)
		col := make([]int, n)
		for x := 0; x < n; x++ {
			for y := 0; y < n; y++ {
				col[y] = cur[y*n+x]
			}
			lo, hi := forwardLine(col, nL, nH)
			for y := range lo {
				lRows[y*n+x] = lo[y]
			}
			for y := range hi {
				hRows[y*n+x] = hi[y]
			}
		}
		off := offs[level-1]
		hl := out[off:]
		lh := out[off+nH*nL:]
		hh := out[off+2*nH*nL:]
		ll := make([]int, nL*nL)
		for y := 0; y < nL; y++ {
			lo, hi := forwardLine(lRows[y*n:(y+1)*n], nL, nH)
			copy(ll[y*nL:], lo)
			copy(hl[y*nH:], hi)
		}
		for y := 0; y < nH; y++ {
			lo, hi := forwardLine(hRows[y*n:(y+1)*n], nL, nH)
			copy(lh[y*nL:], lo)
			copy(hh[y*nH:], hi)
		}
		if level == 3 {
			copy(out[off+2*nH*nL+nH*nH:], ll)
		}
		cur, n = ll, nL
	}
	return out
}
