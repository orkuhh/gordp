package pdu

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
	return appendBitmapCacheCapabilityPayload(nil, s)
}
