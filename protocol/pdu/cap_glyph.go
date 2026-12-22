package pdu

import (
	"encoding/binary"
)

// GlyphSupportLevel specifies the level of glyph caching support (MS-RDPBCGR 2.2.7.1.8).
type GlyphSupportLevel uint16

const (
	// GlyphSupportLevelNone represents GLYPH_SUPPORT_NONE.
	GlyphSupportLevelNone GlyphSupportLevel = 0

	// GlyphSupportLevelPartial represents GLYPH_SUPPORT_PARTIAL.
	GlyphSupportLevelPartial GlyphSupportLevel = 1

	// GlyphSupportLevelFull represents GLYPH_SUPPORT_FULL.
	GlyphSupportLevelFull GlyphSupportLevel = 2

	// GlyphSupportLevelEncode represents GLYPH_SUPPORT_ENCODE.
	GlyphSupportLevelEncode GlyphSupportLevel = 3
)

// GlyphCacheCapabilitySet represents the Glyph Cache Capability Set (MS-RDPBCGR 2.2.7.1.8).
type GlyphCacheCapabilitySet struct {
	GlyphCache        [10]CacheDefinition
	FragCache         uint32
	GlyphSupportLevel GlyphSupportLevel
}

// NewGlyphCacheCapabilitySet creates a Glyph Cache Capability Set with default values.
func NewGlyphCacheCapabilitySet() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType:       CapabilitySetTypeGlyphCache,
		GlyphCacheCapabilitySet: &GlyphCacheCapabilitySet{},
	}
}

// Serialize encodes the capability set to wire format.
func (s *GlyphCacheCapabilitySet) Serialize() []byte {
	var out [48]byte
	le := binary.LittleEndian
	for i := range s.GlyphCache {
		le.PutUint16(out[i*4:i*4+2], s.GlyphCache[i].CacheEntries)
		le.PutUint16(out[i*4+2:i*4+4], s.GlyphCache[i].CacheMaximumCellSize)
	}
	le.PutUint32(out[40:44], s.FragCache)
	le.PutUint16(out[44:46], uint16(s.GlyphSupportLevel))
	// out[46:48] padding (zeroed)
	return out[:]
}
