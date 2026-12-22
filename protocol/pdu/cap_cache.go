package pdu

import (
	"encoding/binary"
)

// BitmapCacheCapabilitySetRev1 advertises bitmap cache capabilities (revision 1)
// as defined in MS-RDPBCGR section 2.2.7.1.4.1.
type BitmapCacheCapabilitySetRev1 struct {
	Cache0Entries         uint16
	Cache0MaximumCellSize uint16
	Cache1Entries         uint16
	Cache1MaximumCellSize uint16
	Cache2Entries         uint16
	Cache2MaximumCellSize uint16
}

// NewBitmapCacheCapabilitySetRev1 creates a BitmapCacheCapabilitySetRev1 with default values.
func NewBitmapCacheCapabilitySetRev1() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType:            CapabilitySetTypeBitmapCache,
		BitmapCacheCapabilitySetRev1: &BitmapCacheCapabilitySetRev1{},
	}
}

// Serialize encodes the BitmapCacheCapabilitySetRev1 to wire format.
func (s *BitmapCacheCapabilitySetRev1) Serialize() []byte {
	var out [36]byte
	le := binary.LittleEndian
	// out[0:24] padding (zeroed)
	le.PutUint16(out[24:26], s.Cache0Entries)
	le.PutUint16(out[26:28], s.Cache0MaximumCellSize)
	le.PutUint16(out[28:30], s.Cache1Entries)
	le.PutUint16(out[30:32], s.Cache1MaximumCellSize)
	le.PutUint16(out[32:34], s.Cache2Entries)
	le.PutUint16(out[34:36], s.Cache2MaximumCellSize)
	return out[:]
}
