package pdu

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestRFXClientCapsContainerByteExact(t *testing.T) {
	got := RFXClientCapsContainer()
	if len(got) != 49 {
		t.Fatalf("RFXClientCapsContainer length = %d, want 49", len(got))
	}
	le := binary.LittleEndian

	// TS_RFX_CLNT_CAPS_CONTAINER (12 bytes)
	if v := le.Uint32(got[0:4]); v != 49 {
		t.Errorf("container.length = %d, want 49", v)
	}
	if v := le.Uint32(got[4:8]); v != 0x00000001 {
		t.Errorf("container.captureFlags = %#x, want 0x1 (CARDP_CAPS_CAPTURE_NON_CAC)", v)
	}
	if v := le.Uint32(got[8:12]); v != 37 {
		t.Errorf("container.capsLength = %d, want 37", v)
	}

	// TS_RFX_CAPS (8 bytes)
	if v := le.Uint16(got[12:14]); v != 0xCBC0 {
		t.Errorf("caps.blockType = %#x, want 0xCBC0 (CBY_CAPS)", v)
	}
	if v := le.Uint32(got[14:18]); v != 8 {
		t.Errorf("caps.blockLen = %d, want 8", v)
	}
	if v := le.Uint16(got[18:20]); v != 1 {
		t.Errorf("caps.numCapsets = %d, want 1", v)
	}

	// TS_RFX_CAPSET (13-byte header + 2 * 8-byte TS_RFX_ICAP = 29 bytes)
	if v := le.Uint16(got[20:22]); v != 0xCBC1 {
		t.Errorf("capset.blockType = %#x, want 0xCBC1 (CBY_CAPSET)", v)
	}
	if v := le.Uint32(got[22:26]); v != 29 {
		t.Errorf("capset.blockLen = %d, want 29", v)
	}
	if got[26] != 0x01 {
		t.Errorf("capset.codecId = %#x, want 0x01", got[26])
	}
	if v := le.Uint16(got[27:29]); v != 0xCFC0 {
		t.Errorf("capset.capsetType = %#x, want 0xCFC0 (CLY_CAPSET)", v)
	}
	if v := le.Uint16(got[29:31]); v != 2 {
		t.Errorf("capset.numIcaps = %d, want 2", v)
	}
	if v := le.Uint16(got[31:33]); v != 8 {
		t.Errorf("capset.icapLen = %d, want 8", v)
	}

	// TS_RFX_ICAP[0] (RLGR1) and TS_RFX_ICAP[1] (RLGR3)
	wantICAP0 := []byte{0x00, 0x01, 0x40, 0x00, 0x00, 0x01, 0x01, 0x01}
	wantICAP1 := []byte{0x00, 0x01, 0x40, 0x00, 0x00, 0x01, 0x01, 0x04}
	if !bytes.Equal(got[33:41], wantICAP0) {
		t.Errorf("icap[0] = %x, want %x", got[33:41], wantICAP0)
	}
	if !bytes.Equal(got[41:49], wantICAP1) {
		t.Errorf("icap[1] = %x, want %x", got[41:49], wantICAP1)
	}
}

func TestNewBitmapCodecsWithRFXCapabilitySet(t *testing.T) {
	cs := NewBitmapCodecsWithRFXCapabilitySet()
	if cs.CapabilitySetType != CapabilitySetTypeBitmapCodecs || cs.BitmapCodecsCapabilitySet == nil {
		t.Fatalf("unexpected capability set: %+v", cs)
	}
	codecs := cs.BitmapCodecsCapabilitySet.BitmapCodecArray
	if len(codecs) != 2 {
		t.Fatalf("len(codecs) = %d, want 2", len(codecs))
	}

	// Codec 0: NSCodec with ColorLossLevel=1 (crisp text fallback).
	if codecs[0].CodecGUID != NSCodecGUID || codecs[0].CodecID != 1 {
		t.Errorf("codec[0] = guid %x id %d, want NSCodec id 1", codecs[0].CodecGUID, codecs[0].CodecID)
	}
	if !bytes.Equal(codecs[0].CodecProperties, []byte{1, 1, 1}) {
		t.Errorf("NSCodec properties = %v, want [1 1 1]", codecs[0].CodecProperties)
	}

	// Codec 1: CODEC_GUID_REMOTEFX (76772F12-BD72-4463-AFB3-B73C9C6F7886) with 49-byte container.
	wantRFXGUID := [16]byte{
		0x12, 0x2F, 0x77, 0x76, 0x72, 0xBD, 0x63, 0x44,
		0xAF, 0xB3, 0xB7, 0x3C, 0x9C, 0x6F, 0x78, 0x86,
	}
	if codecs[1].CodecGUID != wantRFXGUID || codecs[1].CodecID != 2 {
		t.Errorf("codec[1] = guid %x id %d, want RemoteFXGUID id 2", codecs[1].CodecGUID, codecs[1].CodecID)
	}
	if len(codecs[1].CodecProperties) != 49 {
		t.Errorf("RemoteFX properties len = %d, want 49", len(codecs[1].CodecProperties))
	}

	// Wire serialization check: header(4) + count(1) + NSCodec(16+1+2+3=22) + RFX(16+1+2+49=68) = 95 bytes.
	wire := cs.Serialize()
	if len(wire) != 95 {
		t.Fatalf("serialized BitmapCodecsCapabilitySet len = %d, want 95", len(wire))
	}
	if gotLen := binary.LittleEndian.Uint16(wire[2:4]); gotLen != 95 {
		t.Errorf("lengthCapability = %d, want 95", gotLen)
	}
}

func TestGeneralAndBitmapCapabilityHygiene(t *testing.T) {
	gen := NewGeneralCapabilitySet()
	const wantExtra uint16 = 0x0001 | 0x0004 | 0x0400
	if gen.GeneralCapabilitySet.ExtraFlags != wantExtra {
		t.Errorf("General.ExtraFlags = %#04x, want %#04x (no undocumented 0x0080/0x0100 bits)",
			gen.GeneralCapabilitySet.ExtraFlags, wantExtra)
	}
	var roundGen CapabilitySet
	if err := roundGen.Deserialize(bytes.NewReader(gen.Serialize())); err != nil {
		t.Fatalf("General round-trip deserialize: %v", err)
	}
	if roundGen.GeneralCapabilitySet.ExtraFlags != wantExtra || roundGen.GeneralCapabilitySet.SuppressOutputSupport != 1 {
		t.Errorf("General round-trip mismatch: %+v", roundGen.GeneralCapabilitySet)
	}

	bmp := NewBitmapCapabilitySet(1920, 1080)
	const wantDraw = DrawAllowDynamicColorFidelity | DrawAllowSkipAlpha
	if bmp.BitmapCapabilitySet.DrawingFlags != wantDraw {
		t.Errorf("Bitmap.DrawingFlags = %#02x, want %#02x", bmp.BitmapCapabilitySet.DrawingFlags, wantDraw)
	}
	var roundBmp CapabilitySet
	if err := roundBmp.Deserialize(bytes.NewReader(bmp.Serialize())); err != nil {
		t.Fatalf("Bitmap round-trip deserialize: %v", err)
	}
	if roundBmp.BitmapCapabilitySet.DrawingFlags != wantDraw {
		t.Errorf("Bitmap round-trip DrawingFlags = %#02x, want %#02x", roundBmp.BitmapCapabilitySet.DrawingFlags, wantDraw)
	}
}
