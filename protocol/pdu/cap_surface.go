package pdu

import (
	"encoding/binary"
)

// MultifragmentUpdateCapabilitySet represents the Multifragment Update Capability Set (MS-RDPBCGR 2.2.7.2.6).
type MultifragmentUpdateCapabilitySet struct {
	MaxRequestSize uint32
}

// NewMultifragmentUpdateCapabilitySet creates a Multifragment Update Capability Set with default values.
func NewMultifragmentUpdateCapabilitySet() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType:                CapabilitySetTypeMultifragmentUpdate,
		MultifragmentUpdateCapabilitySet: &MultifragmentUpdateCapabilitySet{},
	}
}

// Serialize encodes the capability set to wire format.
func (s *MultifragmentUpdateCapabilitySet) Serialize() []byte {
	var out [4]byte
	binary.LittleEndian.PutUint32(out[:], s.MaxRequestSize)
	return out[:]
}

// SurfaceCommandsCapabilitySet represents the Surface Commands Capability Set (MS-RDPBCGR 2.2.7.2.9).
type SurfaceCommandsCapabilitySet struct {
	CmdFlags uint32
}

// Surface command flags (MS-RDPBCGR 2.2.7.2.9).
const (
	// SurfCmdSetSurfaceBits indicates support for Set Surface Bits Command.
	SurfCmdSetSurfaceBits uint32 = 0x00000002
	// SurfCmdFrameMarker indicates support for Frame Marker Command.
	SurfCmdFrameMarker uint32 = 0x00000010
	// SurfCmdStreamSurfBits indicates support for Stream Surface Bits Command.
	SurfCmdStreamSurfBits uint32 = 0x00000040
)

// NewSurfaceCommandsCapabilitySet creates a Surface Commands Capability Set with default values.
func NewSurfaceCommandsCapabilitySet() CapabilitySet {
	return CapabilitySet{
		CapabilitySetType: CapabilitySetTypeSurfaceCommands,
		SurfaceCommandsCapabilitySet: &SurfaceCommandsCapabilitySet{
			CmdFlags: SurfCmdSetSurfaceBits | SurfCmdFrameMarker | SurfCmdStreamSurfBits,
		},
	}
}

// Serialize encodes the capability set to wire format.
func (s *SurfaceCommandsCapabilitySet) Serialize() []byte {
	var out [8]byte
	binary.LittleEndian.PutUint32(out[0:4], s.CmdFlags)
	// out[4:8] reserved (zeroed)
	return out[:]
}

// BitmapCodec represents a bitmap codec entry (MS-RDPBCGR 2.2.7.2.10.1).
type BitmapCodec struct {
	CodecGUID       [16]byte
	CodecID         uint8
	CodecProperties []byte
}

// BitmapCodecsCapabilitySet represents the Bitmap Codecs Capability Set (MS-RDPBCGR 2.2.7.2.10).
type BitmapCodecsCapabilitySet struct {
	BitmapCodecArray []BitmapCodec
}

var nsCodecGUID = [16]byte{
	0xB9, 0x1B, 0x8D, 0xCA, 0x0F, 0x00, 0x4F, 0x15,
	0x58, 0x9F, 0xAE, 0x2D, 0x1A, 0x87, 0xE2, 0xD6,
}

// NSCodecGUID is the GUID for NSCodec (CA8D1BB9-000F-154F-589F-AE2D1A87E2D6).
// Stored in little-endian format as per MS-RDPBCGR. Treat as read-only.
var NSCodecGUID = nsCodecGUID

// NSCodecCapabilitySet represents the NSCodec-specific properties
type NSCodecCapabilitySet struct {
	FAllowDynamicFidelity uint8
	FAllowSubsampling     uint8
	ColorLossLevel        uint8
}

// Serialize encodes the NSCodec properties to wire format.
func (c *NSCodecCapabilitySet) Serialize() []byte {
	return []byte{
		c.FAllowDynamicFidelity,
		c.FAllowSubsampling,
		c.ColorLossLevel,
	}
}

// Serialize encodes the bitmap codec to wire format.
func (c *BitmapCodec) Serialize() []byte {
	out := make([]byte, 19+len(c.CodecProperties))
	copy(out[0:16], c.CodecGUID[:])
	out[16] = c.CodecID
	binary.LittleEndian.PutUint16(out[17:19], uint16(len(c.CodecProperties))) // #nosec G115
	copy(out[19:], c.CodecProperties)
	return out
}

// Serialize encodes the capability set to wire format.
func (s *BitmapCodecsCapabilitySet) Serialize() []byte {
	size := 1
	for _, bc := range s.BitmapCodecArray {
		size += 19 + len(bc.CodecProperties)
	}
	out := make([]byte, 0, size)
	out = append(out, uint8(len(s.BitmapCodecArray))) // #nosec G115
	for _, bc := range s.BitmapCodecArray {
		out = append(out, bc.CodecGUID[:]...)
		out = append(out, bc.CodecID)
		out = binary.LittleEndian.AppendUint16(out, uint16(len(bc.CodecProperties))) // #nosec G115
		out = append(out, bc.CodecProperties...)
	}
	return out
}

var remoteFXGUID = [16]byte{
	0x12, 0x2F, 0x77, 0x76, 0x72, 0xBD, 0x63, 0x44,
	0xAF, 0xB3, 0xB7, 0x3C, 0x9C, 0x6F, 0x78, 0x86,
}

var remoteFXImageGUID = [16]byte{
	0xD4, 0xCC, 0x44, 0x27, 0x8A, 0x9D, 0x74, 0x4E,
	0x80, 0x3C, 0x0E, 0xCB, 0xEE, 0xA1, 0x9C, 0x54,
}

// RemoteFXGUID is the GUID for RemoteFX (76772F12-BD72-4463-AFB3-B73C9C6F7886),
// CODEC_GUID_REMOTEFX per MS-RDPBCGR 2.2.7.2.10.1 / MS-RDPRFX 2.2.1.1.
// Stored in little-endian wire format. Treat as read-only.
var RemoteFXGUID = remoteFXGUID

// RemoteFXImageGUID is the GUID for RemoteFX-Image (2744CCD4-9D8A-4E74-803C-0ECBEEA19C54),
// CODEC_GUID_IMAGE_REMOTEFX. Stored in little-endian wire format. Treat as read-only.
var RemoteFXImageGUID = remoteFXImageGUID

// MS-RDPRFX 2.2.1.1 client capability constants.
const (
	rfxCaptureNonCAC  uint32 = 0x00000001 // CARDP_CAPS_CAPTURE_NON_CAC
	rfxBlockCaps      uint16 = 0xCBC0     // CBY_CAPS
	rfxBlockCapset    uint16 = 0xCBC1     // CBY_CAPSET
	rfxCapsetType     uint16 = 0xCFC0     // CLY_CAPSET
	rfxVersion10      uint16 = 0x0100     // CLW_VERSION_1_0
	rfxTileSize64     uint16 = 0x0040     // CT_TILE_64x64
	rfxColConvICT     uint8  = 0x01       // CLW_COL_CONV_ICT
	rfxTransformDWT53 uint8  = 0x01       // CLW_XFORM_DWT_53_A
	rfxEntropyRLGR1   uint8  = 0x01       // CLW_ENTROPY_RLGR1
	rfxEntropyRLGR3   uint8  = 0x04       // CLW_ENTROPY_RLGR3
)

// RFXClientCapsContainer encodes the 49-byte TS_RFX_CLNT_CAPS_CONTAINER
// (MS-RDPRFX 2.2.1.1) advertising RLGR1 and RLGR3, 64×64 tiles, YCbCr ICT,
// DWT 5/3, and both video & image modes (flags=0x00).
func RFXClientCapsContainer() []byte {
	const (
		containerLen = 49 // 12 (container) + 8 (TS_RFX_CAPS) + 13 (TS_RFX_CAPSET) + 2*8 (TS_RFX_ICAP)
		capsLen      = 37
		capsBlockLen = 8 // MS-RDPRFX 2.2.1.1.1: TS_RFX_CAPS.blockLen is header-only (8 bytes)
		capsetLen    = 29
		icapLen      = 8
	)
	le := binary.LittleEndian
	b := make([]byte, 0, containerLen)
	// TS_RFX_CLNT_CAPS_CONTAINER (12 bytes)
	b = le.AppendUint32(b, containerLen)
	b = le.AppendUint32(b, rfxCaptureNonCAC)
	b = le.AppendUint32(b, capsLen)
	// TS_RFX_CAPS (8 bytes)
	b = le.AppendUint16(b, rfxBlockCaps)
	b = le.AppendUint32(b, capsBlockLen)
	b = le.AppendUint16(b, 1) // numCapsets
	// TS_RFX_CAPSET (13 bytes header)
	b = le.AppendUint16(b, rfxBlockCapset)
	b = le.AppendUint32(b, capsetLen)
	b = append(b, 0x01) // codecId (MUST be 0x01)
	b = le.AppendUint16(b, rfxCapsetType)
	b = le.AppendUint16(b, 2) // numIcaps (RLGR1 + RLGR3)
	b = le.AppendUint16(b, icapLen)
	// TS_RFX_ICAP[0]: RLGR1 (8 bytes)
	b = le.AppendUint16(b, rfxVersion10)
	b = le.AppendUint16(b, rfxTileSize64)
	b = append(b, 0x00, rfxColConvICT, rfxTransformDWT53, rfxEntropyRLGR1)
	// TS_RFX_ICAP[1]: RLGR3 (8 bytes)
	b = le.AppendUint16(b, rfxVersion10)
	b = le.AppendUint16(b, rfxTileSize64)
	b = append(b, 0x00, rfxColConvICT, rfxTransformDWT53, rfxEntropyRLGR3)
	return b
}

// NewBitmapCodecsWithRFXCapabilitySet creates a capability set advertising NSCodec + RemoteFX.
func NewBitmapCodecsWithRFXCapabilitySet() CapabilitySet {
	nscodecProps := NSCodecCapabilitySet{
		FAllowDynamicFidelity: 1,
		FAllowSubsampling:     1,
		ColorLossLevel:        1,
	}

	return CapabilitySet{
		CapabilitySetType: CapabilitySetTypeBitmapCodecs,
		BitmapCodecsCapabilitySet: &BitmapCodecsCapabilitySet{
			BitmapCodecArray: []BitmapCodec{
				{
					CodecGUID:       nsCodecGUID,
					CodecID:         1,
					CodecProperties: nscodecProps.Serialize(),
				},
				{
					CodecGUID:       remoteFXGUID,
					CodecID:         2,
					CodecProperties: RFXClientCapsContainer(),
				},
			},
		},
	}
}
