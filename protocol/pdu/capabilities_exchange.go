package pdu

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
)

// CapabilitySetType identifies the type of capability set as defined in MS-RDPBCGR section 2.2.7.
type CapabilitySetType uint16

const (
	// CapabilitySetTypeGeneral CAPSTYPE_GENERAL
	CapabilitySetTypeGeneral CapabilitySetType = 0x0001

	// CapabilitySetTypeBitmap CAPSTYPE_BITMAP
	CapabilitySetTypeBitmap CapabilitySetType = 0x0002

	// CapabilitySetTypeOrder CAPSTYPE_ORDER
	CapabilitySetTypeOrder CapabilitySetType = 0x0003

	// CapabilitySetTypeBitmapCache CAPSTYPE_BITMAPCACHE
	CapabilitySetTypeBitmapCache CapabilitySetType = 0x0004

	// CapabilitySetTypeControl CAPSTYPE_CONTROL
	CapabilitySetTypeControl CapabilitySetType = 0x0005

	// CapabilitySetTypeActivation CAPSTYPE_ACTIVATION
	CapabilitySetTypeActivation CapabilitySetType = 0x0007

	// CapabilitySetTypePointer CAPSTYPE_POINTER
	CapabilitySetTypePointer CapabilitySetType = 0x0008

	// CapabilitySetTypeShare CAPSTYPE_SHARE
	CapabilitySetTypeShare CapabilitySetType = 0x0009

	// CapabilitySetTypeColorCache CAPSTYPE_COLORCACHE
	CapabilitySetTypeColorCache CapabilitySetType = 0x000A

	// CapabilitySetTypeSound CAPSTYPE_SOUND
	CapabilitySetTypeSound CapabilitySetType = 0x000C

	// CapabilitySetTypeInput CAPSTYPE_INPUT
	CapabilitySetTypeInput CapabilitySetType = 0x000D

	// CapabilitySetTypeFont CAPSTYPE_FONT
	CapabilitySetTypeFont CapabilitySetType = 0x000E

	// CapabilitySetTypeBrush CAPSTYPE_BRUSH
	CapabilitySetTypeBrush CapabilitySetType = 0x000F

	// CapabilitySetTypeGlyphCache CAPSTYPE_GLYPHCACHE
	CapabilitySetTypeGlyphCache CapabilitySetType = 0x0010

	// CapabilitySetTypeOffscreenBitmapCache CAPSTYPE_OFFSCREENCACHE
	CapabilitySetTypeOffscreenBitmapCache CapabilitySetType = 0x0011

	// CapabilitySetTypeBitmapCacheHostSupport CAPSTYPE_BITMAPCACHE_HOSTSUPPORT
	CapabilitySetTypeBitmapCacheHostSupport CapabilitySetType = 0x0012

	// CapabilitySetTypeBitmapCacheRev2 CAPSTYPE_BITMAPCACHE_REV2
	CapabilitySetTypeBitmapCacheRev2 CapabilitySetType = 0x0013

	// CapabilitySetTypeVirtualChannel CAPSTYPE_VIRTUALCHANNEL
	CapabilitySetTypeVirtualChannel CapabilitySetType = 0x0014

	// CapabilitySetTypeDrawNineGridCache CAPSTYPE_DRAWNINEGRIDCACHE
	CapabilitySetTypeDrawNineGridCache CapabilitySetType = 0x0015

	// CapabilitySetTypeDrawGDIPlus CAPSTYPE_DRAWGDIPLUS
	CapabilitySetTypeDrawGDIPlus CapabilitySetType = 0x0016

	// CapabilitySetTypeRail CAPSTYPE_RAIL
	CapabilitySetTypeRail CapabilitySetType = 0x0017

	// CapabilitySetTypeWindow CAPSTYPE_WINDOW
	CapabilitySetTypeWindow CapabilitySetType = 0x0018

	// CapabilitySetTypeCompDesk CAPSETTYPE_COMPDESK
	CapabilitySetTypeCompDesk CapabilitySetType = 0x0019

	// CapabilitySetTypeMultifragmentUpdate CAPSETTYPE_MULTIFRAGMENTUPDATE
	CapabilitySetTypeMultifragmentUpdate CapabilitySetType = 0x001A

	// CapabilitySetTypeLargePointer CAPSETTYPE_LARGE_POINTER
	CapabilitySetTypeLargePointer CapabilitySetType = 0x001B

	// CapabilitySetTypeSurfaceCommands CAPSETTYPE_SURFACE_COMMANDS
	CapabilitySetTypeSurfaceCommands CapabilitySetType = 0x001C

	// CapabilitySetTypeBitmapCodecs CAPSETTYPE_BITMAP_CODECS
	CapabilitySetTypeBitmapCodecs CapabilitySetType = 0x001D

	// CapabilitySetTypeFrameAcknowledge CAPSSETTYPE_FRAME_ACKNOWLEDGE
	CapabilitySetTypeFrameAcknowledge CapabilitySetType = 0x001E
)

// CapabilitySet represents a capability set exchanged during the RDP capabilities negotiation
// phase as defined in MS-RDPBCGR section 2.2.7.1.
type CapabilitySet struct {
	CapabilitySetType                 CapabilitySetType
	GeneralCapabilitySet              *GeneralCapabilitySet
	BitmapCapabilitySet               *BitmapCapabilitySet
	OrderCapabilitySet                *OrderCapabilitySet
	BitmapCacheCapabilitySetRev1      *BitmapCacheCapabilitySetRev1
	PointerCapabilitySet              *PointerCapabilitySet
	InputCapabilitySet                *InputCapabilitySet
	BrushCapabilitySet                *BrushCapabilitySet
	GlyphCacheCapabilitySet           *GlyphCacheCapabilitySet
	OffscreenBitmapCacheCapabilitySet *OffscreenBitmapCacheCapabilitySet
	VirtualChannelCapabilitySet       *VirtualChannelCapabilitySet
	SoundCapabilitySet                *SoundCapabilitySet
	MultifragmentUpdateCapabilitySet  *MultifragmentUpdateCapabilitySet
	LargePointerCapabilitySet         *LargePointerCapabilitySet
	SurfaceCommandsCapabilitySet      *SurfaceCommandsCapabilitySet
	BitmapCodecsCapabilitySet         *BitmapCodecsCapabilitySet
}

// Serialize encodes the CapabilitySet to wire format.
func (set *CapabilitySet) Serialize() []byte {
	var data []byte

	switch set.CapabilitySetType {
	case CapabilitySetTypeGeneral:
		if set.GeneralCapabilitySet != nil {
			data = set.GeneralCapabilitySet.Serialize()
		}
	case CapabilitySetTypeBitmap:
		if set.BitmapCapabilitySet != nil {
			data = set.BitmapCapabilitySet.Serialize()
		}
	case CapabilitySetTypeOrder:
		if set.OrderCapabilitySet != nil {
			data = set.OrderCapabilitySet.Serialize()
		}
	case CapabilitySetTypeBitmapCache:
		if set.BitmapCacheCapabilitySetRev1 != nil {
			data = set.BitmapCacheCapabilitySetRev1.Serialize()
		}
	case CapabilitySetTypePointer:
		if set.PointerCapabilitySet != nil {
			data = set.PointerCapabilitySet.Serialize()
		}
	case CapabilitySetTypeInput:
		if set.InputCapabilitySet != nil {
			data = set.InputCapabilitySet.Serialize()
		}
	case CapabilitySetTypeBrush:
		if set.BrushCapabilitySet != nil {
			data = set.BrushCapabilitySet.Serialize()
		}
	case CapabilitySetTypeGlyphCache:
		if set.GlyphCacheCapabilitySet != nil {
			data = set.GlyphCacheCapabilitySet.Serialize()
		}
	case CapabilitySetTypeOffscreenBitmapCache:
		if set.OffscreenBitmapCacheCapabilitySet != nil {
			data = set.OffscreenBitmapCacheCapabilitySet.Serialize()
		}
	case CapabilitySetTypeVirtualChannel:
		if set.VirtualChannelCapabilitySet != nil {
			data = set.VirtualChannelCapabilitySet.Serialize()
		}
	case CapabilitySetTypeSound:
		if set.SoundCapabilitySet != nil {
			data = set.SoundCapabilitySet.Serialize()
		}
	case CapabilitySetTypeMultifragmentUpdate:
		if set.MultifragmentUpdateCapabilitySet != nil {
			data = set.MultifragmentUpdateCapabilitySet.Serialize()
		}
	case CapabilitySetTypeLargePointer:
		if set.LargePointerCapabilitySet != nil {
			data = set.LargePointerCapabilitySet.Serialize()
		}
	case CapabilitySetTypeBitmapCodecs:
		if set.BitmapCodecsCapabilitySet != nil {
			data = set.BitmapCodecsCapabilitySet.Serialize()
		}
	case CapabilitySetTypeSurfaceCommands:
		if set.SurfaceCommandsCapabilitySet != nil {
			data = set.SurfaceCommandsCapabilitySet.Serialize()
		}
	}

	buf := new(bytes.Buffer)

	lengthCapability := uint16(4 + len(data)) // #nosec G115

	_ = binary.Write(buf, binary.LittleEndian, set.CapabilitySetType)
	_ = binary.Write(buf, binary.LittleEndian, lengthCapability)
	buf.Write(data)

	return buf.Bytes()
}

// Deserialize reads and parses essential capability sets from wire format.
func (set *CapabilitySet) Deserialize(wire io.Reader) error {
	var lengthCapability uint16
	if err := binary.Read(wire, binary.LittleEndian, &set.CapabilitySetType); err != nil {
		return err
	}
	if err := binary.Read(wire, binary.LittleEndian, &lengthCapability); err != nil {
		return err
	}
	if lengthCapability < 4 {
		return fmt.Errorf("invalid capability length %d", lengthCapability)
	}
	payloadLen := int(lengthCapability - 4)

	switch set.CapabilitySetType {
	case CapabilitySetTypeGeneral:
		buf := make([]byte, payloadLen)
		if _, err := io.ReadFull(wire, buf); err != nil {
			return err
		}
		set.GeneralCapabilitySet = &GeneralCapabilitySet{}
		return set.GeneralCapabilitySet.Deserialize(bytes.NewReader(buf))
	case CapabilitySetTypeBitmap:
		// Read exact payload into bytes reader so corrupt short cap never desyncs stream.
		buf := make([]byte, payloadLen)
		if _, err := io.ReadFull(wire, buf); err != nil {
			return err
		}
		set.BitmapCapabilitySet = &BitmapCapabilitySet{}
		return set.BitmapCapabilitySet.Deserialize(bytes.NewReader(buf))
	case CapabilitySetTypeVirtualChannel:
		buf := make([]byte, payloadLen)
		if _, err := io.ReadFull(wire, buf); err != nil {
			return err
		}
		set.VirtualChannelCapabilitySet = &VirtualChannelCapabilitySet{}
		return set.VirtualChannelCapabilitySet.Deserialize(bytes.NewReader(buf))
	default:
		_, err := io.CopyN(io.Discard, wire, int64(payloadLen))
		return err
	}
}

// ServerDemandActive represents the Demand Active PDU sent by the server during the
// capabilities exchange phase as defined in MS-RDPBCGR section 2.2.1.13.1.
type ServerDemandActive struct {
	ShareControlHeader         ShareControlHeader
	ShareID                    uint32
	LengthSourceDescriptor     uint16
	LengthCombinedCapabilities uint16
	SourceDescriptor           []byte
	NumberCapabilities         uint16
	pad2Octets                 uint16
	CapabilitySets             []CapabilitySet
	SessionId                  uint32
}

// Deserialize decodes the ServerDemandActive PDU from wire format.
func (pdu *ServerDemandActive) Deserialize(wire io.Reader) error {
	err := pdu.ShareControlHeader.Deserialize(wire)
	if err != nil {
		return err
	}

	err = binary.Read(wire, binary.LittleEndian, &pdu.ShareID)
	if err != nil {
		return err
	}

	err = binary.Read(wire, binary.LittleEndian, &pdu.LengthSourceDescriptor)
	if err != nil {
		return err
	}

	err = binary.Read(wire, binary.LittleEndian, &pdu.LengthCombinedCapabilities)
	if err != nil {
		return err
	}

	if pdu.LengthCombinedCapabilities < 4 {
		return fmt.Errorf("invalid lengthCombinedCapabilities %d", pdu.LengthCombinedCapabilities)
	}

	pdu.SourceDescriptor = make([]byte, pdu.LengthSourceDescriptor)

	_, err = io.ReadFull(wire, pdu.SourceDescriptor)
	if err != nil {
		return err
	}

	err = binary.Read(wire, binary.LittleEndian, &pdu.NumberCapabilities)
	if err != nil {
		return err
	}

	err = binary.Read(wire, binary.LittleEndian, &pdu.pad2Octets)
	if err != nil {
		return err
	}

	maxCaps := int(pdu.LengthCombinedCapabilities-4) / 4
	if int(pdu.NumberCapabilities) > maxCaps {
		return fmt.Errorf("numberCapabilities %d exceeds lengthCombinedCapabilities %d",
			pdu.NumberCapabilities, pdu.LengthCombinedCapabilities)
	}

	capPayloadLen := int(pdu.LengthCombinedCapabilities - 4)
	capBuf := make([]byte, capPayloadLen)
	if _, err = io.ReadFull(wire, capBuf); err != nil {
		return err
	}
	capReader := bytes.NewReader(capBuf)

	pdu.CapabilitySets = make([]CapabilitySet, 0, pdu.NumberCapabilities)

	for i := uint16(0); i < pdu.NumberCapabilities; i++ {
		var capabilitySet CapabilitySet

		if err = capabilitySet.Deserialize(capReader); err != nil {
			return err
		}

		pdu.CapabilitySets = append(pdu.CapabilitySets, capabilitySet)
	}

	err = binary.Read(wire, binary.LittleEndian, &pdu.SessionId)
	if err != nil {
		return err
	}

	return nil
}

// ClientConfirmActive represents the Confirm Active PDU sent by the client during the
// capabilities exchange phase as defined in MS-RDPBCGR section 2.2.1.13.2.
type ClientConfirmActive struct {
	ShareControlHeader ShareControlHeader
	ShareID            uint32
	SourceDescriptor   []byte
	CapabilitySets     []CapabilitySet
}

// NewClientConfirmActive creates a ClientConfirmActive PDU with the specified parameters.
func NewClientConfirmActive(shareID uint32, userId, desktopWidth, desktopHeight uint16) *ClientConfirmActive {
	pdu := ClientConfirmActive{
		ShareControlHeader: ShareControlHeader{
			PDUType:   TypeConfirmActive,
			PDUSource: userId,
		},
		ShareID:          shareID,
		SourceDescriptor: []byte(projectName),
		CapabilitySets: []CapabilitySet{
			NewGeneralCapabilitySet(),
			NewBitmapCapabilitySet(desktopWidth, desktopHeight),
			NewOrderCapabilitySet(),
			NewBitmapCacheCapabilitySetRev1(),
			NewPointerCapabilitySet(),
			NewInputCapabilitySet(),
			NewBrushCapabilitySet(),
			NewGlyphCacheCapabilitySet(),
			NewOffscreenBitmapCacheCapabilitySet(),
			NewVirtualChannelCapabilitySet(),
			NewSoundCapabilitySet(),
			NewMultifragmentUpdateCapabilitySet(),
			NewLargePointerCapabilitySet(),
			// No Frame Acknowledge set: with it, Windows holds updates
			// back until the client acknowledges frames, which it marks
			// only for surface commands, so bitmap updates stall after
			// the first screen.
			// Note: SurfaceCommands and BitmapCodecs are added conditionally
			// in capabilitiesExchange() when enableRFX is true.
			// Adding them unconditionally causes xrdp to use GDI orders
			// instead of bitmap updates. Use -no-rfx to disable.
		},
	}

	return &pdu
}

// Serialize encodes the ClientConfirmActive PDU to wire format.
func (pdu *ClientConfirmActive) Serialize() []byte {
	capBuf := bytes.Buffer{}

	for _, set := range pdu.CapabilitySets {
		capBuf.Write(set.Serialize())
	}

	lengthSourceDescriptor := uint16(len(pdu.SourceDescriptor)) // #nosec G115
	lengthCombinedCapabilities := uint16(4 + capBuf.Len())      // #nosec G115

	pdu.ShareControlHeader.PDUType = TypeConfirmActive
	pdu.ShareControlHeader.TotalLength = 6 + 4 + 2 + 2 + 2 + lengthSourceDescriptor + lengthCombinedCapabilities

	buf := new(bytes.Buffer)

	buf.Write(pdu.ShareControlHeader.Serialize())
	_ = binary.Write(buf, binary.LittleEndian, pdu.ShareID)
	_ = binary.Write(buf, binary.LittleEndian, uint16(0x03EA)) // originatorID
	_ = binary.Write(buf, binary.LittleEndian, lengthSourceDescriptor)
	_ = binary.Write(buf, binary.LittleEndian, lengthCombinedCapabilities)

	buf.Write(pdu.SourceDescriptor)

	_ = binary.Write(buf, binary.LittleEndian, uint16(len(pdu.CapabilitySets))) // #nosec G115
	_ = binary.Write(buf, binary.LittleEndian, uint16(0))                       // padding

	buf.Write(capBuf.Bytes())

	return buf.Bytes()
}
