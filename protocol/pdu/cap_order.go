package pdu

import (
	"encoding/binary"
)

// OrderCapabilitySet represents the Order Capability Set (MS-RDPBCGR 2.2.7.1.3).
type OrderCapabilitySet struct {
	OrderFlags          uint16
	OrderSupport        [32]byte
	textFlags           uint16
	OrderSupportExFlags uint16
	DesktopSaveSize     uint32
	textANSICodePage    uint16
}

// NewOrderCapabilitySet creates an Order Capability Set with default client values.
func NewOrderCapabilitySet() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType: CapabilitySetTypeOrder,
		OrderCapabilitySet: &OrderCapabilitySet{
			OrderFlags:      0x2 | 0x0008, // NEGOTIATEORDERSUPPORT | ZEROBOUNDSDELTASSUPPORT
			DesktopSaveSize: 480 * 480,
		},
	}
}

// Serialize encodes the capability set to wire format.
func (s *OrderCapabilitySet) Serialize() []byte {
	var out [84]byte
	le := binary.LittleEndian
	// out[0:16] terminalDescriptor, out[16:20] padding
	le.PutUint16(out[20:22], 1)  // desktopSaveXGranularity
	le.PutUint16(out[22:24], 20) // desktopSaveYGranularity
	le.PutUint16(out[26:28], 1)  // maximumOrderLevel = ORD_LEVEL_1_ORDERS
	le.PutUint16(out[30:32], s.OrderFlags)
	copy(out[32:64], s.OrderSupport[:])
	le.PutUint16(out[64:66], s.textFlags)
	le.PutUint16(out[66:68], s.OrderSupportExFlags)
	le.PutUint32(out[72:76], s.DesktopSaveSize)
	le.PutUint16(out[80:82], s.textANSICodePage)
	return out[:]
}
