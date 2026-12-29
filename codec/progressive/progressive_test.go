package progressive

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/orkuhh/gordp/codec/rfx"
)

// surfaceBuf is a surface's pixels, filled with a marker colour.
type surfaceBuf struct {
	w, h, stride int
	pix          []byte
}

func newSurfaceBuf(w, h int) *surfaceBuf {
	s := &surfaceBuf{w: w, h: h, stride: w * 4, pix: make([]byte, w*h*4)}
	for i := 0; i < len(s.pix); i += 4 {
		copy(s.pix[i:], []byte{1, 2, 3, 4})
	}
	return s
}

func (s *surfaceBuf) at(x, y int) []byte { return s.pix[y*s.stride+x*4 : y*s.stride+x*4+4] }

// decode decodes data into s, failing the test on an error, and returns
// the updated rects.
func decode(t *testing.T, d *Decoder, id uint16, s *surfaceBuf, data []byte) []xywh {
	t.Helper()
	var up []xywh
	if err := d.Decode(id, data, s.pix, s.stride, func(x, y, w, h int) { up = append(up, xywh{x, y, w, h}) }); err != nil {
		t.Fatal(err)
	}
	return up
}

func randCoeffs(rng *rand.Rand, layout *[10]band, amp int) []int16 {
	c := make([]int16, 4096)
	for i, bd := range layout {
		a := amp * 2 // LL3
		if i < 9 {
			a = amp >> (2 - i/3) // smaller in the finer bands
		}
		for j := bd.off; j < bd.off+bd.n; j++ {
			if rng.Intn(3) == 0 {
				continue // some zeros, for the runs
			}
			c[j] = int16(rng.Intn(2*a+1) - a)
		}
	}
	return c
}

// Without RFX_DWT_REDUCE_EXTRAPOLATE a TILE_SIMPLE is a RemoteFX tile:
// RLGR1, LL3 differential, dequantization, the classic DWT and the
// colour conversion must give what package rfx (checked against the
// MS-RDPRFX sample) gives for the same tile. The quant values pair up
// HL and LH of each level, where progressive.c and rfx.c name the
// nibbles differently.
func TestSimpleMatchesRemoteFX(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	q := quant{qLL3: 6, qHL3: 7, qLH3: 7, qHH3: 8, qHL2: 7, qLH2: 7, qHH2: 8, qHL1: 8, qLH1: 8, qHH1: 9}
	var comp [3][]byte
	for c := range comp {
		comp[c] = encodeComponent(randCoeffs(rng, &bandsClassic, 40), false)
	}

	d := NewDecoder()
	d.CreateSurface(7, 128, 64)
	s := newSurfaceBuf(128, 64)
	up := decode(t, d, 7, s, message(regionBlock(regionSpec{
		rects:  []xywh{{0, 0, 128, 64}},
		quants: []quant{q},
		tiles:  [][]byte{simpleTile([3]uint8{0, 0, 0}, 1, 0, 0, comp)},
	})))
	if len(up) != 1 || up[0] != (xywh{64, 0, 64, 64}) {
		t.Fatalf("updated %v", up)
	}

	// The same tile as a RemoteFX tileset.
	rq := packQuant(q)
	rtile := cat(le16(0xCAC3), le32(19+len(comp[0])+len(comp[1])+len(comp[2])), []byte{0, 0, 0},
		le16(1), le16(0), le16(len(comp[0])), le16(len(comp[1])), le16(len(comp[2])), comp[0], comp[1], comp[2])
	tileset := cat([]byte{1, 0}, le16(0xCAC2), le16(0), le16(1<<10), []byte{1, 64}, le16(1), le32(len(rtile)), rq, rtile)
	frame, err := rfx.ParseRFXMessage(block(0xCCC7, tileset), rfx.NewContext())
	if err != nil {
		t.Fatal(err)
	}
	want := frame.Tiles[0].RGBA
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if got := s.at(64+x, y); !bytes.Equal(got, want[(y*64+x)*4:(y*64+x)*4+4]) {
				t.Fatalf("pixel %d,%d: %v, rfx %v", x, y, got, want[(y*64+x)*4:(y*64+x)*4+4])
			}
		}
	}
	if !bytes.Equal(s.at(0, 0), []byte{1, 2, 3, 4}) {
		t.Fatal("tile 0,0 drawn")
	}
}

// A smooth picture through the forward reduce-extrapolate DWT,
// quantization and RLGR1 comes back close: the band layout, the
// extrapolated edges and the level order all have to be right for it
// to (a wrong one is off by tens of levels).
func TestExtrapolateRoundTrip(t *testing.T) {
	pics := map[string]func(x, y int) float64{
		"gradient": func(x, y int) float64 { return 30 + 1.5*float64(x) + 1.4*float64(y) },
		"waves":    func(x, y int) float64 { return 128 + 60*math.Sin(float64(x)/5)*math.Cos(float64(y)/7) },
		"edge": func(x, y int) float64 {
			if x+y > 70 {
				return 200
			}
			return 50
		},
	}
	for name, f := range pics {
		t.Run(name, func(t *testing.T) {
			pix := make([]int, 4096)
			for y := 0; y < 64; y++ {
				for x := 0; x < 64; x++ {
					pix[y*64+x] = int(math.Round((f(x, y) - 128) * 32))
				}
			}
			coef := forwardDWTExtrapolate(pix)
			yq := make([]int16, 4096)
			for i, v := range coef {
				yq[i] = int16(math.Round(float64(v) / 32)) // quant 6: shift 5
			}
			zero := encodeComponent(make([]int16, 4096), true)
			comp := [3][]byte{encodeComponent(yq, true), zero, zero}

			d := NewDecoder()
			d.CreateSurface(1, 64, 64)
			s := newSurfaceBuf(64, 64)
			decode(t, d, 1, s, message(regionBlock(regionSpec{
				rects:  []xywh{{0, 0, 64, 64}},
				quants: []quant{uniformQuant(6)},
				flags:  dwtReduceExtrapolate,
				tiles:  [][]byte{simpleTile([3]uint8{0, 0, 0}, 0, 0, 0, comp)},
			})))
			worst := 0
			for y := 0; y < 64; y++ {
				for x := 0; x < 64; x++ {
					p := s.at(x, y)
					want := int(math.Round(min(255, max(0, f(x, y)))))
					for c := 0; c < 3; c++ {
						worst = max(worst, abs(int(p[c])-want))
					}
					if p[3] != 255 {
						t.Fatalf("alpha %d", p[3])
					}
				}
			}
			t.Logf("worst error %d", worst)
			const limit = 4
			if worst > limit {
				t.Fatalf("worst error %d", worst)
			}
		})
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// upgradeSequence makes random quantized coefficients for a tile and
// the streams that send them: TILE_SIMPLE all at once, and TILE_FIRST
// at coarse progressive quants then TILE_UPGRADEs down to none.
type upgradeSequence struct {
	quants []quant
	progs  []progQuant // the passes' progressive quants, coarse to fine
	simple []byte
	passes [][]byte    // first, then upgrades; the last upgrade has quality 0xFF
	parts  [][6][]byte // each pass's streams: first Y, Cb, Cr; upgrade SRL, RAW per component
	x, y   int
	flags  byte
}

func newUpgradeSequence(rng *rand.Rand, x, y int, flags byte) *upgradeSequence {
	u := &upgradeSequence{x: x, y: y, flags: flags}
	var q quant
	for i := range q {
		q[i] = uint8(6 + rng.Intn(3))
	}
	u.quants = []quant{q}

	// Progressive quants per pass, each band's not above the last's.
	nPass := 3
	var cur [3]quant
	for c := range cur {
		for i := range cur[c] {
			cur[c][i] = uint8(rng.Intn(4))
		}
	}
	for p := 0; p < nPass; p++ {
		u.progs = append(u.progs, progQuant{quality: uint8(p * 30), q: cur})
		for c := range cur {
			for i := range cur[c] {
				if cur[c][i] > 0 {
					cur[c][i] -= uint8(rng.Intn(int(cur[c][i]) + 1))
				}
			}
		}
	}

	var coders [3]progressiveCoder
	var simple, first [3][]byte
	for c := range coders {
		coders[c].target = randCoeffs(rng, &bandsExtrapolate, 120)
		simple[c] = encodeComponent(coders[c].target, true)
		first[c] = coders[c].first(u.progs[0].q[c])
	}
	qi := [3]uint8{0, 0, 0}
	u.simple = simpleTile(qi, x, y, flags, simple)
	u.passes = append(u.passes, firstTile(qi, x, y, flags, 0, first))
	u.parts = append(u.parts, [6][]byte{first[0], first[1], first[2]})
	for p := 1; p <= nPass; p++ {
		var srl, raw [3][]byte
		quality := byte(0xFF)
		pq := fullQuality.q
		if p < nPass {
			quality = byte(p)
			pq = u.progs[p].q
		}
		for c := range coders {
			srl[c], raw[c] = coders[c].upgrade(pq[c])
		}
		u.passes = append(u.passes, upgradeTile(qi, x, y, quality, srl, raw))
		u.parts = append(u.parts, [6][]byte{srl[0], raw[0], srl[1], raw[1], srl[2], raw[2]})
	}
	return u
}

// rebuild re-encodes pass p with each of its streams passed through f.
func (u *upgradeSequence) rebuild(p int, f func(i int, s []byte) []byte) []byte {
	var s [6][]byte
	for i, b := range u.parts[p] {
		s[i] = f(i, b)
	}
	qi := [3]uint8{}
	if p == 0 {
		return firstTile(qi, u.x, u.y, u.flags, 0, [3][]byte{s[0], s[1], s[2]})
	}
	quality := byte(p)
	if p == len(u.parts)-1 {
		quality = 0xFF
	}
	return upgradeTile(qi, u.x, u.y, quality, [3][]byte{s[0], s[2], s[4]}, [3][]byte{s[1], s[3], s[5]})
}

func (u *upgradeSequence) region(tiles ...[]byte) []byte {
	return regionBlock(regionSpec{
		rects:  []xywh{{0, 0, 4096, 4096}},
		quants: u.quants,
		progs:  u.progs,
		flags:  dwtReduceExtrapolate,
		tiles:  tiles,
	})
}

// TILE_FIRST and TILE_UPGRADEs down to full quality must end with the
// very coefficients and pixels TILE_SIMPLE gives: this exercises the
// SRL and RAW passes, the sign buffer, the bit positions and the
// shifts (each pass a separate message, as servers send them).
func TestUpgradesConvergeToSimple(t *testing.T) {
	for seed := int64(0); seed < 20; seed++ {
		rng := rand.New(rand.NewSource(seed))
		u := newUpgradeSequence(rng, 1, 1, 0)

		ds := NewDecoder()
		ds.CreateSurface(3, 200, 150)
		ss := newSurfaceBuf(200, 150)
		decode(t, ds, 3, ss, message(u.region(u.simple)))

		dp := NewDecoder()
		dp.CreateSurface(3, 200, 150)
		sp := newSurfaceBuf(200, 150)
		var after [][]byte
		for i, p := range u.passes {
			up := decode(t, dp, 3, sp, message(u.region(p)))
			if len(up) != 1 || up[0] != (xywh{64, 64, 64, 64}) {
				t.Fatalf("seed %d pass %d: updated %v", seed, i, up)
			}
			after = append(after, append([]byte(nil), sp.pix...))
		}
		zs := ds.surfaces[3].tiles[ds.surfaces[3].gridW+1]
		zp := dp.surfaces[3].tiles[dp.surfaces[3].gridW+1]
		if zs.current != zp.current {
			t.Fatalf("seed %d: coefficients differ", seed)
		}
		if !bytes.Equal(ss.pix, sp.pix) {
			t.Fatalf("seed %d: pixels differ", seed)
		}
		if bytes.Equal(after[0], ss.pix) {
			t.Logf("seed %d: first pass already exact", seed)
		}
		if zp.pass != uint16(len(u.passes)) {
			t.Fatalf("pass %d", zp.pass)
		}
	}
}

// All passes in one region (a tile sent several times in a region has
// its blocks applied in order) and with several tiles decoded in
// parallel.
func TestUpgradesOneMessageManyTiles(t *testing.T) {
	const gw, gh = 8, 5
	var simple, progressive [][]byte
	// The region's quant tables, and per tile its own coefficients.
	base := newUpgradeSequence(rand.New(rand.NewSource(99)), 0, 0, 0)
	for i := 0; i < gw*gh; i++ {
		x, y := i%gw, i/gw
		r := rand.New(rand.NewSource(int64(i)))
		var coders [3]progressiveCoder
		var sc, fc [3][]byte
		for c := range coders {
			coders[c].target = randCoeffs(r, &bandsExtrapolate, 100)
			sc[c] = encodeComponent(coders[c].target, true)
			fc[c] = coders[c].first(base.progs[0].q[c])
		}
		qi := [3]uint8{0, 0, 0}
		simple = append(simple, simpleTile(qi, x, y, 0, sc))
		progressive = append(progressive, firstTile(qi, x, y, 0, 0, fc))
		for p := 1; p <= len(base.progs); p++ {
			var srl, raw [3][]byte
			quality, pq := byte(0xFF), fullQuality.q
			if p < len(base.progs) {
				quality, pq = byte(p), base.progs[p].q
			}
			for c := range coders {
				srl[c], raw[c] = coders[c].upgrade(pq[c])
			}
			progressive = append(progressive, upgradeTile(qi, x, y, quality, srl, raw))
		}
	}
	w, h := gw*64-10, gh*64-20
	ds, dp := NewDecoder(), NewDecoder()
	ds.CreateSurface(0, w, h)
	dp.CreateSurface(0, w, h)
	ss, sp := newSurfaceBuf(w, h), newSurfaceBuf(w, h)
	decode(t, ds, 0, ss, message(base.region(simple...)))
	up := decode(t, dp, 0, sp, message(base.region(progressive...)))
	if len(up) != gw*gh {
		t.Fatalf("%d updates", len(up))
	}
	if !bytes.Equal(ss.pix, sp.pix) {
		t.Fatal("pixels differ")
	}
}

// The difference flag adds the tile's coefficients to its current ones.
func TestDifferenceTile(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	a := randCoeffs(rng, &bandsExtrapolate, 50)
	b := randCoeffs(rng, &bandsExtrapolate, 50)
	sum := make([]int16, 4096)
	for i := range sum {
		sum[i] = a[i] + b[i]
	}
	enc := func(c []int16) [3][]byte {
		e := encodeComponent(c, true)
		return [3][]byte{e, e, e}
	}
	reg := func(tile []byte) []byte {
		return regionBlock(regionSpec{rects: []xywh{{0, 0, 64, 64}}, quants: []quant{uniformQuant(6)}, flags: dwtReduceExtrapolate, tiles: [][]byte{tile}})
	}
	qi := [3]uint8{}
	d1 := NewDecoder()
	d1.CreateSurface(0, 64, 64)
	s1 := newSurfaceBuf(64, 64)
	decode(t, d1, 0, s1, message(reg(simpleTile(qi, 0, 0, 0, enc(a)))))
	decode(t, d1, 0, s1, message(reg(simpleTile(qi, 0, 0, tileDifference, enc(b)))))

	d2 := NewDecoder()
	d2.CreateSurface(0, 64, 64)
	s2 := newSurfaceBuf(64, 64)
	decode(t, d2, 0, s2, message(reg(simpleTile(qi, 0, 0, 0, enc(sum)))))
	if !bytes.Equal(s1.pix, s2.pix) {
		t.Fatal("difference tile differs from the sum")
	}
}

func solidTile(x, y int) []byte {
	z := encodeComponent(make([]int16, 4096), true)
	return simpleTile([3]uint8{}, x, y, 0, [3][]byte{z, z, z})
}

// Tiles are drawn only inside the region's rects and the surface, and
// the updated rects say exactly where.
func TestClipping(t *testing.T) {
	d := NewDecoder()
	d.CreateSurface(2, 100, 70) // grid 2×2
	s := newSurfaceBuf(100, 70)
	up := decode(t, d, 2, s, message(regionBlock(regionSpec{
		rects:  []xywh{{10, 5, 20, 10}, {20, 10, 30, 10}, {60, 60, 100, 100}},
		quants: []quant{uniformQuant(6)},
		flags:  dwtReduceExtrapolate,
		tiles:  [][]byte{solidTile(0, 0), solidTile(1, 1)},
	})))
	inside := func(x, y int) bool {
		in := func(r xywh) bool { return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h }
		inRects := in(xywh{10, 5, 20, 10}) || in(xywh{20, 10, 30, 10}) || in(xywh{60, 60, 100, 100})
		inTiles := (x < 64 && y < 64) || (x >= 64 && y >= 64)
		return inRects && inTiles
	}
	covered := make([]int, 100*70)
	for _, r := range up {
		for y := r.y; y < r.y+r.h; y++ {
			for x := r.x; x < r.x+r.w; x++ {
				covered[y*100+x]++
			}
		}
	}
	grey := []byte{128, 128, 128, 255}
	for y := 0; y < 70; y++ {
		for x := 0; x < 100; x++ {
			want := []byte{1, 2, 3, 4}
			n := 0
			if inside(x, y) {
				want, n = grey, 1
			}
			if !bytes.Equal(s.at(x, y), want) {
				t.Fatalf("pixel %d,%d = %v, want %v", x, y, s.at(x, y), want)
			}
			if covered[y*100+x] != n {
				t.Fatalf("pixel %d,%d in %d updated rects", x, y, covered[y*100+x])
			}
		}
	}
}

func TestErrors(t *testing.T) {
	q := []quant{uniformQuant(6)}
	reg := func(tiles ...[]byte) []byte {
		return regionBlock(regionSpec{rects: []xywh{{0, 0, 64, 64}}, quants: q, flags: dwtReduceExtrapolate, tiles: tiles})
	}
	d := NewDecoder()
	d.CreateSurface(1, 128, 64) // grid 3×2: FreeRDP's extra column and row
	s := newSurfaceBuf(128, 64)

	if err := d.Decode(9, message(reg(solidTile(0, 0))), s.pix, s.stride, nil); !errors.Is(err, ErrNoSurface) {
		t.Fatalf("unknown surface: %v", err)
	}
	if err := d.Decode(1, nil, s.pix[:100], s.stride, nil); !errors.Is(err, ErrDestination) {
		t.Fatalf("small destination: %v", err)
	}
	if err := d.Decode(1, message(reg(solidTile(3, 0))), s.pix, s.stride, nil); !errors.Is(err, ErrTileIndex) {
		t.Fatalf("tile outside: %v", err)
	}
	// The extra column is accepted and draws nothing.
	if err := d.Decode(1, message(reg(solidTile(2, 1))), s.pix, s.stride, func(x, y, w, h int) {
		t.Fatalf("drew %d,%d %dx%d", x, y, w, h)
	}); err != nil {
		t.Fatal(err)
	}
	// An upgrade of a tile never sent fails that tile only.
	z := encodeComponent(make([]int16, 4096), true)
	upg := upgradeTile([3]uint8{}, 1, 0, 0xFF, [3][]byte{z, z, z}, [3][]byte{})
	var drawn []xywh
	err := d.Decode(1, message(reg(upg, solidTile(0, 0))), s.pix, s.stride, func(x, y, w, h int) { drawn = append(drawn, xywh{x, y, w, h}) })
	if !errors.Is(err, ErrTile) || !errors.Is(err, ErrUpgrade) {
		t.Fatalf("upgrade without first: %v", err)
	}
	if len(drawn) != 1 || drawn[0] != (xywh{0, 0, 64, 64}) {
		t.Fatalf("drawn %v", drawn)
	}
	// A bad quant index.
	bad := simpleTile([3]uint8{0, 1, 0}, 0, 0, 0, [3][]byte{z, z, z})
	if err := d.Decode(1, message(reg(bad)), s.pix, s.stride, nil); !errors.Is(err, ErrQuantIndex) {
		t.Fatalf("quant index: %v", err)
	}
	// Quant values below 6.
	if err := d.Decode(1, message(regionBlock(regionSpec{rects: []xywh{{0, 0, 1, 1}}, quants: []quant{uniformQuant(5)}})), s.pix, s.stride, nil); !errors.Is(err, ErrRegion) {
		t.Fatalf("quant 5: %v", err)
	}
	// A region outside a frame is skipped.
	if err := d.Decode(1, cat(reg(solidTile(0, 0))), s.pix, s.stride, func(x, y, w, h int) {
		t.Fatal("region outside a frame drawn")
	}); err != nil {
		t.Fatal(err)
	}
	// Unknown block, bad sync, two frame begins.
	for name, data := range map[string][]byte{
		"unknown":      block(0xCCCF),
		"sync":         block(blockSync, le32(1), le16(0x100)),
		"frame begins": cat(frameBeginBlock(1, 1), frameBeginBlock(2, 1)),
		"truncated":    cat(frameBeginBlock(1, 1), regionBlock(regionSpec{rects: []xywh{{0, 0, 1, 1}}})[:6+12], le16(0)), // truncated
	} {
		if err := d.Decode(1, data, s.pix, s.stride, nil); err == nil {
			t.Fatalf("%s: no error", name)
		}
	}
	// Deleted surfaces are gone; remade ones start empty.
	d.DeleteSurface(1)
	if err := d.Decode(1, nil, s.pix, s.stride, nil); !errors.Is(err, ErrNoSurface) {
		t.Fatalf("deleted surface: %v", err)
	}
}

func TestCreateSurfaceBounds(t *testing.T) {
	d := NewDecoder()
	d.CreateSurface(5, 64, 64)
	if d.surfaces[5] == nil {
		t.Fatal("expected valid surface 5")
	}
	for _, tc := range [][2]int{
		{maxSurfaceSide + 1, 1},
		{1, maxSurfaceSide + 1},
		{maxSurfaceSide, maxSurfaceSide},
		{1 << 30, 1},
		{1, 1 << 30},
	} {
		d.CreateSurface(5, tc[0], tc[1])
		if d.surfaces[5] != nil {
			t.Fatalf("CreateSurface(%d, %d) was not rejected", tc[0], tc[1])
		}
		if err := d.Decode(5, nil, nil, 0, nil); !errors.Is(err, ErrNoSurface) {
			t.Fatalf("CreateSurface(%d, %d): Decode err = %v, want ErrNoSurface", tc[0], tc[1], err)
		}
	}
}

func TestPartialComponentFailureDoesNotCorruptTile(t *testing.T) {
	// decodeFirst failing on component 2 must leave a brand new tile at pass 0.
	q := []quant{uniformQuant(6)}
	reg := func(tiles ...[]byte) []byte {
		return regionBlock(regionSpec{rects: []xywh{{0, 0, 64, 64}}, quants: q, flags: dwtReduceExtrapolate, tiles: tiles})
	}
	z := encodeComponent(make([]int16, 4096), true)
	d := NewDecoder()
	d.CreateSurface(1, 64, 64)
	s := newSurfaceBuf(64, 64)

	badFirst := simpleTile([3]uint8{}, 0, 0, 0, [3][]byte{z, z, nil})
	if err := d.Decode(1, message(reg(badFirst)), s.pix, s.stride, nil); !errors.Is(err, ErrTile) {
		t.Fatalf("bad first: got %v, want ErrTile", err)
	}
	tl := d.surfaces[1].tiles[0]
	if tl.pass != 0 || tl.bitPos != ([3]quant{}) {
		t.Fatalf("failed decodeFirst mutated tile: pass=%d bitPos=%v", tl.pass, tl.bitPos)
	}

	// Now decode a valid first pass with all-zero coefficients (so non-LL bands
	// stay signZero and only LL3 consumes RAW), then make decodeUpgrade fail on
	// component 2 while components 0 and 1 succeed.
	pq0 := uniformQuant(2)
	pq1 := uniformQuant(1)
	progs := []progQuant{
		{quality: 0, q: [3]quant{pq0, pq0, pq0}},
		{quality: 1, q: [3]quant{pq1, pq1, pq1}},
	}
	progReg := func(tiles ...[]byte) []byte {
		return regionBlock(regionSpec{rects: []xywh{{0, 0, 64, 64}}, quants: q, progs: progs, flags: dwtReduceExtrapolate, tiles: tiles})
	}
	d = NewDecoder()
	d.CreateSurface(1, 64, 64)
	decode(t, d, 1, s, message(progReg(firstTile([3]uint8{}, 0, 0, 0, 0, [3][]byte{z, z, z}))))
	tl = d.surfaces[1].tiles[0]
	// Force component 2's first LL3 coefficient (offset 4015) to overflow int16.
	tl.current[2][4015] = 32767
	savedPass := tl.pass
	savedBitPos := tl.bitPos
	savedQuant := tl.quant
	savedProg := tl.prog
	savedSign := tl.sign
	savedCurrent := tl.current

	// Also verify a failing decodeFirst on an existing valid tile leaves it intact.
	if err := d.Decode(1, message(reg(badFirst)), s.pix, s.stride, nil); !errors.Is(err, ErrTile) {
		t.Fatalf("bad replacement first: got %v, want ErrTile", err)
	}
	if tl.pass != savedPass || tl.bitPos != savedBitPos || tl.quant != savedQuant || tl.prog != savedProg {
		t.Fatalf("failed replacement decodeFirst mutated tile metadata: pass=%d (want %d)", tl.pass, savedPass)
	}
	if tl.sign != savedSign || tl.current != savedCurrent {
		t.Fatal("failed replacement decodeFirst mutated tile sign/current arrays")
	}

	// Set a non-LL coefficient in component 0 via SRL (0x80 -> run 0, +1 -> signPos, +64),
	// keep component 1 valid, and trigger ErrCoefficient on component 2's LL3.
	srl0 := []byte{0x80}
	rawZero := make([]byte, 16)
	rawOnes := bytes.Repeat([]byte{0xFF}, 16)
	badUpg := upgradeTile([3]uint8{}, 0, 0, 1, [3][]byte{srl0, rawZero, rawZero}, [3][]byte{rawZero, rawZero, rawOnes})
	err := d.Decode(1, message(progReg(badUpg)), s.pix, s.stride, nil)
	if !errors.Is(err, ErrCoefficient) {
		t.Fatalf("expected ErrCoefficient, got %v", err)
	}
	if tl.pass != savedPass || tl.bitPos != savedBitPos || tl.quant != savedQuant || tl.prog != savedProg {
		t.Fatalf("failed decodeUpgrade mutated tile metadata: pass=%d (want %d)", tl.pass, savedPass)
	}
	if tl.sign != savedSign || tl.current != savedCurrent {
		t.Fatal("failed decodeUpgrade mutated tile sign/current arrays")
	}
}

// fuzzStreams are valid messages to cut and mutate.
func fuzzStreams() [][]byte {
	rng := rand.New(rand.NewSource(3))
	u := newUpgradeSequence(rng, 1, 0, 0)
	v := newUpgradeSequence(rng, 0, 1, tileDifference)
	var out [][]byte
	out = append(out, message(u.region(u.simple, v.simple)))
	for i := range u.passes {
		out = append(out, message(u.region(u.passes[i], v.passes[i])))
	}
	cl := regionBlock(regionSpec{rects: []xywh{{0, 0, 30, 30}, {20, 20, 100, 10}}, quants: []quant{uniformQuant(6)}, tiles: [][]byte{solidTile(0, 0), solidTile(1, 1)}})
	out = append(out, message(cl, cl))
	return out
}

func TestTruncatedNoPanic(t *testing.T) {
	// Cut streams: every prefix (the block lengths then disagree).
	streams := fuzzStreams()
	s := newSurfaceBuf(130, 130)
	for _, data := range streams {
		d := NewDecoder()
		d.CreateSurface(0, 130, 130)
		for _, prev := range streams[:2] {
			_ = d.Decode(0, prev, s.pix, s.stride, nil)
		}
		for n := 0; n < len(data); n++ {
			_ = d.Decode(0, data[:n], s.pix, s.stride, nil)
		}
	}

	// Well-formed blocks whose entropy-coded streams (RLGR, SRL, RAW)
	// are cut short: they decode as if the rest were zero bits.
	rng := rand.New(rand.NewSource(4))
	u := newUpgradeSequence(rng, 0, 0, 0)
	d := NewDecoder()
	d.CreateSurface(0, 64, 64)
	for p := range u.parts {
		for trial := 0; trial < 300; trial++ {
			tile := u.rebuild(p, func(i int, b []byte) []byte {
				if rng.Intn(2) == 0 || len(b) == 0 {
					return b
				}
				return b[:rng.Intn(len(b))]
			})
			// Bring the tile to this pass's starting point first.
			for q := 0; q < p; q++ {
				_ = d.Decode(0, message(u.region(u.passes[q])), s.pix, 64*4, nil)
			}
			_ = d.Decode(0, message(u.region(tile)), s.pix, 64*4, nil)
		}
	}
}

func TestMutatedNoPanic(t *testing.T) {
	streams := fuzzStreams()
	rng := rand.New(rand.NewSource(11))
	s := newSurfaceBuf(130, 130)
	d := NewDecoder()
	d.CreateSurface(0, 130, 130)
	for i := 0; i < 6000; i++ {
		data := append([]byte(nil), streams[rng.Intn(len(streams))]...)
		for n := 1 + rng.Intn(6); n > 0; n-- {
			p := rng.Intn(len(data))
			switch rng.Intn(4) {
			case 0:
				data[p] ^= 1 << rng.Intn(8)
			case 1:
				data[p] = byte(rng.Intn(256))
			case 2:
				data[p] = 0xFF
			default:
				data[p] = 0
			}
		}
		_ = d.Decode(0, data, s.pix, s.stride, nil)
		if i%500 == 0 {
			d.CreateSurface(0, 130, 130)
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, s := range fuzzStreams() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d := NewDecoder()
		d.CreateSurface(0, 130, 130)
		s := newSurfaceBuf(130, 130)
		_ = d.Decode(0, data, s.pix, s.stride, nil)
		_ = d.Decode(0, data, s.pix, s.stride, nil)
	})
}

type progDecodedFrame struct {
	pix   []byte
	rects []xywh
}

// Eight goroutines decode independent Decoders concurrently across 1/2/3/4/16/64
// tile workloads plus mixed per-tile failures; updated rects and every pixel in
// each updated rect must match a sequential reference.
func TestConcurrentDecodersMatchSequential(t *testing.T) {
	rng := rand.New(rand.NewSource(601))
	u := newUpgradeSequence(rng, 0, 0, 0)
	z := encodeComponent(make([]int16, 4096), true)
	badUpg := func(x, y int) []byte {
		return upgradeTile([3]uint8{}, x, y, 0xFF, [3][]byte{z, z, z}, [3][]byte{})
	}
	type workload struct {
		name        string
		data        []byte
		wantTileErr bool
	}
	workloads := []workload{
		{"first-1tile", buildBenchProgressiveGrid(u, 0, 1, 1), false},
		{"first-2tiles", buildBenchProgressiveGrid(u, 0, 2, 1), false},
		{"first-3tiles", buildBenchProgressiveGrid(u, 0, 3, 1), false},
		{"first-4tiles", buildBenchProgressiveGrid(u, 0, 2, 2), false},
		{"first-16tiles", buildBenchProgressiveGrid(u, 0, 4, 4), false},
		{"first-64tiles", buildBenchProgressiveGrid(u, 0, 8, 8), false},
		// xIdx 8 is FreeRDP's extra edge column (gridW=9 for a 512px
		// surface), so no earlier workload has ever sent a first pass for it.
		{"bad-upgrade-2tiles", message(regionBlock(regionSpec{
			rects:  []xywh{{0, 0, 4096, 4096}},
			quants: []quant{uniformQuant(6)},
			flags:  dwtReduceExtrapolate,
			tiles:  [][]byte{solidTile(0, 0), badUpg(8, 0)},
		})), true},
		{"bad-upgrade-4tiles", message(regionBlock(regionSpec{
			rects:  []xywh{{0, 0, 4096, 4096}},
			quants: []quant{uniformQuant(6)},
			flags:  dwtReduceExtrapolate,
			tiles:  [][]byte{solidTile(0, 0), solidTile(1, 0), badUpg(8, 0), solidTile(0, 1)},
		})), true},
	}

	const size = 512
	refDecoder := NewDecoder()
	refDecoder.CreateSurface(0, size, size)
	refBuf := newSurfaceBuf(size, size)
	refs := make([]progDecodedFrame, len(workloads))
	for i, wl := range workloads {
		var up []xywh
		err := refDecoder.Decode(0, wl.data, refBuf.pix, refBuf.stride, func(x, y, w, h int) {
			up = append(up, xywh{x, y, w, h})
		})
		if wl.wantTileErr {
			if !errors.Is(err, ErrTile) || !errors.Is(err, ErrUpgrade) {
				t.Fatalf("%s reference: got %v, want ErrTile wrapping ErrUpgrade", wl.name, err)
			}
		} else if err != nil {
			t.Fatalf("%s reference: %v", wl.name, err)
		}
		refs[i] = progDecodedFrame{pix: append([]byte(nil), refBuf.pix...), rects: up}
	}

	const goroutines = 8
	const rounds = 6
	start := make(chan struct{})
	errCh := make(chan error, goroutines*rounds*len(workloads))
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			d := NewDecoder()
			d.CreateSurface(0, size, size)
			s := newSurfaceBuf(size, size)
			<-start
			for r := 0; r < rounds; r++ {
				for wi, wl := range workloads {
					var up []xywh
					err := d.Decode(0, wl.data, s.pix, s.stride, func(x, y, w, h int) {
						up = append(up, xywh{x, y, w, h})
					})
					ref := refs[wi]
					if wl.wantTileErr {
						if !errors.Is(err, ErrTile) || !errors.Is(err, ErrUpgrade) {
							errCh <- fmt.Errorf("g%d r%d %s: err %v, want ErrTile wrapping ErrUpgrade", g, r, wl.name, err)
						}
					} else if err != nil {
						errCh <- fmt.Errorf("g%d r%d %s: %v", g, r, wl.name, err)
						continue
					}
					if !slices.Equal(up, ref.rects) {
						errCh <- fmt.Errorf("g%d r%d %s: updated %v, want %v", g, r, wl.name, up, ref.rects)
					}
					mismatch := false
					for _, rc := range up {
						for y := rc.y; y < rc.y+rc.h && !mismatch; y++ {
							a := s.pix[y*s.stride+rc.x*4 : y*s.stride+(rc.x+rc.w)*4]
							b := ref.pix[y*refBuf.stride+rc.x*4 : y*refBuf.stride+(rc.x+rc.w)*4]
							if !bytes.Equal(a, b) {
								mismatch = true
							}
						}
						if mismatch {
							break
						}
					}
					if mismatch {
						errCh <- fmt.Errorf("g%d r%d %s: pixel mismatch in updated rect", g, r, wl.name)
					}
				}
			}
		}(g)
	}
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

func TestWorkerPoolPanicDoesNotHang(t *testing.T) {
	msg := message(regionBlock(regionSpec{
		rects:  []xywh{{0, 0, 128, 64}},
		quants: []quant{uniformQuant(6)},
		flags:  dwtReduceExtrapolate,
		tiles:  [][]byte{solidTile(0, 0), solidTile(1, 0)},
	}))
	d := NewDecoder()
	d.CreateSurface(0, 128, 64)
	s := newSurfaceBuf(128, 64)
	if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
		t.Fatal(err)
	}
	if len(d.jobs) != 2 {
		t.Fatalf("%d jobs", len(d.jobs))
	}
	// A tiny destination makes blitTile's bounds-checked slice panic; the
	// worker must recover, record the job error, and never hang the caller.
	tiny := make([]byte, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.decodeAndBlitJobs(d.surfaces[0], d.jobs, d.blocks, &d.reg, tiny, s.stride)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("decodeAndBlitJobs hung after worker panic")
	}
	if d.jobs[0].err == nil && d.jobs[1].err == nil {
		t.Fatal("panic was not recorded as a job error")
	}
	if err := d.Decode(0, msg, s.pix, s.stride, nil); err != nil {
		t.Fatalf("decode after panic: %v", err)
	}
}

func TestNoGoroutineLeakPerDecoder(t *testing.T) {
	// Warm the pool to its full GOMAXPROCS-1 helper bound.
	rng := rand.New(rand.NewSource(611))
	u := newUpgradeSequence(rng, 0, 0, 0)
	warm := buildBenchProgressiveGrid(u, 0, 4, 4)
	d := NewDecoder()
	d.CreateSurface(0, 512, 512)
	s := newSurfaceBuf(512, 512)
	if err := d.Decode(0, warm, s.pix, s.stride, nil); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	base := runtime.NumGoroutine()

	msg := buildBenchProgressiveGrid(u, 0, 2, 2)
	for i := 0; i < 64; i++ {
		d2 := NewDecoder()
		d2.CreateSurface(0, 512, 512)
		if err := d2.Decode(0, msg, s.pix, s.stride, nil); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	if after := runtime.NumGoroutine(); after > base+2 {
		t.Fatalf("goroutines grew from %d to %d after creating 64 decoders", base, after)
	}
}

// A 1080p screen of upgrades, as a server refines a full desktop.
func BenchmarkUpgrade1080p(b *testing.B) {
	rng := rand.New(rand.NewSource(1))
	u := newUpgradeSequence(rng, 0, 0, 0)
	const gw, gh = 30, 17
	msgs := make([][]byte, len(u.passes))
	for p := range u.passes {
		var tiles [][]byte
		for y := 0; y < gh; y++ {
			for x := 0; x < gw; x++ {
				t := append([]byte(nil), u.passes[p]...)
				copy(t[9:], le16(x))
				copy(t[11:], le16(y))
				tiles = append(tiles, t)
			}
		}
		msgs[p] = message(u.region(tiles...))
	}
	d := NewDecoder()
	d.CreateSurface(0, 1920, 1080)
	s := newSurfaceBuf(1920, 1080)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, m := range msgs {
			if err := d.Decode(0, m, s.pix, s.stride, nil); err != nil {
				b.Fatal(err)
			}
		}
	}
}
