package rfx

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// scratch is one decoder's working memory: three components and the
// DWT's temporary buffer.
type scratch struct {
	comp [3][TilePixels]int16
	tmp  [TilePixels]int16
}

// decodeTile decodes one tile as FreeRDP's rfx_decode_rgb: for each
// component RLGR, LL3 differential, dequantization and inverse DWT, then
// YCbCr to RGB.
func decodeTile(j *tileJob, s *scratch, rgba []byte) error {
	for c, data := range [3][]byte{j.y, j.cb, j.cr} {
		buf := s.comp[c][:]
		if err := rlgrDecode(j.mode, data, buf); err != nil {
			return err
		}
		differentialDecode(buf[offsetLL3:])
		if err := dequantize(buf, &j.q[c]); err != nil {
			return err
		}
		inverseDWT(buf, s.tmp[:])
	}
	yCbCrToRGBA(s.comp[0][:], s.comp[1][:], s.comp[2][:], rgba)
	return nil
}

// tileBatch is one in-flight multi-tile decode. Batches are pooled by
// rfxWorkerPool; refs counts the calling goroutine plus every helper that has
// claimed the batch, so the owner cannot return or reuse the batch until all
// participants have finished touching it.
type tileBatch struct {
	jobs    []tileJob
	tiles   []*Tile
	next    atomic.Int64
	failed  atomic.Bool
	errMu   sync.Mutex
	failure error

	helpers   int // helpers requested by this batch, for wake accounting
	refs      atomic.Int32
	done      chan struct{}
	nextBatch *tileBatch // intrusive active-batch list, guarded by pool.mu
}

func (b *tileBatch) setFailure(err error) {
	if b.failed.CompareAndSwap(false, true) {
		b.errMu.Lock()
		b.failure = err
		b.errMu.Unlock()
	}
}

func (b *tileBatch) getFailure() error {
	b.errMu.Lock()
	err := b.failure
	b.errMu.Unlock()
	return err
}

func (b *tileBatch) clear() {
	b.jobs = nil
	b.tiles = nil
	b.errMu.Lock()
	b.failure = nil
	b.errMu.Unlock()
	b.helpers = 0
	b.nextBatch = nil
}

func (b *tileBatch) drain(s *scratch) {
	// Convert a panic in any worker (including this one) into the batch
	// failure so the owner can never wait forever on a dead participant.
	defer func() {
		if r := recover(); r != nil {
			b.setFailure(fmt.Errorf("rfx: tile decode panic: %v", r))
		}
	}()
	for !b.failed.Load() {
		i := int(b.next.Add(1) - 1)
		if i >= len(b.jobs) {
			return
		}
		if err := decodeTile(&b.jobs[i], s, b.tiles[i].RGBA); err != nil {
			b.setFailure(err)
			return
		}
	}
}

func (b *tileBatch) release() {
	if b.refs.Add(-1) == 0 {
		b.done <- struct{}{}
	}
}

// rfxWorkerPool shares a bounded set of persistent helpers (at most
// GOMAXPROCS-1) across concurrent decoders. The pool mutex only guards the
// active-batch list and idle-helper bookkeeping; it is never held while tiles
// are decoded, so independent Contexts decode concurrently.
type rfxWorkerPool struct {
	mu          sync.Mutex
	wake        []chan struct{}
	parked      []bool // helper i is blocked on its empty wake channel
	parkedCount int
	want        int // helper slots requested by active batches
	active      *tileBatch
	free        []*tileBatch
	hasActive   atomic.Bool
}

const (
	maxPooledBatches = 64
	// Small batches keep their helpers hot briefly between back-to-back
	// updates; without this, OS thread wake latency can dominate 2-3 tile
	// batches on some platforms. Large batches park helpers immediately.
	smallBatchSpinTiles = 4
	helperSpinWindow    = 100 * time.Microsecond
)

var tilePool rfxWorkerPool

func (p *rfxWorkerPool) helper(id int, wake <-chan struct{}) {
	var s scratch
	for {
		<-wake
		deadline := time.Time{}
		for {
			var b *tileBatch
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
				small := len(b.jobs) <= smallBatchSpinTiles
				p.runOnBatch(b, &s)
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

func (p *rfxWorkerPool) runOnBatch(b *tileBatch, s *scratch) {
	defer b.release()
	b.drain(s)
}

// ensureHelpersLocked creates the bounded pool of up to GOMAXPROCS-1
// persistent helpers on first parallel use. Extra helpers stay parked on their
// wake channels until a caller has tiles for them.
func (p *rfxWorkerPool) ensureHelpersLocked() {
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
func (p *rfxWorkerPool) claimLocked() *tileBatch {
	for b := p.active; b != nil; b = b.nextBatch {
		if b.failed.Load() {
			continue
		}
		if b.next.Load() < int64(len(b.jobs)) {
			b.refs.Add(1)
			return b
		}
	}
	return nil
}

// wakeLocked ensures at least min(want, len(wake)) helpers are awake, waking
// lowest-index parked helpers first. Busy/spinning helpers already count as
// awake and will poll the active list for new work. p.mu must be held.
func (p *rfxWorkerPool) wakeLocked() {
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

func (p *rfxWorkerPool) acquireLocked() *tileBatch {
	if n := len(p.free); n > 0 {
		b := p.free[n-1]
		p.free[n-1] = nil
		p.free = p.free[:n-1]
		return b
	}
	return &tileBatch{done: make(chan struct{}, 1)}
}

func (p *rfxWorkerPool) releaseBatch(b *tileBatch) {
	p.mu.Lock()
	if len(p.free) < maxPooledBatches {
		p.free = append(p.free, b)
	}
	p.mu.Unlock()
}

func (p *rfxWorkerPool) unlink(b *tileBatch) {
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

func (p *rfxWorkerPool) run(jobs []tileJob, tiles []*Tile, caller *scratch, workers int) error {
	helpers := min(workers-1, runtime.GOMAXPROCS(0)-1)
	if helpers < 0 {
		helpers = 0
	}

	p.mu.Lock()
	b := p.acquireLocked()
	b.jobs = jobs
	b.tiles = tiles
	b.next.Store(0)
	b.failed.Store(false)
	b.errMu.Lock()
	b.failure = nil
	b.errMu.Unlock()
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
	err := b.getFailure()
	b.clear()
	p.releaseBatch(b)
	return err
}

// rfxParallelMinBytes keeps ultra-tiny 2-3 tile updates inline (no helper
// wakeup latency) while dense dirty rectangles decode in parallel.
const rfxParallelMinBytes = 512

func tilePayloadBytes(jobs []tileJob) int {
	n := 0
	for i := range jobs {
		n += len(jobs[i].y) + len(jobs[i].cb) + len(jobs[i].cr)
	}
	return n
}

// decodeTiles decodes jobs across CPUs when there are at least 2 tiles and
// enough compressed payload to amortize helper wakeup; 2-3 tile dense updates
// run in parallel, ultra-tiny ones inline. The tiles live in ctx's buffers
// until its next message.
func decodeTiles(jobs []tileJob, ctx *Context) ([]*Tile, error) {
	if n := len(jobs) * TileRGBASize; cap(ctx.pix) < n {
		ctx.pix = make([]byte, n)
	}
	if cap(ctx.tiles) < len(jobs) {
		ctx.tiles = make([]Tile, len(jobs))
	}
	if cap(ctx.tilePtrs) < len(jobs) {
		ctx.tilePtrs = make([]*Tile, len(jobs))
	}
	pix, all, tiles := ctx.pix, ctx.tiles[:len(jobs)], ctx.tilePtrs[:len(jobs)]
	for i := range jobs {
		all[i] = Tile{X: jobs[i].tx, Y: jobs[i].ty, RGBA: pix[i*TileRGBASize : (i+1)*TileRGBASize : (i+1)*TileRGBASize]}
		tiles[i] = &all[i]
	}

	if ctx.scratch == nil {
		ctx.scratch = new(scratch)
	}
	workers := min(runtime.GOMAXPROCS(0), len(jobs))
	inline := workers <= 1 || len(jobs) < 2 || (len(jobs) < 4 && tilePayloadBytes(jobs) < rfxParallelMinBytes)
	if inline {
		for i := range jobs {
			if err := decodeTile(&jobs[i], ctx.scratch, tiles[i].RGBA); err != nil {
				return nil, err
			}
		}
		return tiles, nil
	}

	if err := tilePool.run(jobs, tiles, ctx.scratch, workers); err != nil {
		return nil, err
	}
	return tiles, nil
}
