package pdu

import (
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
	dataLen := capabilityPayloadSize(set)
	buf := make([]byte, 0, 4+dataLen)
	buf = binary.LittleEndian.AppendUint16(buf, uint16(set.CapabilitySetType))
	buf = binary.LittleEndian.AppendUint16(buf, uint16(4+dataLen)) // #nosec G115
	return appendCapabilityPayload(buf, set)
}

// Deserialize reads and parses essential capability sets from wire format.
func (set *CapabilitySet) Deserialize(wire io.Reader) error {
	var headerScratch [4]byte
	capType, err := readLE16(wire, headerScratch[:])
	if err != nil {
		return err
	}
	set.CapabilitySetType = CapabilitySetType(capType)
	lengthCapability, err := readLE16(wire, headerScratch[:])
	if err != nil {
		return err
	}
	if lengthCapability < 4 {
		return fmt.Errorf("invalid capability length %d", lengthCapability)
	}
	payloadLen := int(lengthCapability - 4)
	le := binary.LittleEndian

	switch set.CapabilitySetType {
	case CapabilitySetTypeGeneral:
		var b [20]byte
		if err := readCapabilityPayload(wire, payloadLen, b[:]); err != nil {
			return err
		}
		set.GeneralCapabilitySet = &GeneralCapabilitySet{}
		if payloadLen < len(b) {
			return io.ErrUnexpectedEOF
		}
		set.GeneralCapabilitySet.OSMajorType = le.Uint16(b[0:2])
		set.GeneralCapabilitySet.OSMinorType = le.Uint16(b[2:4])
		set.GeneralCapabilitySet.ExtraFlags = le.Uint16(b[10:12])
		set.GeneralCapabilitySet.RefreshRectSupport = b[18]
		set.GeneralCapabilitySet.SuppressOutputSupport = b[19]
		return nil
	case CapabilitySetTypeBitmap:
		// Read exact payload into a bounded stack buffer so corrupt short cap never desyncs stream.
		var b [24]byte
		if err := readCapabilityPayload(wire, payloadLen, b[:]); err != nil {
			return err
		}
		set.BitmapCapabilitySet = &BitmapCapabilitySet{}
		if payloadLen < len(b) {
			return io.ErrUnexpectedEOF
		}
		set.BitmapCapabilitySet.PreferredBitsPerPixel = le.Uint16(b[0:2])
		set.BitmapCapabilitySet.Receive1BitPerPixel = le.Uint16(b[2:4])
		set.BitmapCapabilitySet.Receive4BitsPerPixel = le.Uint16(b[4:6])
		set.BitmapCapabilitySet.Receive8BitsPerPixel = le.Uint16(b[6:8])
		set.BitmapCapabilitySet.DesktopWidth = le.Uint16(b[8:10])
		set.BitmapCapabilitySet.DesktopHeight = le.Uint16(b[10:12])
		set.BitmapCapabilitySet.DesktopResizeFlag = le.Uint16(b[14:16])
		set.BitmapCapabilitySet.DrawingFlags = b[19]
		return nil
	case CapabilitySetTypeVirtualChannel:
		var b [8]byte
		if err := readCapabilityPayload(wire, payloadLen, b[:]); err != nil {
			return err
		}
		set.VirtualChannelCapabilitySet = &VirtualChannelCapabilitySet{}
		if payloadLen < 4 {
			return io.ErrUnexpectedEOF
		}
		set.VirtualChannelCapabilitySet.Flags = le.Uint32(b[0:4])
		if payloadLen >= 8 {
			set.VirtualChannelCapabilitySet.VCChunkSize = le.Uint32(b[4:8])
		} else {
			set.VirtualChannelCapabilitySet.VCChunkSize = 0
		}
		return nil
	default:
		if err := discardExact(wire, payloadLen); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return io.EOF
			}
			return err
		}
		return nil
	}
}

func readLE16(r io.Reader, scratch []byte) (uint16, error) {
	b := scratch[:2]
	if _, err := io.ReadFull(r, b); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(b), nil
}

func readLE32(r io.Reader, scratch []byte) (uint32, error) {
	b := scratch[:4]
	if _, err := io.ReadFull(r, b); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

func discardExact(r io.Reader, n int) error {
	var buf [256]byte
	for n > 0 {
		chunk := n
		if chunk > len(buf) {
			chunk = len(buf)
		}
		read, err := io.ReadFull(r, buf[:chunk])
		n -= read
		if err != nil {
			return err
		}
	}
	return nil
}

// readCapabilityPayload reads exactly payloadLen bytes from wire, keeping at
// most len(dst) bytes in dst and discarding any excess without allocating.
func readCapabilityPayload(wire io.Reader, payloadLen int, dst []byte) error {
	keep := payloadLen
	if keep > len(dst) {
		keep = len(dst)
	}
	if keep > 0 {
		if _, err := io.ReadFull(wire, dst[:keep]); err != nil {
			return err
		}
	}
	if extra := payloadLen - keep; extra > 0 {
		if err := discardExact(wire, extra); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return io.ErrUnexpectedEOF
			}
			return err
		}
	}
	return nil
}

func capabilityPayloadSize(set *CapabilitySet) int {
	switch set.CapabilitySetType {
	case CapabilitySetTypeGeneral:
		if set.GeneralCapabilitySet != nil {
			return 20
		}
	case CapabilitySetTypeBitmap:
		if set.BitmapCapabilitySet != nil {
			return 24
		}
	case CapabilitySetTypeOrder:
		if set.OrderCapabilitySet != nil {
			return 84
		}
	case CapabilitySetTypeBitmapCache:
		if set.BitmapCacheCapabilitySetRev1 != nil {
			return 36
		}
	case CapabilitySetTypePointer:
		if set.PointerCapabilitySet != nil {
			return 6
		}
	case CapabilitySetTypeInput:
		if set.InputCapabilitySet != nil {
			return 84
		}
	case CapabilitySetTypeBrush:
		if set.BrushCapabilitySet != nil {
			return 4
		}
	case CapabilitySetTypeGlyphCache:
		if set.GlyphCacheCapabilitySet != nil {
			return 48
		}
	case CapabilitySetTypeOffscreenBitmapCache:
		if set.OffscreenBitmapCacheCapabilitySet != nil {
			return 8
		}
	case CapabilitySetTypeVirtualChannel:
		if set.VirtualChannelCapabilitySet != nil {
			return 8
		}
	case CapabilitySetTypeSound:
		if set.SoundCapabilitySet != nil {
			return 4
		}
	case CapabilitySetTypeMultifragmentUpdate:
		if set.MultifragmentUpdateCapabilitySet != nil {
			return 4
		}
	case CapabilitySetTypeLargePointer:
		if set.LargePointerCapabilitySet != nil {
			return 2
		}
	case CapabilitySetTypeBitmapCodecs:
		if set.BitmapCodecsCapabilitySet != nil {
			size := 1
			for _, bc := range set.BitmapCodecsCapabilitySet.BitmapCodecArray {
				size += 19 + len(bc.CodecProperties)
			}
			return size
		}
	case CapabilitySetTypeSurfaceCommands:
		if set.SurfaceCommandsCapabilitySet != nil {
			return 8
		}
	}
	return 0
}

func appendCapabilityPayload(dst []byte, set *CapabilitySet) []byte {
	switch set.CapabilitySetType {
	case CapabilitySetTypeGeneral:
		if set.GeneralCapabilitySet != nil {
			dst = appendGeneralCapabilityPayload(dst, set.GeneralCapabilitySet)
		}
	case CapabilitySetTypeBitmap:
		if set.BitmapCapabilitySet != nil {
			dst = appendBitmapCapabilityPayload(dst, set.BitmapCapabilitySet)
		}
	case CapabilitySetTypeOrder:
		if set.OrderCapabilitySet != nil {
			dst = appendOrderCapabilityPayload(dst, set.OrderCapabilitySet)
		}
	case CapabilitySetTypeBitmapCache:
		if set.BitmapCacheCapabilitySetRev1 != nil {
			dst = appendBitmapCacheCapabilityPayload(dst, set.BitmapCacheCapabilitySetRev1)
		}
	case CapabilitySetTypePointer:
		if set.PointerCapabilitySet != nil {
			dst = appendPointerCapabilityPayload(dst, set.PointerCapabilitySet)
		}
	case CapabilitySetTypeInput:
		if set.InputCapabilitySet != nil {
			dst = appendInputCapabilityPayload(dst, set.InputCapabilitySet)
		}
	case CapabilitySetTypeBrush:
		if set.BrushCapabilitySet != nil {
			dst = appendBrushCapabilityPayload(dst, set.BrushCapabilitySet)
		}
	case CapabilitySetTypeGlyphCache:
		if set.GlyphCacheCapabilitySet != nil {
			dst = appendGlyphCacheCapabilityPayload(dst, set.GlyphCacheCapabilitySet)
		}
	case CapabilitySetTypeOffscreenBitmapCache:
		if set.OffscreenBitmapCacheCapabilitySet != nil {
			dst = appendOffscreenBitmapCacheCapabilityPayload(dst, set.OffscreenBitmapCacheCapabilitySet)
		}
	case CapabilitySetTypeVirtualChannel:
		if set.VirtualChannelCapabilitySet != nil {
			dst = appendVirtualChannelCapabilityPayload(dst, set.VirtualChannelCapabilitySet)
		}
	case CapabilitySetTypeSound:
		if set.SoundCapabilitySet != nil {
			dst = appendSoundCapabilityPayload(dst, set.SoundCapabilitySet)
		}
	case CapabilitySetTypeMultifragmentUpdate:
		if set.MultifragmentUpdateCapabilitySet != nil {
			dst = appendMultifragmentUpdateCapabilityPayload(dst, set.MultifragmentUpdateCapabilitySet)
		}
	case CapabilitySetTypeLargePointer:
		if set.LargePointerCapabilitySet != nil {
			dst = appendLargePointerCapabilityPayload(dst, set.LargePointerCapabilitySet)
		}
	case CapabilitySetTypeBitmapCodecs:
		if set.BitmapCodecsCapabilitySet != nil {
			dst = appendBitmapCodecsCapabilityPayload(dst, set.BitmapCodecsCapabilitySet)
		}
	case CapabilitySetTypeSurfaceCommands:
		if set.SurfaceCommandsCapabilitySet != nil {
			dst = appendSurfaceCommandsCapabilityPayload(dst, set.SurfaceCommandsCapabilitySet)
		}
	}
	return dst
}

func appendGeneralCapabilityPayload(dst []byte, s *GeneralCapabilitySet) []byte {
	var out [20]byte
	le := binary.LittleEndian
	le.PutUint16(out[0:2], s.OSMajorType)
	le.PutUint16(out[2:4], s.OSMinorType)
	le.PutUint16(out[4:6], 0x0200) // protocolVersion
	le.PutUint16(out[10:12], s.ExtraFlags)
	out[18] = s.RefreshRectSupport
	out[19] = s.SuppressOutputSupport
	return append(dst, out[:]...)
}

func appendBitmapCapabilityPayload(dst []byte, s *BitmapCapabilitySet) []byte {
	var out [24]byte
	le := binary.LittleEndian
	le.PutUint16(out[0:2], s.PreferredBitsPerPixel)
	le.PutUint16(out[2:4], s.Receive1BitPerPixel)
	le.PutUint16(out[4:6], s.Receive4BitsPerPixel)
	le.PutUint16(out[6:8], s.Receive8BitsPerPixel)
	le.PutUint16(out[8:10], s.DesktopWidth)
	le.PutUint16(out[10:12], s.DesktopHeight)
	le.PutUint16(out[14:16], s.DesktopResizeFlag)
	le.PutUint16(out[16:18], 0x0001) // bitmapCompressionFlag
	out[19] = s.DrawingFlags
	le.PutUint16(out[20:22], 0x0001) // multipleRectangleSupport
	return append(dst, out[:]...)
}

func appendOrderCapabilityPayload(dst []byte, s *OrderCapabilitySet) []byte {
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
	return append(dst, out[:]...)
}

func appendBitmapCacheCapabilityPayload(dst []byte, s *BitmapCacheCapabilitySetRev1) []byte {
	var out [36]byte
	le := binary.LittleEndian
	// out[0:24] padding (zeroed)
	le.PutUint16(out[24:26], s.Cache0Entries)
	le.PutUint16(out[26:28], s.Cache0MaximumCellSize)
	le.PutUint16(out[28:30], s.Cache1Entries)
	le.PutUint16(out[30:32], s.Cache1MaximumCellSize)
	le.PutUint16(out[32:34], s.Cache2Entries)
	le.PutUint16(out[34:36], s.Cache2MaximumCellSize)
	return append(dst, out[:]...)
}

func appendPointerCapabilityPayload(dst []byte, s *PointerCapabilitySet) []byte {
	var out [6]byte
	le := binary.LittleEndian
	le.PutUint16(out[0:2], s.ColorPointerFlag)
	le.PutUint16(out[2:4], s.ColorPointerCacheSize)
	le.PutUint16(out[4:6], s.PointerCacheSize)
	return append(dst, out[:]...)
}

func appendInputCapabilityPayload(dst []byte, s *InputCapabilitySet) []byte {
	var out [84]byte
	le := binary.LittleEndian
	le.PutUint16(out[0:2], s.InputFlags)
	// out[2:4] padding (zeroed)
	le.PutUint32(out[4:8], s.KeyboardLayout)
	le.PutUint32(out[8:12], s.KeyboardType)
	le.PutUint32(out[12:16], s.KeyboardSubType)
	le.PutUint32(out[16:20], s.KeyboardFunctionKey)
	copy(out[20:84], s.ImeFileName[:])
	return append(dst, out[:]...)
}

func appendBrushCapabilityPayload(dst []byte, s *BrushCapabilitySet) []byte {
	var out [4]byte
	binary.LittleEndian.PutUint32(out[:], uint32(s.BrushSupportLevel))
	return append(dst, out[:]...)
}

func appendGlyphCacheCapabilityPayload(dst []byte, s *GlyphCacheCapabilitySet) []byte {
	var out [48]byte
	le := binary.LittleEndian
	for i := range s.GlyphCache {
		le.PutUint16(out[i*4:i*4+2], s.GlyphCache[i].CacheEntries)
		le.PutUint16(out[i*4+2:i*4+4], s.GlyphCache[i].CacheMaximumCellSize)
	}
	le.PutUint32(out[40:44], s.FragCache)
	le.PutUint16(out[44:46], uint16(s.GlyphSupportLevel))
	// out[46:48] padding (zeroed)
	return append(dst, out[:]...)
}

func appendOffscreenBitmapCacheCapabilityPayload(dst []byte, s *OffscreenBitmapCacheCapabilitySet) []byte {
	var out [8]byte
	le := binary.LittleEndian
	le.PutUint32(out[0:4], s.OffscreenSupportLevel)
	le.PutUint16(out[4:6], s.OffscreenCacheSize)
	le.PutUint16(out[6:8], s.OffscreenCacheEntries)
	return append(dst, out[:]...)
}

func appendVirtualChannelCapabilityPayload(dst []byte, s *VirtualChannelCapabilitySet) []byte {
	var out [8]byte
	le := binary.LittleEndian
	le.PutUint32(out[0:4], s.Flags)
	le.PutUint32(out[4:8], s.VCChunkSize)
	return append(dst, out[:]...)
}

func appendSoundCapabilityPayload(dst []byte, s *SoundCapabilitySet) []byte {
	var out [4]byte
	binary.LittleEndian.PutUint16(out[0:2], s.SoundFlags)
	// out[2:4] padding (zeroed)
	return append(dst, out[:]...)
}

func appendMultifragmentUpdateCapabilityPayload(dst []byte, s *MultifragmentUpdateCapabilitySet) []byte {
	var out [4]byte
	binary.LittleEndian.PutUint32(out[:], s.MaxRequestSize)
	return append(dst, out[:]...)
}

func appendLargePointerCapabilityPayload(dst []byte, s *LargePointerCapabilitySet) []byte {
	var out [2]byte
	binary.LittleEndian.PutUint16(out[:], s.LargePointerSupportFlags)
	return append(dst, out[:]...)
}

func appendSurfaceCommandsCapabilityPayload(dst []byte, s *SurfaceCommandsCapabilitySet) []byte {
	var out [8]byte
	binary.LittleEndian.PutUint32(out[0:4], s.CmdFlags)
	// out[4:8] reserved (zeroed)
	return append(dst, out[:]...)
}

func appendBitmapCodecsCapabilityPayload(dst []byte, s *BitmapCodecsCapabilitySet) []byte {
	dst = append(dst, uint8(len(s.BitmapCodecArray))) // #nosec G115
	for _, bc := range s.BitmapCodecArray {
		dst = append(dst, bc.CodecGUID[:]...)
		dst = append(dst, bc.CodecID)
		dst = binary.LittleEndian.AppendUint16(dst, uint16(len(bc.CodecProperties))) // #nosec G115
		dst = append(dst, bc.CodecProperties...)
	}
	return dst
}

// deserializeCapabilitySet decodes one capability set from a bounded byte slice.
func deserializeCapabilitySet(data []byte) (CapabilitySet, int, error) {
	var set CapabilitySet
	if len(data) < 2 {
		if len(data) == 0 {
			return set, 0, io.EOF
		}
		return set, 0, io.ErrUnexpectedEOF
	}
	le := binary.LittleEndian
	set.CapabilitySetType = CapabilitySetType(le.Uint16(data[0:2]))
	if len(data) < 4 {
		return set, 0, io.ErrUnexpectedEOF
	}
	lengthCapability := le.Uint16(data[2:4])
	if lengthCapability < 4 {
		return set, 0, fmt.Errorf("invalid capability length %d", lengthCapability)
	}
	payloadLen := int(lengthCapability - 4)
	remaining := len(data) - 4
	if payloadLen > remaining {
		if remaining > 0 {
			return set, 0, io.ErrUnexpectedEOF
		}
		return set, 0, io.EOF
	}
	payload := data[4 : 4+payloadLen]
	consumed := 4 + payloadLen

	switch set.CapabilitySetType {
	case CapabilitySetTypeGeneral:
		set.GeneralCapabilitySet = &GeneralCapabilitySet{}
		if payloadLen < 20 {
			return set, 0, io.ErrUnexpectedEOF
		}
		set.GeneralCapabilitySet.OSMajorType = le.Uint16(payload[0:2])
		set.GeneralCapabilitySet.OSMinorType = le.Uint16(payload[2:4])
		set.GeneralCapabilitySet.ExtraFlags = le.Uint16(payload[10:12])
		set.GeneralCapabilitySet.RefreshRectSupport = payload[18]
		set.GeneralCapabilitySet.SuppressOutputSupport = payload[19]
	case CapabilitySetTypeBitmap:
		set.BitmapCapabilitySet = &BitmapCapabilitySet{}
		if payloadLen < 24 {
			return set, 0, io.ErrUnexpectedEOF
		}
		set.BitmapCapabilitySet.PreferredBitsPerPixel = le.Uint16(payload[0:2])
		set.BitmapCapabilitySet.Receive1BitPerPixel = le.Uint16(payload[2:4])
		set.BitmapCapabilitySet.Receive4BitsPerPixel = le.Uint16(payload[4:6])
		set.BitmapCapabilitySet.Receive8BitsPerPixel = le.Uint16(payload[6:8])
		set.BitmapCapabilitySet.DesktopWidth = le.Uint16(payload[8:10])
		set.BitmapCapabilitySet.DesktopHeight = le.Uint16(payload[10:12])
		set.BitmapCapabilitySet.DesktopResizeFlag = le.Uint16(payload[14:16])
		set.BitmapCapabilitySet.DrawingFlags = payload[19]
	case CapabilitySetTypeVirtualChannel:
		set.VirtualChannelCapabilitySet = &VirtualChannelCapabilitySet{}
		if payloadLen < 4 {
			return set, 0, io.ErrUnexpectedEOF
		}
		set.VirtualChannelCapabilitySet.Flags = le.Uint32(payload[0:4])
		if payloadLen >= 8 {
			set.VirtualChannelCapabilitySet.VCChunkSize = le.Uint32(payload[4:8])
		} else {
			set.VirtualChannelCapabilitySet.VCChunkSize = 0
		}
	}
	return set, consumed, nil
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
	scratch := make([]byte, 4)
	totalLength, err := readLE16(wire, scratch)
	if err != nil {
		return err
	}
	pdu.ShareControlHeader.TotalLength = totalLength

	capType, err := readLE16(wire, scratch)
	if err != nil {
		return err
	}
	pdu.ShareControlHeader.PDUType = Type(capType)

	capSource, err := readLE16(wire, scratch)
	if err != nil {
		return err
	}
	pdu.ShareControlHeader.PDUSource = capSource

	// Demand Active: ShareID, LengthSourceDescriptor, LengthCombinedCapabilities.
	if pdu.ShareID, err = readLE32(wire, scratch); err != nil {
		return err
	}
	if pdu.LengthSourceDescriptor, err = readLE16(wire, scratch); err != nil {
		return err
	}
	if pdu.LengthCombinedCapabilities, err = readLE16(wire, scratch); err != nil {
		return err
	}

	if pdu.LengthCombinedCapabilities < 4 {
		return fmt.Errorf("invalid lengthCombinedCapabilities %d", pdu.LengthCombinedCapabilities)
	}

	pdu.SourceDescriptor = make([]byte, pdu.LengthSourceDescriptor)
	if _, err = io.ReadFull(wire, pdu.SourceDescriptor); err != nil {
		return err
	}

	if pdu.NumberCapabilities, err = readLE16(wire, scratch); err != nil {
		return err
	}
	if pdu.pad2Octets, err = readLE16(wire, scratch); err != nil {
		return err
	}

	maxCaps := int(pdu.LengthCombinedCapabilities-4) / 4
	if int(pdu.NumberCapabilities) > maxCaps {
		return fmt.Errorf("numberCapabilities %d exceeds lengthCombinedCapabilities %d",
			pdu.NumberCapabilities, pdu.LengthCombinedCapabilities)
	}

	capPayloadLen := int(pdu.LengthCombinedCapabilities - 4)
	var capStack [512]byte
	var capBuf []byte
	if capPayloadLen <= len(capStack) {
		capBuf = capStack[:capPayloadLen]
	} else {
		capBuf = make([]byte, capPayloadLen)
	}
	if _, err = io.ReadFull(wire, capBuf); err != nil {
		return err
	}

	pdu.CapabilitySets = make([]CapabilitySet, 0, pdu.NumberCapabilities)

	for i := uint16(0); i < pdu.NumberCapabilities; i++ {
		capabilitySet, consumed, err := deserializeCapabilitySet(capBuf)
		if err != nil {
			return err
		}
		capBuf = capBuf[consumed:]
		pdu.CapabilitySets = append(pdu.CapabilitySets, capabilitySet)
	}

	if pdu.SessionId, err = readLE32(wire, scratch); err != nil {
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
	capsSize := 0
	for i := range pdu.CapabilitySets {
		capsSize += 4 + capabilityPayloadSize(&pdu.CapabilitySets[i])
	}

	lengthSourceDescriptor := uint16(len(pdu.SourceDescriptor)) // #nosec G115
	lengthCombinedCapabilities := uint16(4 + capsSize)          // #nosec G115

	pdu.ShareControlHeader.PDUType = TypeConfirmActive
	pdu.ShareControlHeader.TotalLength = 6 + 4 + 2 + 2 + 2 + lengthSourceDescriptor + lengthCombinedCapabilities

	le := binary.LittleEndian
	buf := make([]byte, 0, int(pdu.ShareControlHeader.TotalLength))

	buf = le.AppendUint16(buf, pdu.ShareControlHeader.TotalLength)
	buf = le.AppendUint16(buf, uint16(pdu.ShareControlHeader.PDUType))
	buf = le.AppendUint16(buf, pdu.ShareControlHeader.PDUSource)
	buf = le.AppendUint32(buf, pdu.ShareID)
	buf = le.AppendUint16(buf, 0x03EA) // originatorID
	buf = le.AppendUint16(buf, lengthSourceDescriptor)
	buf = le.AppendUint16(buf, lengthCombinedCapabilities)

	buf = append(buf, pdu.SourceDescriptor...)

	buf = le.AppendUint16(buf, uint16(len(pdu.CapabilitySets))) // #nosec G115
	buf = le.AppendUint16(buf, uint16(0))                       // padding

	for i := range pdu.CapabilitySets {
		set := &pdu.CapabilitySets[i]
		buf = le.AppendUint16(buf, uint16(set.CapabilitySetType))
		buf = le.AppendUint16(buf, uint16(4+capabilityPayloadSize(set))) // #nosec G115
		buf = appendCapabilityPayload(buf, set)
	}

	return buf
}
