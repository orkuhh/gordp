package rfx

import (
	"runtime"
	"sync"
	"sync/atomic"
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

type tileBatch struct {
	jobs    []tileJob
	tiles   []*Tile
	next    atomic.Int64
	failed  atomic.Bool
	errMu   sync.Mutex
	failure error
}

func (b *tileBatch) drain(s *scratch) {
	for !b.failed.Load() {
		i := int(b.next.Add(1) - 1)
		if i >= len(b.jobs) {
			return
		}
		if err := decodeTile(&b.jobs[i], s, b.tiles[i].RGBA); err != nil {
			if b.failed.CompareAndSwap(false, true) {
				b.errMu.Lock()
				b.failure = err
				b.errMu.Unlock()
			}
			return
		}
	}
}

// rfxWorkerPool runs multi-tile batches across persistent goroutines with zero
// per-frame goroutine spawns, closure allocations, or sync.Pool churn.
type rfxWorkerPool struct {
	mu     sync.Mutex
	wake   []chan struct{}
	done   chan struct{}
	rem    atomic.Int32
	caller scratch
	batch  tileBatch
}

var tilePool rfxWorkerPool

func (p *rfxWorkerPool) ensureHelpers(need int) {
	if p.done == nil {
		p.done = make(chan struct{}, 1)
	}
	for len(p.wake) < need {
		ch := make(chan struct{}, 1)
		p.wake = append(p.wake, ch)
		go func(wake <-chan struct{}) {
			var s scratch
			for range wake {
				p.batch.drain(&s)
				if p.rem.Add(-1) == 0 {
					p.done <- struct{}{}
				}
			}
		}(ch)
	}
}

func (p *rfxWorkerPool) run(jobs []tileJob, tiles []*Tile, workers int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	helpers := workers - 1
	p.ensureHelpers(helpers)

	p.batch.jobs = jobs
	p.batch.tiles = tiles
	p.batch.next.Store(0)
	p.batch.failed.Store(false)
	p.batch.failure = nil
	p.rem.Store(int32(helpers))

	for w := 0; w < helpers; w++ {
		p.wake[w] <- struct{}{}
	}
	p.batch.drain(&p.caller)
	<-p.done

	err := p.batch.failure
	// Clear slice references so caller buffers can be collected if unused.
	p.batch.jobs = nil
	p.batch.tiles = nil
	p.batch.failure = nil
	return err
}

// decodeTiles decodes jobs across CPUs when there are at least 4 tiles; tiny
// dirty updates run inline to avoid wakeup overhead. The tiles live in ctx's
// buffers until its next message.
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

	workers := min(runtime.GOMAXPROCS(0), len(jobs))
	if workers <= 1 || len(jobs) < 4 {
		if ctx.scratch == nil {
			ctx.scratch = new(scratch)
		}
		for i := range jobs {
			if err := decodeTile(&jobs[i], ctx.scratch, tiles[i].RGBA); err != nil {
				return nil, err
			}
		}
		return tiles, nil
	}

	if err := tilePool.run(jobs, tiles, workers); err != nil {
		return nil, err
	}
	return tiles, nil
}
