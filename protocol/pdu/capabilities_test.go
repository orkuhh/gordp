package pdu

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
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

func checkGoldenHex(t *testing.T, name string, got []byte, wantHex string) {
	t.Helper()
	want, err := hex.DecodeString(wantHex)
	if err != nil {
		t.Fatalf("%s: bad golden hex: %v", name, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s = %x, want %x", name, got, want)
	}
}

func TestClientConfirmActiveGoldenBytes(t *testing.T) {
	def := NewClientConfirmActive(0x1234, 0x5678, 1920, 1080)
	checkGoldenHex(t, "default", def.Serialize(),
		"9a011300785634120000ea0306008401676f2d7264700d000000010018000a0000000002000000000504000000000000010102001c00200001000100010080073804000001000100000a01000000030058000000000000000000000000000000000000000000010014000000010000000a00000000000000000000000000000000000000000000000000000000000000000000000000000000000084030000000000000000000400280000000000000000000000000000000000000000000000000000000000000000000000000008000a000100640064000d005800350000000904000004000000000000000c000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000f000800000000001000340000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000011000c00000000000000000014000c0000000000803f00000c000800000000001a000800000000001b0006000300")

	rfx := NewClientConfirmActive(0x1234, 0x5678, 1920, 1080)
	rfx.CapabilitySets = append(rfx.CapabilitySets,
		NewSurfaceCommandsCapabilitySet(),
		NewBitmapCodecsWithRFXCapabilitySet(),
	)
	checkGoldenHex(t, "rfx", rfx.Serialize(),
		"05021300785634120000ea030600ef01676f2d7264700f000000010018000a0000000002000000000504000000000000010102001c00200001000100010080073804000001000100000a01000000030058000000000000000000000000000000000000000000010014000000010000000a00000000000000000000000000000000000000000000000000000000000000000000000000000000000084030000000000000000000400280000000000000000000000000000000000000000000000000000000000000000000000000008000a000100640064000d005800350000000904000004000000000000000c000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000f000800000000001000340000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000011000c00000000000000000014000c0000000000803f00000c000800000000001a000800000000001b00060003001c000c0052000000000000001d005f0002b91b8dca0f004f15589fae2d1a87e2d6010300010101122f777672bd6344afb3b73c9c6f7886023100310000000100000025000000c0cb080000000100c1cb1d00000001c0cf0200080000014000000101010001400000010104")
}

func TestCapabilitySetGoldenBytes(t *testing.T) {
	cases := []struct {
		name string
		set  CapabilitySet
		want string
	}{
		{"general", NewGeneralCapabilitySet(), "010018000a00000000020000000005040000000000000101"},
		{"bitmap", NewBitmapCapabilitySet(1920, 1080), "02001c00200001000100010080073804000001000100000a01000000"},
		{"order", NewOrderCapabilitySet(), "030058000000000000000000000000000000000000000000010014000000010000000a0000000000000000000000000000000000000000000000000000000000000000000000000000000000008403000000000000000000"},
		{"cache", NewBitmapCacheCapabilitySetRev1(), "04002800000000000000000000000000000000000000000000000000000000000000000000000000"},
		{"pointer", NewPointerCapabilitySet(), "08000a00010064006400"},
		{"input", NewInputCapabilitySet(), "0d005800350000000904000004000000000000000c00000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000"},
		{"brush", NewBrushCapabilitySet(), "0f00080000000000"},
		{"glyph", NewGlyphCacheCapabilitySet(), "10003400000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000"},
		{"offscreen", NewOffscreenBitmapCacheCapabilitySet(), "11000c000000000000000000"},
		{"virtual", NewVirtualChannelCapabilitySet(), "14000c0000000000803f0000"},
		{"sound", NewSoundCapabilitySet(), "0c00080000000000"},
		{"multifrag", NewMultifragmentUpdateCapabilitySet(), "1a00080000000000"},
		{"largepointer", NewLargePointerCapabilitySet(), "1b0006000300"},
		{"surface", NewSurfaceCommandsCapabilitySet(), "1c000c005200000000000000"},
		{"bitmapcodecs", NewBitmapCodecsWithRFXCapabilitySet(), "1d005f0002b91b8dca0f004f15589fae2d1a87e2d6010300010101122f777672bd6344afb3b73c9c6f7886023100310000000100000025000000c0cb080000000100c1cb1d00000001c0cf0200080000014000000101010001400000010104"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkGoldenHex(t, tc.name, tc.set.Serialize(), tc.want)
		})
	}
}

func buildServerDemandActiveWire() []byte {
	sets := []CapabilitySet{
		NewGeneralCapabilitySet(),
		NewBitmapCapabilitySet(1920, 1080),
		NewOrderCapabilitySet(),
		NewVirtualChannelCapabilitySet(),
		NewPointerCapabilitySet(),
		NewSurfaceCommandsCapabilitySet(),
		NewBitmapCodecsWithRFXCapabilitySet(),
	}
	var capBuf bytes.Buffer
	for _, set := range sets {
		capBuf.Write(set.Serialize())
	}
	capSize := capBuf.Len()
	source := []byte(projectName)
	lengthCombined := uint16(4 + capSize) // #nosec G115

	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(18+len(source)+int(lengthCombined))) // TotalLength
	_ = binary.Write(&buf, binary.LittleEndian, TypeDemandActive)                           // PDUType
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0x4321))                             // PDUSource
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0x1000))                             // ShareID
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(source)))                        // LengthSourceDescriptor
	_ = binary.Write(&buf, binary.LittleEndian, lengthCombined)                             // LengthCombinedCapabilities
	buf.Write(source)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(sets))) // NumberCapabilities
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))         // pad2Octets
	buf.Write(capBuf.Bytes())
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0xdeadbeef)) // SessionId
	return buf.Bytes()
}

func BenchmarkCapabilitySetSerialize(b *testing.B) {
	set := NewBitmapCapabilitySet(1920, 1080)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = set.Serialize()
	}
}

func BenchmarkClientConfirmActiveSerialize(b *testing.B) {
	pdu := NewClientConfirmActive(0x1234, 0x5678, 1920, 1080)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = pdu.Serialize()
	}
}

func BenchmarkServerDemandActiveDeserialize(b *testing.B) {
	data := buildServerDemandActiveWire()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var pdu ServerDemandActive
		if err := pdu.Deserialize(bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}
