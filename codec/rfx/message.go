package rfx

import (
	"encoding/binary"
	"fmt"
)

// ParseRFXMessage decodes a RemoteFX message stream (MS-RDPRFX 2.2.2) into
// ctx. It delegates to ctx.ParseMessage and returns ErrNilContext when ctx is
// nil.
func ParseRFXMessage(data []byte, ctx *Context) (*Frame, error) {
	return ctx.ParseMessage(data)
}

// ParseMessage decodes a RemoteFX message stream (MS-RDPRFX 2.2.2): a
// sequence of blocks, each a TS_RFX_BLOCKT header (blockType, blockLen)
// and its body. Header messages (sync, codec versions, channels,
// context) update ctx and may come before the frame in the same stream,
// in an earlier stream, or again later. Data messages (frame begin,
// region, tileset, frame end) make up the returned Frame. Unknown blocks
// are skipped by their blockLen. Any malformed block is an error. The
// tiles' pixels are ctx's until its next message, which reuses them.
func (ctx *Context) ParseMessage(data []byte) (*Frame, error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	frame := &ctx.frame
	frame.FrameIdx = 0
	frame.Tiles = nil
	frame.Rects = ctx.rects[:0]
	tiles := ctx.jobs[:0]

	for off := 0; len(data)-off >= 6; {
		blockType := binary.LittleEndian.Uint16(data[off:])
		blockLen := binary.LittleEndian.Uint32(data[off+2:])
		if blockLen < 6 || uint64(blockLen) > uint64(len(data)-off) {
			return nil, fmt.Errorf("%w: block 0x%04X at %d has length %d of %d", ErrInvalidBlockLength, blockType, off, blockLen, len(data)-off)
		}
		body := data[off+6 : off+int(blockLen)]
		off += int(blockLen)

		// Blocks from BlockContext to BlockExtension carry a
		// TS_RFX_CODEC_CHANNELT: codecId 1, channelId 0xFF for the
		// context and 0 for the others.
		if blockType >= BlockContext && blockType <= BlockExtension {
			if len(body) < 2 {
				return nil, fmt.Errorf("%w: block 0x%04X has no codec channel", ErrInvalidBlockLength, blockType)
			}
			wantChannel := byte(0)
			if blockType == BlockContext {
				wantChannel = 0xFF
			}
			if body[0] != 1 || body[1] != wantChannel {
				return nil, fmt.Errorf("%w: block 0x%04X codecId %d channelId %d", ErrInvalidHeader, blockType, body[0], body[1])
			}
			body = body[2:]
		}

		var err error
		switch blockType {
		case BlockSync:
			err = parseSync(body)
		case BlockCodecVersions:
			err = parseCodecVersions(body)
		case BlockChannels:
			err = parseChannels(body, ctx)
		case BlockContext:
			err = parseContext(body, ctx)
		case BlockFrameBegin:
			// frameIdx (4), numRegions (2)
			if len(body) < 6 {
				return nil, fmt.Errorf("%w: frame begin", ErrInvalidBlockLength)
			}
			frame.FrameIdx = binary.LittleEndian.Uint32(body)
		case BlockRegion:
			err = parseRegion(body, ctx, frame)
		case BlockExtension:
			tiles, err = parseTileset(body, ctx, tiles)
		case BlockFrameEnd:
		default:
			// Unknown block: skipped.
		}
		if err != nil {
			ctx.rects = frame.Rects[:0]
			ctx.jobs = tiles[:0]
			return nil, err
		}
	}

	ctx.rects = frame.Rects
	ctx.jobs = tiles
	if len(tiles) > 0 {
		out, err := decodeTiles(tiles, ctx)
		if err != nil {
			return nil, err
		}
		frame.Tiles = out
	}
	return frame, nil
}

// parseSync reads a TS_RFX_SYNC body: magic, version.
func parseSync(b []byte) error {
	if len(b) < 6 {
		return fmt.Errorf("%w: sync", ErrInvalidBlockLength)
	}
	if m := binary.LittleEndian.Uint32(b); m != SyncMagic {
		return fmt.Errorf("%w: sync magic 0x%08X", ErrInvalidHeader, m)
	}
	if v := binary.LittleEndian.Uint16(b[4:]); v != Version10 {
		return fmt.Errorf("%w: sync version 0x%04X", ErrInvalidHeader, v)
	}
	return nil
}

// parseCodecVersions reads a TS_RFX_CODEC_VERSIONS body: numCodecs (1)
// and one TS_RFX_CODEC_VERSIONT (codecId 1, version 1.0).
func parseCodecVersions(b []byte) error {
	if len(b) < 4 {
		return fmt.Errorf("%w: codec versions", ErrInvalidBlockLength)
	}
	if b[0] != 1 || b[1] != 1 || binary.LittleEndian.Uint16(b[2:]) != Version10 {
		return fmt.Errorf("%w: codec versions %d, id %d, version 0x%04X", ErrInvalidHeader, b[0], b[1], binary.LittleEndian.Uint16(b[2:]))
	}
	return nil
}

// parseChannels reads a TS_RFX_CHANNELS body: numChannels and that many
// TS_RFX_CHANNELT (channelId, width, height). Only the first is used, as
// FreeRDP does (RDVH sessions send one per monitor).
func parseChannels(b []byte, ctx *Context) error {
	if len(b) < 1 || b[0] < 1 {
		return fmt.Errorf("%w: channels", ErrInvalidHeader)
	}
	if len(b) < 1+5*int(b[0]) {
		return fmt.Errorf("%w: %d channels in %d bytes", ErrInvalidBlockLength, b[0], len(b))
	}
	w, h := binary.LittleEndian.Uint16(b[2:]), binary.LittleEndian.Uint16(b[4:])
	if b[1] != 0 || w == 0 || h == 0 {
		return fmt.Errorf("%w: channel %d is %dx%d", ErrInvalidHeader, b[1], w, h)
	}
	ctx.Width, ctx.Height = w, h
	return nil
}

// parseContext reads a TS_RFX_CONTEXT body: ctxId (1), tileSize (2),
// properties (2), whose bits 9-12 are the entropy algorithm.
func parseContext(b []byte, ctx *Context) error {
	if len(b) < 5 {
		return fmt.Errorf("%w: context", ErrInvalidBlockLength)
	}
	props := binary.LittleEndian.Uint16(b[3:])
	switch (props >> 9) & 0xF {
	case EntropyRLGR1:
		ctx.EntropyMode = RLGR1
	case EntropyRLGR3:
		ctx.EntropyMode = RLGR3
	default:
		return fmt.Errorf("%w: context entropy %d", ErrInvalidHeader, (props>>9)&0xF)
	}
	return nil
}

// parseRegion reads a TS_RFX_REGION body: regionFlags (1), numRects (2),
// the rects (8 each), regionType (2), numTilesets (2).
func parseRegion(b []byte, ctx *Context, frame *Frame) error {
	if len(b) < 3 {
		return fmt.Errorf("%w: region", ErrInvalidBlockLength)
	}
	n := int(binary.LittleEndian.Uint16(b[1:]))
	if n == 0 {
		// No rects: the whole channel (MS-RDPRFX 2.2.2.3.3).
		if ctx.Width != 0 && ctx.Height != 0 {
			frame.Rects = append(frame.Rects, Rect{Width: ctx.Width, Height: ctx.Height})
		}
		return nil
	}
	b = b[3:]
	if len(b) < 8*n+4 {
		return fmt.Errorf("%w: %d rects in %d bytes", ErrInvalidBlockLength, n, len(b))
	}
	for i := 0; i < n; i++ {
		r := b[8*i:]
		frame.Rects = append(frame.Rects, Rect{
			X:      binary.LittleEndian.Uint16(r),
			Y:      binary.LittleEndian.Uint16(r[2:]),
			Width:  binary.LittleEndian.Uint16(r[4:]),
			Height: binary.LittleEndian.Uint16(r[6:]),
		})
	}
	b = b[8*n:]
	// FreeRDP ignores a wrong regionType but rejects numTilesets != 1.
	if binary.LittleEndian.Uint16(b) == BlockRegionType && binary.LittleEndian.Uint16(b[2:]) != 1 {
		return fmt.Errorf("%w: region with %d tilesets", ErrInvalidHeader, binary.LittleEndian.Uint16(b[2:]))
	}
	return nil
}

// quantValues is a TS_RFX_CODEC_QUANT unpacked, in its wire order:
// LL3, LH3, HL3, HH3, LH2, HL2, HH2, LH1, HL1, HH1.
type quantValues [10]uint8

// tileJob is a tile parsed but not yet decoded.
type tileJob struct {
	tx, ty    uint16
	mode      uint8
	q         [3]quantValues // Y, Cb, Cr (inline: zero pointers / zero heap alloc)
	y, cb, cr []byte
}

// parseTileset reads a TS_RFX_TILESET body (after the codec channel):
// subtype (2), idx (2), properties (2), numQuant (1), tileSize (1),
// numTiles (2), tilesDataSize (4), the quant values (5 each), the tiles.
func parseTileset(b []byte, ctx *Context, jobs []tileJob) ([]tileJob, error) {
	if len(b) < 2 {
		return jobs, fmt.Errorf("%w: tileset", ErrInvalidBlockLength)
	}
	if st := binary.LittleEndian.Uint16(b); st != BlockTileset {
		// Some other extension: skipped.
		return jobs, nil
	}
	if len(b) < 10 {
		return jobs, fmt.Errorf("%w: tileset", ErrInvalidBlockLength)
	}
	props := binary.LittleEndian.Uint16(b[4:])
	numQuant := int(b[6])
	numTiles := int(binary.LittleEndian.Uint16(b[8:]))
	if numQuant < 1 {
		return jobs, fmt.Errorf("%w: tileset with no quant values", ErrInvalidQuantValues)
	}
	if numTiles == 0 {
		// Windows Server 2012 sends empty tilesets.
		return jobs, nil
	}
	if len(b) < 14 {
		return jobs, fmt.Errorf("%w: tileset", ErrInvalidBlockLength)
	}
	tilesDataSize := binary.LittleEndian.Uint32(b[10:])
	b = b[14:]

	// FreeRDP decodes with the context's entropy mode. Before any
	// TS_RFX_CONTEXT, use the tileset's own (properties bits 10-13).
	mode := ctx.EntropyMode
	if mode == 0 {
		switch (props >> 10) & 0xF {
		case EntropyRLGR1:
			mode = RLGR1
		case EntropyRLGR3:
			mode = RLGR3
		default:
			return jobs, ErrNoEntropyMode
		}
	}

	if len(b) < 5*numQuant {
		return jobs, fmt.Errorf("%w: %d quant values in %d bytes", ErrInvalidBlockLength, numQuant, len(b))
	}
	var quantsStack [16]quantValues
	var quants []quantValues
	if numQuant <= len(quantsStack) {
		quants = quantsStack[:numQuant]
	} else {
		quants = make([]quantValues, numQuant)
	}
	for i := range quants {
		for j := 0; j < 5; j++ {
			v := b[5*i+j]
			quants[i][2*j] = v & 0x0F
			quants[i][2*j+1] = v >> 4
		}
	}
	b = b[5*numQuant:]
	if uint64(tilesDataSize) > uint64(len(b)) {
		return jobs, fmt.Errorf("%w: tilesDataSize %d of %d", ErrInvalidBlockLength, tilesDataSize, len(b))
	}
	b = b[:tilesDataSize]
	if cap(jobs)-len(jobs) < numTiles {
		grown := make([]tileJob, len(jobs), len(jobs)+numTiles)
		copy(grown, jobs)
		jobs = grown
	}

	for i := 0; i < numTiles; i++ {
		// TS_RFX_TILE: blockType, blockLen, quantIdxY/Cb/Cr, xIdx, yIdx,
		// YLen, CbLen, CrLen, then the three components.
		if len(b) < 19 {
			return jobs, fmt.Errorf("%w: tile %d of %d", ErrInvalidBlockLength, i, numTiles)
		}
		if bt := binary.LittleEndian.Uint16(b); bt != BlockTile {
			return jobs, fmt.Errorf("%w: 0x%04X for tile %d", ErrInvalidBlockType, bt, i)
		}
		tl := binary.LittleEndian.Uint32(b[2:])
		if tl < 19 || uint64(tl) > uint64(len(b)) {
			return jobs, fmt.Errorf("%w: tile %d length %d of %d", ErrInvalidBlockLength, i, tl, len(b))
		}
		t := b[:tl]
		b = b[tl:]
		qy, qcb, qcr := int(t[6]), int(t[7]), int(t[8])
		if qy >= numQuant || qcb >= numQuant || qcr >= numQuant {
			return jobs, fmt.Errorf("%w: tile %d quant %d/%d/%d of %d", ErrInvalidQuantValues, i, qy, qcb, qcr, numQuant)
		}
		yLen := int(binary.LittleEndian.Uint16(t[13:]))
		cbLen := int(binary.LittleEndian.Uint16(t[15:]))
		crLen := int(binary.LittleEndian.Uint16(t[17:]))
		d := t[19:]
		if yLen+cbLen+crLen > len(d) {
			return jobs, fmt.Errorf("%w: tile %d components %d+%d+%d of %d", ErrInvalidTileData, i, yLen, cbLen, crLen, len(d))
		}
		jobs = append(jobs, tileJob{
			tx:   binary.LittleEndian.Uint16(t[9:]),
			ty:   binary.LittleEndian.Uint16(t[11:]),
			mode: mode,
			q:    [3]quantValues{quants[qy], quants[qcb], quants[qcr]},
			y:    d[:yLen],
			cb:   d[yLen : yLen+cbLen],
			cr:   d[yLen+cbLen : yLen+cbLen+crLen],
		})
	}
	return jobs, nil
}
