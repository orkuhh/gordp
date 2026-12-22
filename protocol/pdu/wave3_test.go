package pdu

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestErrorInfoStringAndDeserialize(t *testing.T) {
	var raw [4]byte
	binary.LittleEndian.PutUint32(raw[:], 0x00000005)
	var p ErrorInfoPDUData
	if err := p.Deserialize(bytes.NewReader(raw[:])); err != nil {
		t.Fatalf("Deserialize: %v", err)
	}
	if got := p.String(); !strings.HasPrefix(got, "0x00000005 (") || !strings.Contains(got, "ERRINFO_DISCONNECTED_BY_OTHERCONNECTION") {
		t.Fatalf("String(0x5) = %q", got)
	}
	if got := (&ErrorInfoPDUData{ErrorInfo: 0x0000000C}).String(); !strings.Contains(got, "ERRINFO_LOGOFF_BY_USER") {
		t.Fatalf("String(0xC) = %q", got)
	}
	if got := (&ErrorInfoPDUData{ErrorInfo: 0xDEADBEEF}).String(); got != "0xdeadbeef" {
		t.Fatalf("String(unknown) = %q, want 0xdeadbeef", got)
	}
}

func TestClientMonitorDataAndUserDataSet(t *testing.T) {
	md := &ClientMonitorData{
		Monitors: []MonitorDef{
			{Left: 0, Top: 0, Right: 1919, Bottom: 1079, Flags: MonitorDefPrimary},
			{Left: 1920, Top: 0, Right: 3839, Bottom: 1079, Flags: 0},
		},
	}
	raw := md.Serialize()
	const wantLen = 12 + 2*20
	if len(raw) != wantLen {
		t.Fatalf("len = %d, want %d", len(raw), wantLen)
	}
	le := binary.LittleEndian
	if le.Uint16(raw[0:2]) != 0xC005 || le.Uint16(raw[2:4]) != wantLen || le.Uint32(raw[8:12]) != 2 {
		t.Fatalf("unexpected CS_MONITOR header: %x", raw[:12])
	}
	if le.Uint32(raw[28:32]) != MonitorDefPrimary {
		t.Fatalf("monitor 0 flags = %d, want %d", le.Uint32(raw[28:32]), MonitorDefPrimary)
	}

	ud := ClientUserDataSet{ClientMonitorData: md}
	if !bytes.Equal(ud.Serialize(), raw) {
		t.Fatal("ClientUserDataSet did not include ClientMonitorData")
	}
}

func TestNegotiationFailureCodeAndGUIDSafety(t *testing.T) {
	origMapVal := NegotiationFailureCodeMap[NegotiationFailureCodeSSLRequired]
	NegotiationFailureCodeMap[NegotiationFailureCodeSSLRequired] = "MUTATED"
	defer func() { NegotiationFailureCodeMap[NegotiationFailureCodeSSLRequired] = origMapVal }()
	if got := NegotiationFailureCodeSSLRequired.String(); got != "SSL_REQUIRED_BY_SERVER" {
		t.Fatalf("NegotiationFailureCode.String affected by map mutation: %q", got)
	}
	if got := NegotiationFailureCode(0xFF).String(); got != "" {
		t.Fatalf("unknown failure code = %q, want empty", got)
	}

	origNS, origRFX := NSCodecGUID, RemoteFXGUID
	NSCodecGUID[0] = 0xFF
	RemoteFXGUID[0] = 0xFF
	defer func() {
		NSCodecGUID = origNS
		RemoteFXGUID = origRFX
	}()
	cs := NewBitmapCodecsWithRFXCapabilitySet()
	codecs := cs.BitmapCodecsCapabilitySet.BitmapCodecArray
	if codecs[0].CodecGUID != origNS || codecs[1].CodecGUID != origRFX {
		t.Fatal("mutating exported GUID vars corrupted NewBitmapCodecsWithRFXCapabilitySet")
	}
}
