package rdpegfx

import (
	"encoding/binary"
	"fmt"
)

// AVC420MetaBlock represents RDPGFX_AVC420_METABLOCK (MS-RDPEGFX 2.2.4.4.1).
type AVC420MetaBlock struct {
	Regions        []Rect
	QuantQualities []QuantQuality
}

// AVC420Stream represents a parsed RDPGFX_AVC420_BITMAP_STREAM (MS-RDPEGFX 2.2.4.4).
// Bitstream aliases the input byte slice without copying and contains the raw
// Annex-B H.264 NAL unit stream.
type AVC420Stream struct {
	Meta      AVC420MetaBlock
	Bitstream []byte
}

// ParseAVC420BitmapStream parses an RDPGFX_AVC420_BITMAP_STREAM (MS-RDPEGFX 2.2.4.4).
func ParseAVC420BitmapStream(data []byte) (AVC420Stream, error) {
	if len(data) < 4 {
		return AVC420Stream{}, fmt.Errorf("rdpegfx: avc420 stream too short: %d bytes", len(data))
	}
	numRegions := binary.LittleEndian.Uint32(data[0:4])
	rem := data[4:]
	// Each region occupies 8 bytes (Rect) + 2 bytes (QuantQuality) = 10 bytes.
	if uint64(numRegions) > uint64(len(rem))/10 {
		return AVC420Stream{}, fmt.Errorf("rdpegfx: avc420 region count %d exceeds %d bytes", numRegions, len(rem))
	}
	var meta AVC420MetaBlock
	if numRegions > 0 {
		meta.Regions = make([]Rect, numRegions)
		meta.QuantQualities = make([]QuantQuality, numRegions)
		qqOff := int(numRegions) * 8
		for i := range meta.Regions {
			meta.Regions[i] = readRect(rem[i*8 : i*8+8])
			meta.QuantQualities[i] = QuantQuality{
				Quant:   rem[qqOff+i*2],
				Quality: rem[qqOff+i*2+1],
			}
		}
	}
	metaLen := int(numRegions) * 10
	return AVC420Stream{
		Meta:      meta,
		Bitstream: rem[metaLen:],
	}, nil
}

// AVC444Stream represents a parsed RDPGFX_AVC444_BITMAP_STREAM (MS-RDPEGFX 2.2.4.5).
// LC indicates which streams are present:
//   - 0: both Luma and Chroma streams are present
//   - 1: only Luma stream is present
//   - 2: only Chroma stream is present
type AVC444Stream struct {
	LC     uint8
	Luma   AVC420Stream
	Chroma AVC420Stream
}

// ParseAVC444BitmapStream demuxes an RDPGFX_AVC444_BITMAP_STREAM (MS-RDPEGFX 2.2.4.5)
// without copying the underlying Annex-B NAL unit bitstreams.
func ParseAVC444BitmapStream(data []byte) (AVC444Stream, error) {
	if len(data) < 4 {
		return AVC444Stream{}, fmt.Errorf("rdpegfx: avc444 stream too short: %d bytes", len(data))
	}
	hdr := binary.LittleEndian.Uint32(data[0:4])
	cb := hdr & 0x3FFFFFFF
	lc := uint8((hdr >> 30) & 0x03)
	rest := data[4:]

	switch lc {
	case 0:
		if uint64(cb) > uint64(len(rest)) {
			return AVC444Stream{}, fmt.Errorf("rdpegfx: avc444 luma length %d exceeds %d bytes", cb, len(rest))
		}
		luma, err := ParseAVC420BitmapStream(rest[:cb])
		if err != nil {
			return AVC444Stream{}, fmt.Errorf("rdpegfx: avc444 luma: %w", err)
		}
		chroma, err := ParseAVC420BitmapStream(rest[cb:])
		if err != nil {
			return AVC444Stream{}, fmt.Errorf("rdpegfx: avc444 chroma: %w", err)
		}
		return AVC444Stream{LC: lc, Luma: luma, Chroma: chroma}, nil
	case 1:
		slice := rest
		if cb != 0 {
			if uint64(cb) > uint64(len(rest)) {
				return AVC444Stream{}, fmt.Errorf("rdpegfx: avc444 luma length %d exceeds %d bytes", cb, len(rest))
			}
			slice = rest[:cb]
		}
		luma, err := ParseAVC420BitmapStream(slice)
		if err != nil {
			return AVC444Stream{}, fmt.Errorf("rdpegfx: avc444 luma: %w", err)
		}
		return AVC444Stream{LC: lc, Luma: luma}, nil
	case 2:
		slice := rest
		if cb != 0 {
			if uint64(cb) > uint64(len(rest)) {
				return AVC444Stream{}, fmt.Errorf("rdpegfx: avc444 chroma length %d exceeds %d bytes", cb, len(rest))
			}
			slice = rest[:cb]
		}
		chroma, err := ParseAVC420BitmapStream(slice)
		if err != nil {
			return AVC444Stream{}, fmt.Errorf("rdpegfx: avc444 chroma: %w", err)
		}
		return AVC444Stream{LC: lc, Chroma: chroma}, nil
	default:
		return AVC444Stream{}, fmt.Errorf("rdpegfx: invalid avc444 LC value %d", lc)
	}
}
