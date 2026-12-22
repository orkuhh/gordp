package pdu

import (
	"encoding/binary"
)

// BrushSupportLevel indicates the level of brush support as defined in MS-RDPBCGR section 2.2.7.1.7.
type BrushSupportLevel uint32

const (
	// BrushSupportLevelDefault represents BRUSH_DEFAULT.
	BrushSupportLevelDefault BrushSupportLevel = 0

	// BrushSupportLevelColor8x8 represents BRUSH_COLOR_8x8.
	BrushSupportLevelColor8x8 BrushSupportLevel = 1

	// BrushSupportLevelFull represents BRUSH_COLOR_FULL.
	BrushSupportLevelFull BrushSupportLevel = 2
)

// BrushCapabilitySet advertises brush capabilities as defined in MS-RDPBCGR section 2.2.7.1.7.
type BrushCapabilitySet struct {
	BrushSupportLevel BrushSupportLevel
}

// NewBrushCapabilitySet creates a BrushCapabilitySet with default values.
func NewBrushCapabilitySet() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType:  CapabilitySetTypeBrush,
		BrushCapabilitySet: &BrushCapabilitySet{},
	}
}

// Serialize encodes the BrushCapabilitySet to wire format.
func (s *BrushCapabilitySet) Serialize() []byte {
	var out [4]byte
	binary.LittleEndian.PutUint32(out[:], uint32(s.BrushSupportLevel))
	return out[:]
}

// CacheDefinition describes a glyph cache entry as defined in MS-RDPBCGR section 2.2.7.1.8.
type CacheDefinition struct {
	CacheEntries         uint16
	CacheMaximumCellSize uint16
}

// Serialize encodes the CacheDefinition to wire format.
func (d *CacheDefinition) Serialize() []byte {
	var out [4]byte
	le := binary.LittleEndian
	le.PutUint16(out[0:2], d.CacheEntries)
	le.PutUint16(out[2:4], d.CacheMaximumCellSize)
	return out[:]
}
