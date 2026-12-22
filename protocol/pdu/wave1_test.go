package pdu

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestCorrelationInfoAndResponseFlags(t *testing.T) {
	var ci CorrelationInfo
	id := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 14, 15, 16, 17}
	if err := ci.SetCorrelationID(id); err != nil {
		t.Fatalf("SetCorrelationID: %v", err)
	}
	id[1] = 0xFF // mutating caller slice must not affect stored ID
	raw := ci.Serialize()
	if raw[4] != 1 || raw[5] != 2 {
		t.Fatalf("serialized correlation ID not persisted or aliased: %x", raw[4:20])
	}

	flags := NegotiationResponseFlagECDBSupported | NegotiationResponseFlagGFXSupported | NegotiationResponseFlagAdminModeSupported | NegotiationResponseFlagAuthModeSupported
	got := flags.String()
	for _, want := range []string{
		"EXTENDED_CLIENT_DATA_SUPPORTED",
		"DYNVC_GFX_PROTOCOL_SUPPORTED",
		"RESTRICTED_ADMIN_MODE_SUPPORTED",
		"REDIRECTED_AUTHENTICATION_MODE_SUPPORTED",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("flags.String() = %q, missing %q", got, want)
		}
	}
}

func TestPasswordSpacesPreserved(t *testing.T) {
	pkt := ClientInfoPacket{
		Domain:   " dom ",
		Username: " usr ",
		Password: " pw with spaces ",
	}
	raw := pkt.Serialize()
	cbDomain := binary.LittleEndian.Uint16(raw[8:10])
	cbUser := binary.LittleEndian.Uint16(raw[10:12])
	cbPass := binary.LittleEndian.Uint16(raw[12:14])
	if cbDomain != uint16(len("dom")*2) {
		t.Fatalf("cbDomain = %d, want %d", cbDomain, len("dom")*2)
	}
	if cbUser != uint16(len("usr")*2) {
		t.Fatalf("cbUser = %d, want %d", cbUser, len("usr")*2)
	}
	if cbPass != uint16(len(" pw with spaces ")*2) {
		t.Fatalf("cbPassword = %d, want %d (spaces must not be trimmed)", cbPass, len(" pw with spaces ")*2)
	}
}

func TestNilGuardsAndNetworkChannelCount(t *testing.T) {
	var cs CapabilitySet
	cs.CapabilitySetType = CapabilitySetTypeGeneral
	if raw := cs.Serialize(); len(raw) != 4 {
		t.Fatalf("nil GeneralCapabilitySet serialized to %d bytes, want 4", len(raw))
	}

	var ud ClientUserDataSet
	if raw := ud.Serialize(); len(raw) != 0 {
		t.Fatalf("empty ClientUserDataSet serialized to %d bytes, want 0", len(raw))
	}

	cnd := ClientNetworkData{
		ChannelCount:    99,
		ChannelDefArray: []ChannelDefinitionStructure{{Options: 1}, {Options: 2}},
	}
	raw := cnd.Serialize()
	if got := binary.LittleEndian.Uint32(raw[4:8]); got != 2 {
		t.Fatalf("ChannelCount = %d, want 2", got)
	}

	var d Data
	d.ShareDataHeader.PDUType2 = Type2Synchronize
	if out := d.Serialize(); len(out) != 18 {
		t.Fatalf("nil SynchronizePDUData serialized to %d bytes, want 18", len(out))
	}
}

func TestServerUserDataSkipsUnknownAndBoundsBlocks(t *testing.T) {
	var buf bytes.Buffer
	// SC_CORE with extra 4 unknown bytes (dataLen = 20 -> payload 16)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0x0C01))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(20))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0x00080004))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0xDEADBEEF)) // extra field

	// Unknown block SC_MULTITRANSPORT (0x0C0A)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0x0C0A))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(8))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0x11223344))

	// SC_NET with 1 channel + 2-byte padding
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0x0C03))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(12))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1003))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1004))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))

	var sud ServerUserData
	if err := sud.Deserialize(&buf); err != nil {
		t.Fatalf("ServerUserData.Deserialize: %v", err)
	}
	if sud.ServerCoreData == nil || sud.ServerCoreData.Version != 0x00080004 {
		t.Fatalf("unexpected ServerCoreData: %+v", sud.ServerCoreData)
	}
	if sud.ServerNetworkData == nil || len(sud.ServerNetworkData.ChannelIdArray) != 1 || sud.ServerNetworkData.ChannelIdArray[0] != 1004 {
		t.Fatalf("unexpected ServerNetworkData: %+v", sud.ServerNetworkData)
	}

	// Malformed SC_NET with ChannelCount exceeding block payload must fail before allocating.
	buf.Reset()
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0x0C03))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(8))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1003))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(500))
	if err := (&ServerUserData{}).Deserialize(&buf); err == nil {
		t.Fatal("ServerUserData.Deserialize accepted excessive ChannelCount")
	}
}

func TestServerDemandActiveLengthValidation(t *testing.T) {
	var buf bytes.Buffer
	sch := ShareControlHeader{TotalLength: 30, PDUType: TypeDemandActive, PDUSource: 1002}
	buf.Write(sch.Serialize())
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1)) // ShareID
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // LengthSourceDescriptor
	_ = binary.Write(&buf, binary.LittleEndian, uint16(4)) // LengthCombinedCapabilities
	_ = binary.Write(&buf, binary.LittleEndian, uint16(5)) // NumberCapabilities (too big for 0 cap bytes)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // pad2Octets
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0)) // SessionId
	var sda ServerDemandActive
	if err := sda.Deserialize(&buf); err == nil {
		t.Fatal("ServerDemandActive.Deserialize accepted NumberCapabilities exceeding LengthCombinedCapabilities")
	}
}
