// Package clear decodes ClearCodec bitmaps (MS-RDPEGFX 2.2.4.1), the
// lossless codec of the RDP graphics pipeline. It is a port of FreeRDP's
// clear_decompress (libfreerdp/codec/clear.c, Apache-2.0).
//
// A ClearCodec stream is composed of up to four layers drawn in order
// over the destination: a glyph cache lookup, a run-length residual
// layer, a bands layer built from cached vertical bars, and a subcodec
// layer (raw, NSCodec or RLEX rectangles). The glyph and V-bar caches
// live for the whole graphics channel, so one Decoder must be used for
// every ClearCodec bitmap of a session.
package clear

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"

	"github.com/orkuhh/gordp/codec"
)

// Glyph flags (MS-RDPEGFX 2.2.4.1).
const (
	flagGlyphIndex = 0x01
	flagGlyphHit   = 0x02
	flagCacheReset = 0x04
)

// Cache sizes (MS-RDPEGFX 3.3.8.1).
const (
	glyphCacheSize    = 4000
	vBarStorageSize   = 32768
	shortVBarSize     = 16384
	maxVBarHeight     = 52
	maxGlyphPixels    = 1024 * 1024
	maxRLEXPalette    = 127
	subcodecHeaderLen = 13
)

// V-bar ring storages are paged so a cold decoder allocates only the pages
// its bands layers actually touch instead of tens of megabytes up front.
// Both ring sizes are powers of two, so a slot is addressed as
// pages[idx>>vBarPageShift][idx&vBarPageMask].
const (
	vBarPageShift      = 8
	vBarPageSize       = 1 << vBarPageShift
	vBarPageMask       = vBarPageSize - 1
	vBarPageCount      = vBarStorageSize >> vBarPageShift
	shortVBarPageCount = shortVBarSize >> vBarPageShift
)

// Subcodec ids (MS-RDPEGFX 2.2.4.1.1.3.1).
const (
	subcodecUncompressed = 0
	subcodecNSCodec      = 1
	subcodecRLEX         = 2
)

// ErrTruncated is returned when a ClearCodec stream ends before a field completes.
var ErrTruncated = errors.New("clear: truncated stream")

// glyphEntry holds cached RGBA pixels for a glyph cache slot.
// count is the number of pixels in use; the buffer only ever grows,
// as FreeRDP's entries do, so a shorter count keeps older pixels past it.
type glyphEntry struct {
	rgba  []byte
	count int
}

func (g *glyphEntry) size() int { return len(g.rgba) / 4 }

func (g *glyphEntry) setCount(n int) {
	if n*4 > len(g.rgba) {
		grown := make([]byte, n*4)
		copy(grown, g.rgba)
		g.rgba = grown
	}
	g.count = n
}

// vBar is a pointer-free, pre-packed RGBA V-bar storage slot (at most 52 pixels).
// Storing fixed-size uint32 arrays inline eliminates up to 98,304 per-slot heap
// allocations and GC pointer scans, and avoids RGB->RGBA packing on every blit.
type vBar struct {
	rgba  [maxVBarHeight]uint32
	count uint8
	size  uint8 // high-water mark of initialized pixels (0..maxVBarHeight)
}

func (v *vBar) setCount(n int) {
	un := uint8(n)
	if un > v.size {
		for i := int(v.size); i < n; i++ {
			v.rgba[i] = 0xFF000000 // opaque black, matching zero-grown RGB + A=255
		}
		v.size = un
	}
	v.count = un
}

// vBarPage is one lazily allocated page of V-bar storage slots.
type vBarPage [vBarPageSize]vBar

// zeroVBar is the read-only view of an unallocated V-bar slot: count and
// size are zero, matching a zero-initialized slot. It is never mutated.
var zeroVBar vBar

// Decoder holds the ClearCodec state of one graphics channel: the
// expected sequence number, the glyph cache and the V-bar storages.
// The zero value is not ready for use; call NewDecoder.
type Decoder struct {
	seqNumber   uint32
	seqInit     bool
	glyphs      []glyphEntry
	vBarCursor  int
	shortCursor int
	vBars       [vBarPageCount]*vBarPage      // pages allocated on first write
	shortVBars  [shortVBarPageCount]*vBarPage // pages allocated on first write
}

// NewDecoder returns a Decoder with empty caches.
func NewDecoder() *Decoder {
	return &Decoder{
		glyphs: make([]glyphEntry, glyphCacheSize),
	}
}

// reader reads little-endian values from a ClearCodec stream.
type reader struct {
	b []byte
	p int
}

func (r *reader) remaining() int { return len(r.b) - r.p }

// has reports whether n more bytes can be read.
func (r *reader) has(n uint64) bool { return n <= uint64(r.remaining()) }

func (r *reader) u8() byte {
	v := r.b[r.p]
	r.p++
	return v
}

func (r *reader) u16() uint32 {
	v := uint32(r.b[r.p]) | uint32(r.b[r.p+1])<<8
	r.p += 2
	return v
}

func (r *reader) u32() uint32 {
	v := uint32(r.b[r.p]) | uint32(r.b[r.p+1])<<8 | uint32(r.b[r.p+2])<<16 | uint32(r.b[r.p+3])<<24
	r.p += 4
	return v
}

// runLength reads the rest of a run length whose first byte is first: 0xFF
// escapes to 16 bits and 0xFFFF to 32 bits (MS-RDPEGFX 2.2.4.1.1.1.1).
func (r *reader) runLength(first uint32) (uint32, error) {
	if first < 0xFF {
		return first, nil
	}
	if !r.has(2) {
		return 0, ErrTruncated
	}
	n := r.u16()
	if n < 0xFFFF {
		return n, nil
	}
	if !r.has(4) {
		return 0, ErrTruncated
	}
	return r.u32(), nil
}

// surface is the destination rectangle: RGBA pixels with a row stride.
type surface struct {
	pix    []byte
	stride int
	w, h   int
}

// fillRGBA32 fills dst (length a multiple of 4) with repeated little-endian pixel px.
func fillRGBA32(dst []byte, px uint32) {
	n := len(dst)
	if n == 0 {
		return
	}
	if n == 4 {
		binary.LittleEndian.PutUint32(dst, px)
		return
	}
	px64 := uint64(px) | uint64(px)<<32
	if n <= 64 {
		i := 0
		for ; i+8 <= n; i += 8 {
			binary.LittleEndian.PutUint64(dst[i:], px64)
		}
		if i < n {
			binary.LittleEndian.PutUint32(dst[i:], px)
		}
		return
	}
	binary.LittleEndian.PutUint64(dst[0:], px64)
	binary.LittleEndian.PutUint64(dst[8:], px64)
	binary.LittleEndian.PutUint64(dst[16:], px64)
	binary.LittleEndian.PutUint64(dst[24:], px64)
	for m := 32; m < n; {
		m += copy(dst[m:], dst[:m])
	}
}

// Decode decodes one ClearCodec bitmap of width×height into dst, an RGBA
// image (4 bytes per pixel: R, G, B, A; A=255 for opaque), at dst offset 0
// with row stride dstStride bytes. dst holds the surface's current pixels
// for that rectangle: glyph-hit and partially-covering layers compose over
// it as FreeRDP's do over its destination. Returns an error on corrupt or
// truncated input; never panics on any input.
//
// Every pixel ClearCodec writes is opaque. As in FreeRDP, a layer that
// fails part way may leave some pixels already written, and the sequence
// number advances once the two-byte header has been read.
func (d *Decoder) Decode(src []byte, width, height int, dst []byte, dstStride int) error {
	if d == nil || d.glyphs == nil {
		return errors.New("clear: decoder not created with NewDecoder")
	}
	if width <= 0 || height <= 0 {
		return fmt.Errorf("clear: invalid size %dx%d", width, height)
	}
	if width > 0xFFFF || height > 0xFFFF {
		return fmt.Errorf("clear: size %dx%d too large", width, height)
	}
	if dstStride < width*4 || uint64(len(dst)) < uint64(height-1)*uint64(dstStride)+uint64(width)*4 {
		return fmt.Errorf("clear: destination too small for %dx%d with stride %d", width, height, dstStride)
	}
	out := surface{pix: dst, stride: dstStride, w: width, h: height}
	r := reader{b: src}

	// Header: glyphFlags and seqNumber (MS-RDPEGFX 2.2.4.1).
	if !r.has(2) {
		return ErrTruncated
	}
	glyphFlags := r.u8()
	seq := uint32(r.u8())
	if !d.seqInit {
		d.seqNumber = seq
		d.seqInit = true
	}
	if seq != d.seqNumber {
		return fmt.Errorf("clear: sequence number %d, expected %d", seq, d.seqNumber)
	}
	d.seqNumber = (seq + 1) % 256

	if glyphFlags&flagCacheReset != 0 {
		d.vBarCursor = 0
		d.shortCursor = 0
	}

	glyph, err := d.glyph(&r, glyphFlags, &out)
	if err != nil {
		return err
	}

	// Composition payload header: the three layer byte counts.
	if r.remaining() < 12 {
		if glyphFlags&(flagGlyphHit|flagGlyphIndex) == flagGlyphHit|flagGlyphIndex {
			return nil
		}
		return errors.New("clear: missing composition payload")
	}
	residualByteCount := r.u32()
	bandsByteCount := r.u32()
	subcodecByteCount := r.u32()

	if residualByteCount > 0 {
		if err := d.residual(&r, residualByteCount, &out); err != nil {
			return err
		}
	}
	if bandsByteCount > 0 {
		if err := d.bands(&r, bandsByteCount, &out); err != nil {
			return err
		}
	}
	if subcodecByteCount > 0 {
		if err := d.subcodecs(&r, subcodecByteCount, &out); err != nil {
			return err
		}
	}

	// A glyph index without a hit stores the finished bitmap in the cache.
	if glyph != nil {
		storeGlyph(glyph, dst, dstStride, width, height)
	}
	return nil
}

// storeGlyph copies the finished RGBA bitmap into a glyph cache entry,
// forcing every pixel's alpha byte opaque.
func storeGlyph(glyph *glyphEntry, dst []byte, dstStride, width, height int) {
	rowBytes := width * 4
	for y := range height {
		row := dst[y*dstStride : y*dstStride+rowBytes]
		dstRow := glyph.rgba[y*rowBytes : (y+1)*rowBytes]
		copy(dstRow, row)
		i := 0
		for ; i+32 <= rowBytes; i += 32 {
			dstRow[i+3] = 0xFF
			dstRow[i+7] = 0xFF
			dstRow[i+11] = 0xFF
			dstRow[i+15] = 0xFF
			dstRow[i+19] = 0xFF
			dstRow[i+23] = 0xFF
			dstRow[i+27] = 0xFF
			dstRow[i+31] = 0xFF
		}
		for ; i+4 <= rowBytes; i += 4 {
			dstRow[i+3] = 0xFF
		}
	}
}

// glyph handles the glyph flags (MS-RDPEGFX 2.2.4.1). On a glyph hit it
// draws the cached glyph; on a glyph index without a hit it returns the
// cache entry the finished bitmap is to be stored in.
func (d *Decoder) glyph(r *reader, flags byte, out *surface) (*glyphEntry, error) {
	if flags&flagGlyphHit != 0 && flags&flagGlyphIndex == 0 {
		return nil, fmt.Errorf("clear: invalid glyph flags %#02x", flags)
	}
	if flags&flagGlyphIndex == 0 {
		return nil, nil
	}
	n := out.w * out.h
	if n > maxGlyphPixels {
		return nil, fmt.Errorf("clear: glyph too large: %dx%d", out.w, out.h)
	}
	if !r.has(2) {
		return nil, ErrTruncated
	}
	index := r.u16()
	if index >= glyphCacheSize {
		return nil, fmt.Errorf("clear: invalid glyph index %d", index)
	}
	entry := &d.glyphs[index]

	if flags&flagGlyphHit != 0 {
		if entry.rgba == nil {
			return nil, fmt.Errorf("clear: glyph %d not cached", index)
		}
		if n > entry.count {
			return nil, fmt.Errorf("clear: glyph %d holds %d pixels, need %d", index, entry.count, n)
		}
		rowBytes := out.w * 4
		if out.stride == rowBytes {
			copy(out.pix[:out.h*rowBytes], entry.rgba[:out.h*rowBytes])
		} else {
			for y := range out.h {
				copy(out.pix[y*out.stride:y*out.stride+rowBytes], entry.rgba[y*rowBytes:(y+1)*rowBytes])
			}
		}
		return nil, nil
	}

	// Like FreeRDP, the count only changes when the entry has to grow.
	if n > entry.size() {
		entry.setCount(n)
	}
	return entry, nil
}

// residual decodes the residual layer (MS-RDPEGFX 2.2.4.1.1.1): runs of
// one color covering the whole bitmap in row order.
func (d *Decoder) residual(r *reader, byteCount uint32, out *surface) error {
	if !r.has(uint64(byteCount)) {
		return ErrTruncated
	}
	sub := reader{b: r.b[r.p : r.p+int(byteCount)]}
	r.p += int(byteCount)
	pixelCount := uint64(out.w) * uint64(out.h)
	pix, stride, w := out.pix, out.stride, out.w
	x, rowOff := 0, 0
	var pixelIndex uint64
	for sub.remaining() > 0 {
		if !sub.has(4) {
			return ErrTruncated
		}
		b, g, rr := sub.u8(), sub.u8(), sub.u8()
		run, err := sub.runLength(uint32(sub.u8()))
		if err != nil {
			return err
		}
		if pixelIndex >= pixelCount || uint64(run) > pixelCount-pixelIndex {
			return fmt.Errorf("clear: residual run of %d at pixel %d exceeds %d", run, pixelIndex, pixelCount)
		}
		px := uint32(rr) | uint32(g)<<8 | uint32(b)<<16 | 0xFF000000
		for n := int(run); n > 0; {
			k := min(n, w-x)
			fillRGBA32(pix[rowOff+x*4:rowOff+(x+k)*4], px)
			n -= k
			if x += k; x == w {
				x = 0
				rowOff += stride
			}
		}
		pixelIndex += uint64(run)
	}
	if pixelIndex != pixelCount {
		return fmt.Errorf("clear: residual covers %d of %d pixels", pixelIndex, pixelCount)
	}
	return nil
}

// flushVBarBatch writes nb adjacent V-bars starting at column bx row-by-row
// into out so each scanline store is contiguous across wide surface strides.
func flushVBarBatch(pix []byte, stride, bx, yStart, count int, batch *[8]*vBar, nb int) {
	if nb == 0 || count == 0 {
		return
	}
	rowOff := yStart*stride + bx*4
	if nb == 8 {
		b0 := batch[0].rgba[:count]
		b1 := batch[1].rgba[:count]
		b2 := batch[2].rgba[:count]
		b3 := batch[3].rgba[:count]
		b4 := batch[4].rgba[:count]
		b5 := batch[5].rgba[:count]
		b6 := batch[6].rgba[:count]
		b7 := batch[7].rgba[:count]
		y := 0
		for ; y+2 <= count; y += 2 {
			dst := pix[rowOff : rowOff+32 : rowOff+32]
			binary.LittleEndian.PutUint64(dst[0:], uint64(b0[y])|uint64(b1[y])<<32)
			binary.LittleEndian.PutUint64(dst[8:], uint64(b2[y])|uint64(b3[y])<<32)
			binary.LittleEndian.PutUint64(dst[16:], uint64(b4[y])|uint64(b5[y])<<32)
			binary.LittleEndian.PutUint64(dst[24:], uint64(b6[y])|uint64(b7[y])<<32)
			rowOff += stride
			dst = pix[rowOff : rowOff+32 : rowOff+32]
			binary.LittleEndian.PutUint64(dst[0:], uint64(b0[y+1])|uint64(b1[y+1])<<32)
			binary.LittleEndian.PutUint64(dst[8:], uint64(b2[y+1])|uint64(b3[y+1])<<32)
			binary.LittleEndian.PutUint64(dst[16:], uint64(b4[y+1])|uint64(b5[y+1])<<32)
			binary.LittleEndian.PutUint64(dst[24:], uint64(b6[y+1])|uint64(b7[y+1])<<32)
			rowOff += stride
		}
		if y < count {
			dst := pix[rowOff : rowOff+32 : rowOff+32]
			binary.LittleEndian.PutUint64(dst[0:], uint64(b0[y])|uint64(b1[y])<<32)
			binary.LittleEndian.PutUint64(dst[8:], uint64(b2[y])|uint64(b3[y])<<32)
			binary.LittleEndian.PutUint64(dst[16:], uint64(b4[y])|uint64(b5[y])<<32)
			binary.LittleEndian.PutUint64(dst[24:], uint64(b6[y])|uint64(b7[y])<<32)
		}
		return
	}
	for y := range count {
		dst := pix[rowOff : rowOff+nb*4 : rowOff+nb*4]
		for k := range nb {
			binary.LittleEndian.PutUint32(dst[k*4:], batch[k].rgba[y])
		}
		rowOff += stride
	}
}

// bands decodes the bands layer (MS-RDPEGFX 2.2.4.1.1.2): each band is a
// row of vertical bars, each taken from the V-bar storage or built from a
// short V-bar and the band's background color.
func (d *Decoder) bands(r *reader, byteCount uint32, out *surface) error {
	if !r.has(uint64(byteCount)) {
		return ErrTruncated
	}
	sub := reader{b: r.b[r.p : r.p+int(byteCount)]}
	r.p += int(byteCount)
	vBars := &d.vBars
	shortVBars := &d.shortVBars
	// Cache the write pages of the two ring cursors: updates advance
	// sequentially, so the page only changes every vBarPageSize slots.
	shortWritePage, vBarWritePage := (*vBarPage)(nil), (*vBarPage)(nil)
	shortWritePageIdx, vBarWritePageIdx := -1, -1
	pix, stride := out.pix, out.stride

	for sub.remaining() > 0 {
		if !sub.has(11) {
			return ErrTruncated
		}
		xStart, xEnd := int(sub.u16()), int(sub.u16())
		yStart, yEnd := int(sub.u16()), int(sub.u16())
		bb, bg, br := sub.u8(), sub.u8(), sub.u8()
		bgPx := uint32(br) | uint32(bg)<<8 | uint32(bb)<<16 | 0xFF000000
		if xEnd < xStart {
			return fmt.Errorf("clear: band xEnd %d < xStart %d", xEnd, xStart)
		}
		if yEnd < yStart {
			return fmt.Errorf("clear: band yEnd %d < yStart %d", yEnd, yStart)
		}
		vBarCount := xEnd - xStart + 1
		vBarHeight := yEnd - yStart + 1
		if vBarHeight > maxVBarHeight {
			return fmt.Errorf("clear: V-bar height %d > %d", vBarHeight, maxVBarHeight)
		}
		fastBounds := vBarCount <= out.w && xStart+vBarCount <= out.w && yStart+vBarHeight <= out.h

		var batch [8]*vBar
		nb := 0
		batchX := xStart
		batchHasHit := false

		for i := range vBarCount {
			if !sub.has(2) {
				if nb > 0 {
					flushVBarBatch(pix, stride, batchX, yStart, vBarHeight, &batch, nb)
				}
				return ErrTruncated
			}
			header := sub.u16()

			var entry, short *vBar
			update := false
			yOn, shortCount := 0, 0
			switch {
			case header&0x8000 != 0: // VBAR_CACHE_HIT
				entryIdx := int(header & 0x7FFF)
				page := vBars[entryIdx>>vBarPageShift]
				if page == nil {
					// A hit on a zero-initialized slot writes opaque black
					// through setCount below, so allocate its page lazily.
					page = new(vBarPage)
					vBars[entryIdx>>vBarPageShift] = page
				}
				entry = &page[entryIdx&vBarPageMask]
				if entry.size == 0 {
					entry.setCount(vBarHeight)
				}
			case header&0xC000 == 0x0000: // SHORT_VBAR_CACHE_MISS
				yOn = int(header & 0xFF)
				yOff := int(header>>8) & 0x3F
				if yOff < yOn {
					if nb > 0 {
						flushVBarBatch(pix, stride, batchX, yStart, vBarHeight, &batch, nb)
					}
					return fmt.Errorf("clear: short V-bar yOff %d < yOn %d", yOff, yOn)
				}
				shortCount = yOff - yOn
				if shortCount > maxVBarHeight {
					if nb > 0 {
						flushVBarBatch(pix, stride, batchX, yStart, vBarHeight, &batch, nb)
					}
					return fmt.Errorf("clear: short V-bar of %d pixels > %d", shortCount, maxVBarHeight)
				}
				if !sub.has(uint64(shortCount) * 3) {
					if nb > 0 {
						flushVBarBatch(pix, stride, batchX, yStart, vBarHeight, &batch, nb)
					}
					return ErrTruncated
				}
				shortIdx := d.shortCursor & (shortVBarSize - 1)
				shortPageIdx := shortIdx >> vBarPageShift
				if shortPageIdx != shortWritePageIdx {
					shortWritePage = shortVBars[shortPageIdx]
					if shortWritePage == nil {
						shortWritePage = new(vBarPage)
						shortVBars[shortPageIdx] = shortWritePage
					}
					shortWritePageIdx = shortPageIdx
				}
				short = &shortWritePage[shortIdx&vBarPageMask]
				src := sub.b[sub.p : sub.p+shortCount*3 : sub.p+shortCount*3]
				sdst := short.rgba[:shortCount]
				y := 0
				for ; y+3 < shortCount; y += 4 {
					o := y * 3
					s := src[o : o+12 : o+12]
					dd := sdst[y : y+4 : y+4]
					dd[0] = uint32(s[2]) | uint32(s[1])<<8 | uint32(s[0])<<16 | 0xFF000000
					dd[1] = uint32(s[5]) | uint32(s[4])<<8 | uint32(s[3])<<16 | 0xFF000000
					dd[2] = uint32(s[8]) | uint32(s[7])<<8 | uint32(s[6])<<16 | 0xFF000000
					dd[3] = uint32(s[11]) | uint32(s[10])<<8 | uint32(s[9])<<16 | 0xFF000000
				}
				for ; y < shortCount; y++ {
					o := y * 3
					s := src[o : o+3 : o+3]
					sdst[y] = uint32(s[2]) | uint32(s[1])<<8 | uint32(s[0])<<16 | 0xFF000000
				}
				short.count = uint8(shortCount)
				if short.count > short.size {
					short.size = short.count
				}
				sub.p += shortCount * 3
				d.shortCursor = (d.shortCursor + 1) & (shortVBarSize - 1)
				update = true
			default: // SHORT_VBAR_CACHE_HIT
				shortIdx := int(header & 0x3FFF)
				if shortPage := shortVBars[shortIdx>>vBarPageShift]; shortPage != nil {
					short = &shortPage[shortIdx&vBarPageMask]
					shortCount = int(short.count)
				} else {
					short = &zeroVBar
					shortCount = 0
				}
				if !sub.has(1) {
					if nb > 0 {
						flushVBarBatch(pix, stride, batchX, yStart, vBarHeight, &batch, nb)
					}
					return ErrTruncated
				}
				yOn = int(sub.u8())
				update = true
			}

			if update {
				// Only flush if a buffered VBAR_CACHE_HIT could alias vBars[d.vBarCursor];
				// consecutive update entries occupy distinct ring slots (8 << 32768).
				if nb > 0 && batchHasHit {
					flushVBarBatch(pix, stride, batchX, yStart, vBarHeight, &batch, nb)
					nb = 0
					batchHasHit = false
				}
				count := 0
				if yOn < vBarHeight {
					count = min(shortCount, vBarHeight-yOn)
				}
				if count > int(short.count) {
					if nb > 0 {
						flushVBarBatch(pix, stride, batchX, yStart, vBarHeight, &batch, nb)
					}
					return errors.New("clear: short V-bar too short")
				}
				entryIdx := d.vBarCursor
				entryPageIdx := entryIdx >> vBarPageShift
				if entryPageIdx != vBarWritePageIdx {
					vBarWritePage = vBars[entryPageIdx]
					if vBarWritePage == nil {
						vBarWritePage = new(vBarPage)
						vBars[entryPageIdx] = vBarWritePage
					}
					vBarWritePageIdx = entryPageIdx
				}
				entry = &vBarWritePage[entryIdx&vBarPageMask]
				er := entry.rgba[:vBarHeight]
				topN := min(yOn, vBarHeight)
				y := 0
				for ; y+4 <= topN; y += 4 {
					er[y] = bgPx
					er[y+1] = bgPx
					er[y+2] = bgPx
					er[y+3] = bgPx
				}
				for ; y < topN; y++ {
					er[y] = bgPx
				}
				if count > 0 {
					srcPx := short.rgba[:count]
					dstPx := er[topN : topN+count]
					i := 0
					for ; i+4 <= count; i += 4 {
						dstPx[i] = srcPx[i]
						dstPx[i+1] = srcPx[i+1]
						dstPx[i+2] = srcPx[i+2]
						dstPx[i+3] = srcPx[i+3]
					}
					for ; i < count; i++ {
						dstPx[i] = srcPx[i]
					}
				}
				y = topN + count
				for ; y+4 <= vBarHeight; y += 4 {
					er[y] = bgPx
					er[y+1] = bgPx
					er[y+2] = bgPx
					er[y+3] = bgPx
				}
				for ; y < vBarHeight; y++ {
					er[y] = bgPx
				}
				entry.count = uint8(vBarHeight)
				if entry.count > entry.size {
					entry.size = entry.count
				}
				d.vBarCursor = (entryIdx + 1) & (vBarStorageSize - 1)
			} else if int(entry.count) != vBarHeight {
				if nb > 0 {
					flushVBarBatch(pix, stride, batchX, yStart, vBarHeight, &batch, nb)
					nb = 0
					batchHasHit = false
				}
				entry.setCount(vBarHeight)
			}

			if fastBounds {
				if nb == 0 {
					batchX = xStart + i
				}
				batch[nb] = entry
				if !update {
					batchHasHit = true
				}
				nb++
				if nb == 8 {
					flushVBarBatch(pix, stride, batchX, yStart, vBarHeight, &batch, 8)
					nb = 0
					batchHasHit = false
				}
				continue
			}

			// Slow bounds-checked path when band approaches or exceeds surface edges.
			if i < out.w {
				count := min(int(entry.count), out.h)
				x := xStart + i
				if x >= out.w {
					return fmt.Errorf("clear: V-bar column %d outside width %d", x, out.w)
				}
				for y := range count {
					if yStart+y >= out.h {
						return fmt.Errorf("clear: V-bar row %d outside height %d", yStart+y, out.h)
					}
					binary.LittleEndian.PutUint32(pix[(yStart+y)*stride+x*4:], entry.rgba[y])
				}
			}
		}
		if nb > 0 {
			flushVBarBatch(pix, stride, batchX, yStart, vBarHeight, &batch, nb)
		}
	}
	return nil
}

// subcodecs decodes the subcodec layer (MS-RDPEGFX 2.2.4.1.1.3):
// rectangles each coded raw, with NSCodec or with RLEX.
func (d *Decoder) subcodecs(r *reader, byteCount uint32, out *surface) error {
	if !r.has(uint64(byteCount)) {
		return ErrTruncated
	}
	sub := reader{b: r.b[r.p : r.p+int(byteCount)]}
	r.p += int(byteCount)
	for sub.remaining() > 0 {
		if !sub.has(subcodecHeaderLen) {
			return ErrTruncated
		}
		xStart, yStart := int(sub.u16()), int(sub.u16())
		w, h := int(sub.u16()), int(sub.u16())
		dataLen := sub.u32()
		id := sub.u8()
		if !sub.has(uint64(dataLen)) {
			return ErrTruncated
		}
		if xStart > out.w || yStart > out.h || xStart+w > out.w || yStart+h > out.h {
			return fmt.Errorf("clear: subcodec rectangle %d,%d %dx%d outside %dx%d", xStart, yStart, w, h, out.w, out.h)
		}
		if w == 0 || h == 0 {
			switch id {
			case subcodecUncompressed:
				if dataLen != 0 {
					return fmt.Errorf("clear: uncompressed subcodec has %d bytes for %dx%d", dataLen, w, h)
				}
			case subcodecNSCodec, subcodecRLEX:
			default:
				return fmt.Errorf("clear: unknown subcodec id %d", id)
			}
			sub.p += int(dataLen)
			continue
		}

		dstOff := yStart*out.stride + xStart*4
		if dstOff < 0 || dstOff > len(out.pix) {
			return fmt.Errorf("clear: subcodec destination offset %d outside %d", dstOff, len(out.pix))
		}
		switch id {
		case subcodecUncompressed:
			if uint64(dataLen) != uint64(w)*uint64(h)*3 {
				return fmt.Errorf("clear: uncompressed subcodec has %d bytes for %dx%d", dataLen, w, h)
			}
			data := sub.b[sub.p : sub.p+int(dataLen)]
			srcStride := w * 3
			dstRowBytes := w * 4
			for y := range h {
				codec.BGR24ToRGBA(data[y*srcStride:(y+1)*srcStride], out.pix[dstOff:dstOff+dstRowBytes])
				dstOff += out.stride
			}
			sub.p += int(dataLen)
		case subcodecNSCodec:
			// Decode NSCodec directly into the destination surface rectangle (zero intermediate alloc/copy).
			if err := codec.DecodeNSCodecInto(out.pix[dstOff:], out.stride, sub.b[sub.p:sub.p+int(dataLen)], w, h, false); err != nil {
				return fmt.Errorf("clear: bad NSCodec subcodec data: %w", err)
			}
			sub.p += int(dataLen)
		case subcodecRLEX:
			rlexSub := reader{b: sub.b[sub.p : sub.p+int(dataLen)]}
			if err := rlex(&rlexSub, dataLen, xStart, yStart, w, h, out); err != nil {
				return err
			}
			sub.p += int(dataLen)
		default:
			return fmt.Errorf("clear: unknown subcodec id %d", id)
		}
	}
	return nil
}

// rlex decodes an RLEX subcodec rectangle (MS-RDPEGFX 2.2.4.1.1.3.1.1): a
// palette, then segments of a run of one palette color followed by a
// suite of consecutive palette colors. As in FreeRDP, the segments are
// read until at least dataLen bytes are used.
func rlex(r *reader, dataLen uint32, x0, y0, w, h int, out *surface) error {
	if !r.has(1) {
		return ErrTruncated
	}
	paletteCount := int(r.u8())
	offset := uint64(1 + paletteCount*3)
	if paletteCount < 1 || paletteCount > maxRLEXPalette {
		return fmt.Errorf("clear: RLEX palette of %d colors", paletteCount)
	}
	if offset > uint64(dataLen) || !r.has(uint64(paletteCount)*3) {
		return ErrTruncated
	}
	var palette [128]uint32
	palSrc := r.b[r.p : r.p+paletteCount*3 : r.p+paletteCount*3]
	for i := range paletteCount {
		o := i * 3
		palette[i] = uint32(palSrc[o+2]) | uint32(palSrc[o+1])<<8 | uint32(palSrc[o])<<16 | 0xFF000000
	}
	r.p += paletteCount * 3

	pixelCount := uint64(w) * uint64(h)
	var pixelIndex uint64
	numBits := max(1, bits.Len(uint(paletteCount-1)))
	stopMask := (1 << numBits) - 1
	suiteMask := (1 << (8 - numBits)) - 1

	x := 0
	pix, stride := out.pix, out.stride
	rowOff := y0*stride + x0*4

	for offset < uint64(dataLen) {
		if !r.has(2) {
			return ErrTruncated
		}
		packed := int(r.u8())
		first := uint32(r.u8())
		var run uint32
		if first < 0xFF {
			run = first
			offset += 2
		} else {
			start := r.p
			var err error
			run, err = r.runLength(first)
			if err != nil {
				return err
			}
			offset += 2 + uint64(r.p-start)
		}

		suiteDepth := (packed >> numBits) & suiteMask
		stopIndex := packed & stopMask
		startIndex := int(byte(stopIndex - suiteDepth))
		if startIndex >= paletteCount {
			return fmt.Errorf("clear: RLEX start index %d >= %d", startIndex, paletteCount)
		}
		if stopIndex >= paletteCount {
			return fmt.Errorf("clear: RLEX stop index %d >= %d", stopIndex, paletteCount)
		}
		if pixelIndex+uint64(run) > pixelCount {
			return fmt.Errorf("clear: RLEX run of %d at pixel %d exceeds %d", run, pixelIndex, pixelCount)
		}

		if run > 0 {
			px := palette[startIndex]
			n := int(run)
			if x+n <= w {
				fillRGBA32(pix[rowOff+x*4:rowOff+(x+n)*4], px)
				if x += n; x == w {
					x = 0
					rowOff += stride
				}
			} else {
				for n > 0 {
					k := min(n, w-x)
					fillRGBA32(pix[rowOff+x*4:rowOff+(x+k)*4], px)
					n -= k
					if x += k; x == w {
						x = 0
						rowOff += stride
					}
				}
			}
			pixelIndex += uint64(run)
		}

		suiteLen := suiteDepth + 1
		if pixelIndex+uint64(suiteLen) > pixelCount {
			return fmt.Errorf("clear: RLEX suite of %d at pixel %d exceeds %d", suiteLen, pixelIndex, pixelCount)
		}
		if x+suiteLen <= w {
			dst := pix[rowOff+x*4 : rowOff+(x+suiteLen)*4]
			for i := range suiteLen {
				binary.LittleEndian.PutUint32(dst[i*4:], palette[startIndex+i])
			}
			if x += suiteLen; x == w {
				x = 0
				rowOff += stride
			}
		} else {
			for i := range suiteLen {
				binary.LittleEndian.PutUint32(pix[rowOff+x*4:], palette[startIndex+i])
				if x++; x == w {
					x = 0
					rowOff += stride
				}
			}
		}
		pixelIndex += uint64(suiteLen)
	}
	if pixelIndex != pixelCount {
		return fmt.Errorf("clear: RLEX covers %d of %d pixels", pixelIndex, pixelCount)
	}
	return nil
}
