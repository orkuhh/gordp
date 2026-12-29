// Package progressive decodes the graphics pipeline's RemoteFX
// Progressive codec (MS-RDPEGFX 2.2.4.2, RDPGFX_CODECID_CAPROGRESSIVE,
// carried in RDPGFX_WIRE_TO_SURFACE_PDU_2). It is a port of FreeRDP's
// libfreerdp/codec/progressive.c, which is what Windows servers are
// tested against, and reuses the RemoteFX building blocks of package
// rfx (RLGR, inverse classic DWT, YCbCr to RGB).
//
// A progressive bitmap is a list of blocks: sync, context, frame begin,
// one or more regions, frame end. A region has its clipping rects, its
// quantization values and its tiles; a tile is either complete
// (TILE_SIMPLE), the first, coarse pass of a tile (TILE_FIRST), or an
// upgrade that refines what earlier passes sent (TILE_UPGRADE). So each
// surface keeps its tiles' coefficients across messages, as FreeRDP's
// PROGRESSIVE_SURFACE_CONTEXT does.
package progressive

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orkuhh/gordp/codec/rfx"
)

// Block types (MS-RDPEGFX 2.2.4.2.1).
const (
	blockSync        uint16 = 0xCCC0
	blockFrameBegin  uint16 = 0xCCC1
	blockFrameEnd    uint16 = 0xCCC2
	blockContext     uint16 = 0xCCC3
	blockRegion      uint16 = 0xCCC4
	blockTileSimple  uint16 = 0xCCC5
	blockTileFirst   uint16 = 0xCCC6
	blockTileUpgrade uint16 = 0xCCC7
)

const (
	syncMagic        uint32 = 0xCACCACCA
	syncVersion      uint16 = 0x0100
	tileSize                = rfx.TileSize
	maxSurfaceSide          = 0xFFFF
	maxSurfacePixels uint64 = 1 << 28 // consistent with codec.planarMaxPixelCount
	maxSurfaceTiles  uint64 = 1 << 18 // guards gridW*gridH including FreeRDP's +1 edge pad
)

// Which blocks a message has had so far (FreeRDP's WBT_STATE_FLAG).
const (
	stSync = 1 << iota
	stFrameBegin
	stFrameEnd
	stContext
	stRegion
)

// Errors. Decode wraps them with details.
var (
	ErrNoSurface   = errors.New("progressive: unknown surface")
	ErrDestination = errors.New("progressive: destination too small for the surface")
	ErrTruncated   = errors.New("progressive: truncated block")
	ErrBlockType   = errors.New("progressive: unknown block type")
	ErrBlock       = errors.New("progressive: invalid block")
	ErrRegion      = errors.New("progressive: invalid region")
	ErrTileIndex   = errors.New("progressive: tile index outside the surface")
	ErrTile        = errors.New("progressive: tile not decoded")
)

// Decoder decodes the graphics pipeline's progressive bitmaps. One per
// graphics channel; it keeps each surface's tiles across messages. Not
// safe for concurrent use.
//
// It is FreeRDP's PROGRESSIVE_CONTEXT, of which a client has one for
// all surfaces (rdpCodecs.progressive), with its surface contexts keyed
// by surface ID. The WireToSurface2 codecContextId plays no part: like
// FreeRDP, the tiles belong to the surface, and a
// DeleteEncodingContext PDU needs no action (FreeRDP's
// gdi_DeleteEncodingContext does nothing).
type Decoder struct {
	surfaces map[uint16]*surface
	// ContextFlags of the last TS_RFX_PROGRESSIVE_CONTEXT seen
	// (RFX_SUBBAND_DIFFING); kept for completeness, as in FreeRDP it
	// changes nothing.
	ctxFlags uint8
	state    uint8

	// Reused across messages.
	reg     region
	blocks  []tileBlock
	jobs    []job
	clipBuf clipScratch
	scratch *scratch // per-Decoder working memory for inline and caller drains
}

// clipScratch holds reusable clipping work slices (one per worker + one on Decoder).
type clipScratch struct {
	isect []box
	out   []box
	ys    []int
	spans []box
}

// surface is PROGRESSIVE_SURFACE_CONTEXT.
type surface struct {
	width, height int
	gridW, gridH  int
	tiles         []*tile // gridW*gridH, nil until first sent
	mark          []int32 // per grid cell: its job's index + 1 while a region is decoded
}

// region is the part of a TS_RFX_PROGRESSIVE_REGION tiles need.
type region struct {
	rects []box
	quant []quant
	prog  []progQuant
	flags uint8
}

// box is a rectangle [x0,x1)×[y0,y1).
type box struct{ x0, y0, x1, y1 int }

// job is the work for one tile of a region: its blocks, in order.
type job struct {
	t          *tile
	z          int
	head, tail int32
	ok         bool // at least one block decoded and blitted to dst
	err        error
}

// NewDecoder returns a Decoder with no surfaces.
func NewDecoder() *Decoder {
	return &Decoder{surfaces: make(map[uint16]*surface)}
}

// CreateSurface makes (or remakes) a surface's tile grid; DeleteSurface
// drops it. A remade surface starts with no tiles, so upgrades of
// earlier tiles fail until their first pass is sent again.
//
// The grid is FreeRDP's: (width + 64 - width%64) / 64 columns, which
// for a width that is a multiple of 64 is one more than needed (a tile
// there is accepted and draws nothing).
func (d *Decoder) CreateSurface(id uint16, width, height int) {
	width, height = max(width, 0), max(height, 0)
	if width > maxSurfaceSide || height > maxSurfaceSide || uint64(width)*uint64(height) > maxSurfacePixels {
		delete(d.surfaces, id)
		return
	}
	gridW := (width + tileSize - width%tileSize) / tileSize
	gridH := (height + tileSize - height%tileSize) / tileSize
	n64 := uint64(gridW) * uint64(gridH)
	if n64 > maxSurfaceTiles {
		delete(d.surfaces, id)
		return
	}
	n := int(n64)
	s := &surface{
		width:  width,
		height: height,
		gridW:  gridW,
		gridH:  gridH,
		tiles:  make([]*tile, n),
		mark:   make([]int32, n),
	}
	d.surfaces[id] = s
}

// DeleteSurface drops a surface's tiles.
func (d *Decoder) DeleteSurface(id uint16) {
	delete(d.surfaces, id)
}

// Reset drops every surface (for a graphics reset or new capabilities).
func (d *Decoder) Reset() {
	clear(d.surfaces)
}

// Decode decodes one WireToSurface2 bitmapData for surface id and draws
// what it updates onto dst (the surface's pixels, RGBA, 4 bytes per
// pixel R,G,B,A with A=255, rows dstStride bytes, the surface's full
// width×height), calling updated (may be nil) with each rectangle it
// changed, in surface coordinates.
//
// As FreeRDP's progressive_decompress: a tile is drawn where it falls
// inside the union of its region's rects (and, here, inside the
// surface). Each region is drawn as soon as its tiles are decoded, so a
// malformed block after it returns an error but leaves what came
// before drawn. A tile whose first block fails to decode is not drawn;
// if an earlier block for the same tile in the region succeeded before a
// later block failed, the last successfully decoded block is drawn and
// reported to updated. The rest of the region is still decoded, and
// Decode returns ErrTile (FreeRDP skips such tiles silently).
func (d *Decoder) Decode(id uint16, data []byte, dst []byte, dstStride int, updated func(x, y, w, h int)) error {
	s := d.surfaces[id]
	if s == nil {
		return fmt.Errorf("%w %d", ErrNoSurface, id)
	}
	if s.width > 0 && s.height > 0 {
		if dstStride < s.width*4 || uint64(len(dst)) < uint64(s.height-1)*uint64(dstStride)+uint64(s.width)*4 {
			return fmt.Errorf("%w: %d bytes, stride %d, for %d×%d", ErrDestination, len(dst), dstStride, s.width, s.height)
		}
	}

	d.state = 0
	var tileErr error
	for len(data) > 0 {
		if len(data) < 6 {
			return fmt.Errorf("%w: %d bytes left", ErrTruncated, len(data))
		}
		typ := binary.LittleEndian.Uint16(data)
		n := binary.LittleEndian.Uint32(data[2:])
		if n < 6 || uint64(n) > uint64(len(data)) {
			return fmt.Errorf("%w: block 0x%04X of %d bytes, %d left", ErrTruncated, typ, n, len(data))
		}
		body := data[6:n:n]
		data = data[n:]

		var err error
		switch typ {
		case blockSync:
			err = d.sync(body)
		case blockFrameBegin:
			err = d.frameBegin(body)
		case blockFrameEnd:
			err = d.frameEnd(body)
		case blockContext:
			err = d.context(body)
		case blockRegion:
			var te error
			te, err = d.region(s, body, dst, dstStride, updated)
			if tileErr == nil {
				tileErr = te
			}
		default:
			err = fmt.Errorf("%w 0x%04X", ErrBlockType, typ)
		}
		if err != nil {
			return err
		}
	}
	return tileErr
}

// sync is progressive_wb_sync.
func (d *Decoder) sync(b []byte) error {
	if len(b) != 6 {
		return fmt.Errorf("%w: sync of %d bytes", ErrBlock, len(b)+6)
	}
	if m := binary.LittleEndian.Uint32(b); m != syncMagic {
		return fmt.Errorf("%w: sync magic 0x%08X", ErrBlock, m)
	}
	if v := binary.LittleEndian.Uint16(b[4:]); v != syncVersion {
		return fmt.Errorf("%w: sync version 0x%04X", ErrBlock, v)
	}
	d.state |= stSync
	return nil
}

// frameBegin is progressive_wb_frame_begin. Its frame index and region
// count are not needed (the spec says to ignore a wrong region count).
func (d *Decoder) frameBegin(b []byte) error {
	if len(b) != 6 {
		return fmt.Errorf("%w: frame begin of %d bytes", ErrBlock, len(b)+6)
	}
	if d.state&stFrameBegin != 0 {
		return fmt.Errorf("%w: second frame begin", ErrBlock)
	}
	if d.state&stFrameEnd != 0 {
		return fmt.Errorf("%w: frame begin after frame end", ErrBlock)
	}
	d.state |= stFrameBegin
	return nil
}

// frameEnd is progressive_wb_frame_end.
func (d *Decoder) frameEnd(b []byte) error {
	if len(b) != 0 {
		return fmt.Errorf("%w: frame end of %d bytes", ErrBlock, len(b)+6)
	}
	d.state |= stFrameEnd
	return nil
}

// context is progressive_wb_context.
func (d *Decoder) context(b []byte) error {
	if len(b) != 4 {
		return fmt.Errorf("%w: context of %d bytes", ErrBlock, len(b)+6)
	}
	// b[0] is ctxId, 0 by the spec; FreeRDP only warns otherwise.
	if ts := binary.LittleEndian.Uint16(b[1:]); ts != tileSize {
		return fmt.Errorf("%w: context tile size %d", ErrBlock, ts)
	}
	d.ctxFlags = b[3]
	d.state |= stContext
	return nil
}

// region is progressive_wb_region and progressive_process_tiles: it
// parses a region, decodes its tiles and blits them directly onto dst in
// parallel (each job owns a disjoint 64×64 surface patch), then reports
// errors and invokes updated callbacks sequentially.
func (d *Decoder) region(s *surface, b []byte, dst []byte, stride int, updated func(x, y, w, h int)) (tileErr, err error) {
	if len(b) < 12 {
		return nil, fmt.Errorf("%w: %d bytes", ErrRegion, len(b)+6)
	}
	ts := b[0]
	numRects := int(binary.LittleEndian.Uint16(b[1:]))
	numQuant := int(b[3])
	numProg := int(b[4])
	flags := b[5]
	numTiles := int(binary.LittleEndian.Uint16(b[6:]))
	tileDataSize := uint64(binary.LittleEndian.Uint32(b[8:]))
	if ts != tileSize {
		return nil, fmt.Errorf("%w: tile size %d", ErrRegion, ts)
	}
	if numRects < 1 {
		return nil, fmt.Errorf("%w: no rects", ErrRegion)
	}
	if numQuant > 7 {
		return nil, fmt.Errorf("%w: %d quant values", ErrRegion, numQuant)
	}
	b = b[12:]
	need := uint64(numRects)*8 + uint64(numQuant)*5 + uint64(numProg)*16 + tileDataSize
	if need != uint64(len(b)) {
		return nil, fmt.Errorf("%w: fields say %d bytes, block has %d", ErrRegion, need, len(b))
	}
	// A region outside a frame is skipped, as FreeRDP does.
	if d.state&stFrameBegin == 0 || d.state&stFrameEnd != 0 {
		return nil, nil
	}
	d.state |= stRegion

	r := &d.reg
	r.flags = flags
	r.rects = r.rects[:0]
	for i := 0; i < numRects; i++ {
		_ = b[7]
		x := int(binary.LittleEndian.Uint16(b[0:2]))
		y := int(binary.LittleEndian.Uint16(b[2:4]))
		w := int(binary.LittleEndian.Uint16(b[4:6]))
		h := int(binary.LittleEndian.Uint16(b[6:8]))
		r.rects = append(r.rects, box{x, y, x + w, y + h})
		b = b[8:]
	}
	r.quant = r.quant[:0]
	for i := 0; i < numQuant; i++ {
		q := readQuant(b[:5])
		for _, v := range q {
			if v < 6 {
				return nil, fmt.Errorf("%w: quant value %d below 6", ErrRegion, v)
			}
		}
		r.quant = append(r.quant, q)
		b = b[5:]
	}
	r.prog = r.prog[:0]
	for i := 0; i < numProg; i++ {
		_ = b[15]
		r.prog = append(r.prog, progQuant{
			quality: b[0],
			q:       [3]quant{readQuant(b[1:6]), readQuant(b[6:11]), readQuant(b[11:16])},
		})
		b = b[16:]
	}

	// The tiles.
	blocks := d.blocks[:0]
	for len(b) >= 6 {
		typ := binary.LittleEndian.Uint16(b)
		n := binary.LittleEndian.Uint32(b[2:])
		if n < 6 || uint64(n) > uint64(len(b)) {
			return nil, fmt.Errorf("%w: tile block of %d bytes, %d left", ErrRegion, n, len(b))
		}
		switch typ {
		case blockTileSimple, blockTileFirst, blockTileUpgrade:
		default:
			return nil, fmt.Errorf("%w 0x%04X in a region", ErrBlockType, typ)
		}
		if len(blocks) >= numTiles {
			return nil, fmt.Errorf("%w: more than its %d tiles", ErrRegion, numTiles)
		}
		blocks = append(blocks, tileBlock{})
		t := &blocks[len(blocks)-1]
		if err := parseTile(typ, b[6:n:n], t); err != nil {
			return nil, err
		}
		if int(t.xIdx) >= s.gridW || int(t.yIdx) >= s.gridH {
			return nil, fmt.Errorf("%w: tile %d,%d, grid %d×%d", ErrTileIndex, t.xIdx, t.yIdx, s.gridW, s.gridH)
		}
		t.zIdx = int(t.yIdx)*s.gridW + int(t.xIdx)
		b = b[n:]
	}
	d.blocks = blocks
	if len(b) != 0 {
		return nil, fmt.Errorf("%w: %d stray bytes after its tiles", ErrRegion, len(b))
	}
	if len(blocks) != numTiles {
		return nil, fmt.Errorf("%w: %d tiles, header says %d", ErrRegion, len(blocks), numTiles)
	}

	// One job per tile; a tile sent twice has its blocks applied in order.
	jobs := d.jobs[:0]
	for i := range blocks {
		z := blocks[i].zIdx
		if m := s.mark[z]; m != 0 {
			j := &jobs[m-1]
			blocks[j.tail].next = int32(i) // #nosec G115 -- at most 65535 tiles
			j.tail = int32(i)              // #nosec G115 -- as above
			continue
		}
		t := s.tiles[z]
		if t == nil {
			t = &tile{x: int(blocks[i].xIdx) * tileSize, y: int(blocks[i].yIdx) * tileSize}
			s.tiles[z] = t
		}
		jobs = append(jobs, job{t: t, z: z, head: int32(i), tail: int32(i)}) // #nosec G115 -- as above
		s.mark[z] = int32(len(jobs))                                         // #nosec G115 -- as above
	}
	for i := range jobs {
		s.mark[jobs[i].z] = 0
	}
	d.jobs = jobs

	d.decodeAndBlitJobs(s, jobs, blocks, r, dst, stride)

	for i := range jobs {
		j := &jobs[i]
		if j.err != nil && tileErr == nil {
			tileErr = fmt.Errorf("%w: tile %d,%d: %w", ErrTile, j.t.x/tileSize, j.t.y/tileSize, j.err)
		}
		if j.ok && updated != nil {
			d.reportUpdated(s, j.t, updated)
		}
	}
	return tileErr, nil
}

type jobRunner struct {
	surf   *surface
	jobs   []job
	blocks []tileBlock
	reg    *region
	dst    []byte
	stride int
	next   atomic.Int64
}

func (jr *jobRunner) runJob(j *job, sc *scratch) {
	defer func() {
		if r := recover(); r != nil {
			j.err = fmt.Errorf("progressive: tile decode panic: %v", r)
			j.ok = false
		}
	}()
	for i := j.head; i >= 0; i = jr.blocks[i].next {
		b := &jr.blocks[i]
		var err error
		if b.typ == blockTileUpgrade {
			err = decodeUpgrade(j.t, b, jr.reg, sc)
		} else {
			err = decodeFirst(j.t, b, jr.reg, sc)
		}
		if err != nil {
			j.err = err
			break
		}
		j.ok = true
	}
	if j.ok {
		blitTile(jr.surf, j.t, sc.rgba[:], jr.reg.rects, &sc.clip, jr.dst, jr.stride)
	}
}

// progBatch is one in-flight progressive decode batch. Batches are pooled by
// progWorkerPool; refs counts the calling goroutine plus every helper that has
// claimed the batch, so the owner cannot return or reuse the batch until all
// participants have finished touching it.
type progBatch struct {
	jr        jobRunner
	helpers   int // helpers requested by this batch, for wake accounting
	refs      atomic.Int32
	done      chan struct{}
	nextBatch *progBatch // intrusive active-batch list, guarded by pool.mu
}

func (b *progBatch) drain(sc *scratch) {
	for {
		i := int(b.jr.next.Add(1) - 1)
		if i >= len(b.jr.jobs) {
			return
		}
		b.jr.runJob(&b.jr.jobs[i], sc)
	}
}

func (b *progBatch) release() {
	if b.refs.Add(-1) == 0 {
		b.done <- struct{}{}
	}
}

// clear drops references so surface/dst slices aren't pinned across idle periods.
func (b *progBatch) clear() {
	b.jr.surf = nil
	b.jr.jobs = nil
	b.jr.blocks = nil
	b.jr.reg = nil
	b.jr.dst = nil
	b.helpers = 0
	b.nextBatch = nil
}

// progWorkerPool shares a bounded set of persistent helpers (at most
// GOMAXPROCS-1) across concurrent Decoders. The pool mutex only guards the
// active-batch list and idle-helper bookkeeping; it is never held while tiles
// are decoded, so independent Decoders decode concurrently.
type progWorkerPool struct {
	mu          sync.Mutex
	wake        []chan struct{}
	parked      []bool // helper i is blocked on its empty wake channel
	parkedCount int
	want        int // helper slots requested by active batches
	active      *progBatch
	free        []*progBatch
	hasActive   atomic.Bool
}

const (
	maxPooledProgBatches = 64
	// Small batches keep their helpers hot briefly between back-to-back
	// updates; without this, OS thread wake latency can dominate 2-3 tile
	// batches on some platforms. Large batches park helpers immediately.
	smallBatchSpinTiles = 4
	helperSpinWindow    = 100 * time.Microsecond
)

var tilePool progWorkerPool

func (p *progWorkerPool) helper(id int, wake <-chan struct{}) {
	var sc scratch
	for {
		<-wake
		deadline := time.Time{}
		for {
			var b *progBatch
			if p.hasActive.Load() && p.mu.TryLock() {
				b = p.claimLocked()
				p.mu.Unlock()
			}
			if b == nil && (deadline.IsZero() || time.Now().After(deadline)) {
				p.mu.Lock()
				b = p.claimLocked()
				if b == nil {
					if !p.parked[id] {
						p.parked[id] = true
						p.parkedCount++
					}
					p.mu.Unlock()
					break
				}
				p.mu.Unlock()
			}
			if b != nil {
				small := len(b.jr.jobs) <= smallBatchSpinTiles
				p.runOnBatch(b, &sc)
				if small {
					deadline = time.Now().Add(helperSpinWindow)
				} else {
					deadline = time.Time{}
				}
				continue
			}
			// Brief hot poll for back-to-back small updates; bounded by the
			// deadline above, after which this helper parks on its channel.
		}
	}
}

func (p *progWorkerPool) runOnBatch(b *progBatch, sc *scratch) {
	defer b.release()
	b.drain(sc)
}

// ensureHelpersLocked creates the bounded pool of up to GOMAXPROCS-1
// persistent helpers on first parallel use. Extra helpers stay parked on their
// wake channels until a caller has tiles for them.
func (p *progWorkerPool) ensureHelpersLocked() {
	maxHelpers := max(0, runtime.GOMAXPROCS(0)-1)
	for len(p.wake) < maxHelpers {
		id := len(p.wake)
		ch := make(chan struct{}, 1)
		p.wake = append(p.wake, ch)
		p.parked = append(p.parked, true)
		p.parkedCount++
		go p.helper(id, ch)
	}
}

// claimLocked returns an active batch with unclaimed jobs, taking a reference
// so the batch cannot be reused before this worker finishes. p.mu must be held.
func (p *progWorkerPool) claimLocked() *progBatch {
	for b := p.active; b != nil; b = b.nextBatch {
		if b.jr.next.Load() < int64(len(b.jr.jobs)) {
			b.refs.Add(1)
			return b
		}
	}
	return nil
}

// wakeLocked ensures at least min(want, len(wake)) helpers are awake, waking
// lowest-index parked helpers first. Busy/spinning helpers already count as
// awake and will poll the active list for new work. p.mu must be held.
func (p *progWorkerPool) wakeLocked() {
	need := min(p.want, len(p.wake))
	awake := len(p.wake) - p.parkedCount
	for i := 0; i < len(p.wake) && awake < need; i++ {
		if !p.parked[i] {
			continue
		}
		p.parked[i] = false
		p.parkedCount--
		select {
		case p.wake[i] <- struct{}{}:
		default:
		}
		awake++
	}
}

func (p *progWorkerPool) acquireLocked() *progBatch {
	if n := len(p.free); n > 0 {
		b := p.free[n-1]
		p.free[n-1] = nil
		p.free = p.free[:n-1]
		return b
	}
	return &progBatch{done: make(chan struct{}, 1)}
}

func (p *progWorkerPool) releaseBatch(b *progBatch) {
	p.mu.Lock()
	if len(p.free) < maxPooledProgBatches {
		p.free = append(p.free, b)
	}
	p.mu.Unlock()
}

func (p *progWorkerPool) unlink(b *progBatch) {
	p.mu.Lock()
	for pp := &p.active; *pp != nil; pp = &(*pp).nextBatch {
		if *pp == b {
			*pp = b.nextBatch
			break
		}
	}
	p.want = max(0, p.want-b.helpers)
	p.hasActive.Store(p.active != nil)
	p.mu.Unlock()
}

func (p *progWorkerPool) run(s *surface, jobs []job, blocks []tileBlock, r *region, dst []byte, stride int, caller *scratch, workers int) {
	helpers := min(workers-1, runtime.GOMAXPROCS(0)-1)
	if helpers < 0 {
		helpers = 0
	}

	p.mu.Lock()
	b := p.acquireLocked()
	b.jr.surf = s
	b.jr.jobs = jobs
	b.jr.blocks = blocks
	b.jr.reg = r
	b.jr.dst = dst
	b.jr.stride = stride
	b.jr.next.Store(0)
	b.helpers = helpers
	b.refs.Store(1) // the calling goroutine participates in draining
	b.nextBatch = p.active
	p.active = b
	p.hasActive.Store(true)
	p.want += helpers
	if helpers > 0 {
		p.ensureHelpersLocked()
		p.wakeLocked()
	}
	p.mu.Unlock()

	finished := false
	defer func() {
		if finished {
			return
		}
		// Unexpected panic while draining: unlink and release our reference so
		// helpers can finish and the pool stays usable; the panic propagates.
		p.unlink(b)
		b.release()
		<-b.done
		b.clear()
		p.releaseBatch(b)
	}()

	b.drain(caller)
	finished = true
	p.unlink(b)
	b.release()
	<-b.done
	b.clear()
	p.releaseBatch(b)
}

// decodeAndBlitJobs decodes each job's blocks and immediately blits the
// freshly decoded RGBA output onto its disjoint patch of dst. Single-tile
// regions run inline to avoid wakeup overhead.
func (d *Decoder) decodeAndBlitJobs(s *surface, jobs []job, blocks []tileBlock, r *region, dst []byte, stride int) {
	if len(jobs) == 0 {
		return
	}
	if d.scratch == nil {
		d.scratch = new(scratch)
	}
	workers := max(1, min(runtime.GOMAXPROCS(0), len(jobs)))
	if len(jobs) < 2 || workers == 1 {
		jr := jobRunner{
			surf:   s,
			jobs:   jobs,
			blocks: blocks,
			reg:    r,
			dst:    dst,
			stride: stride,
		}
		for i := range jobs {
			jr.runJob(&jobs[i], d.scratch)
		}
		return
	}
	tilePool.run(s, jobs, blocks, r, dst, stride, d.scratch, workers)
}

// blitTile copies the clipped parts of a freshly decoded tile's RGBA buffer
// directly into its disjoint patch of dst.
func blitTile(s *surface, t *tile, rgba []byte, rects []box, cs *clipScratch, dst []byte, stride int) {
	c := box{t.x, t.y, min(t.x+tileSize, s.width), min(t.y+tileSize, s.height)}
	if c.x0 >= c.x1 || c.y0 >= c.y1 {
		return
	}
	// Fast path: single clipping rectangle (the overwhelmingly common case).
	if len(rects) == 1 {
		r := rects[0]
		x0, y0 := max(c.x0, r.x0), max(c.y0, r.y0)
		x1, y1 := min(c.x1, r.x1), min(c.y1, r.y1)
		if x0 >= x1 || y0 >= y1 {
			return
		}
		rowBytes := (x1 - x0) * 4
		srcOff := ((y0-t.y)*tileSize + (x0 - t.x)) * 4
		dstOff := y0*stride + x0*4
		for y := y0; y < y1; y++ {
			copy(dst[dstOff:dstOff+rowBytes], rgba[srcOff:srcOff+rowBytes])
			srcOff += tileSize * 4
			dstOff += stride
		}
		return
	}
	for _, r := range cs.clip(c, rects) {
		rowBytes := (r.x1 - r.x0) * 4
		srcOff := ((r.y0-t.y)*tileSize + (r.x0 - t.x)) * 4
		dstOff := r.y0*stride + r.x0*4
		for y := r.y0; y < r.y1; y++ {
			copy(dst[dstOff:dstOff+rowBytes], rgba[srcOff:srcOff+rowBytes])
			srcOff += tileSize * 4
			dstOff += stride
		}
	}
}

// reportUpdated invokes the caller's updated callback sequentially for each
// clipped box of tile t (called only when updated != nil, after workers join).
func (d *Decoder) reportUpdated(s *surface, t *tile, updated func(x, y, w, h int)) {
	c := box{t.x, t.y, min(t.x+tileSize, s.width), min(t.y+tileSize, s.height)}
	if c.x0 >= c.x1 || c.y0 >= c.y1 {
		return
	}
	if len(d.reg.rects) == 1 {
		r := d.reg.rects[0]
		x0, y0 := max(c.x0, r.x0), max(c.y0, r.y0)
		x1, y1 := min(c.x1, r.x1), min(c.y1, r.y1)
		if x0 < x1 && y0 < y1 {
			updated(x0, y0, x1-x0, y1-y0)
		}
		return
	}
	for _, r := range d.clipBuf.clip(c, d.reg.rects) {
		updated(r.x0, r.y0, r.x1-r.x0, r.y1-r.y0)
	}
}

// clip returns c ∩ (the union of rects) as disjoint boxes: one per run
// of each horizontal band where the rects' edges cut c. The result is
// in a buffer reused by the next call.
func (cs *clipScratch) clip(c box, rects []box) []box {
	in := cs.isect[:0]
	for _, r := range rects {
		i := box{max(c.x0, r.x0), max(c.y0, r.y0), min(c.x1, r.x1), min(c.y1, r.y1)}
		if i.x0 < i.x1 && i.y0 < i.y1 {
			in = append(in, i)
		}
	}
	cs.isect = in
	if len(in) <= 1 {
		return in
	}

	ys := cs.ys[:0]
	for _, r := range in {
		ys = append(ys, r.y0, r.y1)
	}
	slices.Sort(ys)
	ys = slices.Compact(ys)
	cs.ys = ys

	out := cs.out[:0]
	for k := 0; k+1 < len(ys); k++ {
		ya, yb := ys[k], ys[k+1]
		spans := cs.spans[:0]
		for _, r := range in {
			if r.y0 <= ya && r.y1 >= yb {
				spans = append(spans, r)
			}
		}
		slices.SortFunc(spans, func(a, b box) int { return cmp.Compare(a.x0, b.x0) })
		cs.spans = spans
		for i := 0; i < len(spans); {
			x0, x1 := spans[i].x0, spans[i].x1
			i++
			for i < len(spans) && spans[i].x0 <= x1 {
				x1 = max(x1, spans[i].x1)
				i++
			}
			out = append(out, box{x0, ya, x1, yb})
		}
	}
	cs.out = out
	return out
}
