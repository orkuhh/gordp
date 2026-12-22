package drdynvc

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestCapsPDUDeserializeValidatesCmd(t *testing.T) {
	valid := (&CapsPDU{Version: CapsVersion2}).Serialize()
	var got CapsPDU
	if err := got.Deserialize(bytes.NewReader(valid)); err != nil {
		t.Fatalf("CapsPDU.Deserialize(valid): %v", err)
	}
	if got.Version != CapsVersion2 {
		t.Fatalf("Version = %d, want %d", got.Version, CapsVersion2)
	}

	bad := []byte{(CmdCreate << 4), 0x00, 0x02, 0x00}
	if err := (&CapsPDU{}).Deserialize(bytes.NewReader(bad)); err == nil {
		t.Fatal("CapsPDU.Deserialize accepted non-capability command")
	}
}

func TestCreateResponsePDUSerialize(t *testing.T) {
	tests := []struct {
		name       string
		cbChID     uint8
		channelID  uint32
		wantCbChID uint8
		wantLen    int
	}{
		{"1byte_ok", 0, 0x42, 0, 6},
		{"1byte_promotes_overflow", 0, 0x100, 2, 9},
		{"2byte_ok", 1, 0x1234, 1, 7},
		{"2byte_promotes_overflow", 1, 0x10000, 2, 9},
		{"reserved_3_becomes_2", 3, 7, 2, 9},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := CreateResponsePDU{ChannelID: tc.channelID, CreationCode: CreateResultOK}
			raw := resp.Serialize(tc.cbChID)
			if len(raw) != tc.wantLen {
				t.Fatalf("len = %d, want %d (%x)", len(raw), tc.wantLen, raw)
			}
			cmd, cb, rem, err := ParsePDU(raw)
			if err != nil {
				t.Fatalf("ParsePDU: %v", err)
			}
			if cmd != CmdCreate || cb != tc.wantCbChID {
				t.Fatalf("header = (cmd=%d, cb=%d), want (%d, %d)", cmd, cb, CmdCreate, tc.wantCbChID)
			}
			chID, rem, err := ReadChannelID(rem, cb)
			if err != nil {
				t.Fatalf("ReadChannelID: %v", err)
			}
			if chID != tc.channelID {
				t.Fatalf("channelID = %#x, want %#x", chID, tc.channelID)
			}
			if len(rem) != 4 || binary.LittleEndian.Uint32(rem) != CreateResultOK {
				t.Fatalf("unexpected creation code bytes: %x", rem)
			}
		})
	}
}

func TestDataPDUAndParseErrors(t *testing.T) {
	if _, _, _, err := ParsePDU(nil); err == nil {
		t.Fatal("ParsePDU accepted empty slice")
	}
	if _, _, err := ReadChannelID([]byte{0x01, 0x02, 0x03, 0x04}, 3); err == nil {
		t.Fatal("ReadChannelID accepted reserved selector 3")
	}
	d := DataPDU{ChannelID: 0x010203, Data: []byte("hi")}
	raw := d.Serialize()
	cmd, cb, rem, err := ParsePDU(raw)
	if err != nil || cmd != CmdData || cb != 2 {
		t.Fatalf("ParsePDU = (%d, %d, %v)", cmd, cb, err)
	}
	chID, payload, err := ReadChannelID(rem, cb)
	if err != nil || chID != 0x010203 || string(payload) != "hi" {
		t.Fatalf("ReadChannelID = (%#x, %q, %v)", chID, payload, err)
	}
}
