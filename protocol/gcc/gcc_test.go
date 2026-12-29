package gcc

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestConferenceCreateRequestGoldenBytes(t *testing.T) {
	cases := []struct {
		name     string
		userData []byte
		want     string
	}{
		{
			name:     "empty",
			userData: nil,
			want:     "000500147c00010e000800100001c0004475636100",
		},
		{
			name:     "8_bytes",
			userData: []byte{0x01, 0x00, 0x08, 0x00, 0x03, 0x00, 0x00, 0x00},
			want:     "000500147c000116000800100001c00044756361080100080003000000",
		},
		{
			name:     "256_bytes",
			userData: make([]byte, 256),
			want: "000500147c0001810e000800100001c000447563618100" +
				"0000000000000000000000000000000000000000000000000000000000000000" +
				"0000000000000000000000000000000000000000000000000000000000000000" +
				"0000000000000000000000000000000000000000000000000000000000000000" +
				"0000000000000000000000000000000000000000000000000000000000000000" +
				"0000000000000000000000000000000000000000000000000000000000000000" +
				"0000000000000000000000000000000000000000000000000000000000000000" +
				"0000000000000000000000000000000000000000000000000000000000000000" +
				"0000000000000000000000000000000000000000000000000000000000000000",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NewConferenceCreateRequest(tc.userData).Serialize()
			want, err := hex.DecodeString(tc.want)
			if err != nil {
				t.Fatalf("bad golden hex: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("Serialize() = %x, want %x", got, want)
			}
		})
	}
}

func TestConferenceCreateRoundtrip(t *testing.T) {
	userData := []byte{0x01, 0x00, 0x08, 0x00, 0x03, 0x00, 0x00, 0x00}
	serialized := NewConferenceCreateRequest(userData).Serialize()
	if len(serialized) == 0 || serialized[0] != 0x00 || !bytes.Contains(serialized, []byte("Duca")) || !bytes.Contains(serialized, userData) {
		t.Fatalf("unexpected serialized request: %x", serialized)
	}

	var resp ConferenceCreateResponse
	if err := resp.Deserialize(bytes.NewReader(buildValidGCCResponse())); err != nil {
		t.Fatalf("Deserialize(valid) = %v", err)
	}
	for _, bad := range [][]byte{{}, {0x00, 0x05}, {0x00, 0x05, 0xFF, 20, 124, 0, 1}} {
		if err := (&ConferenceCreateResponse{}).Deserialize(bytes.NewReader(bad)); err == nil {
			t.Fatalf("Deserialize(%x) expected error", bad)
		}
	}

	// Declared connectDataLen exceeding remaining bytes must fail.
	oversized := buildValidGCCResponse()
	oversized[7] = 0x20
	if err := (&ConferenceCreateResponse{}).Deserialize(bytes.NewReader(oversized)); err == nil {
		t.Fatal("Deserialize accepted connectDataLen exceeding remaining bytes")
	}
	// Declared userDataLen exceeding remaining bytes must fail.
	oversizedUD := buildValidGCCResponse()
	oversizedUD[len(oversizedUD)-1] = 0x10
	if err := (&ConferenceCreateResponse{}).Deserialize(bytes.NewReader(oversizedUD)); err == nil {
		t.Fatal("Deserialize accepted userDataLen exceeding remaining bytes")
	}
	// Request exceeding PER unfragmented length returns nil.
	if got := NewConferenceCreateRequest(make([]byte, 0x3fff)).Serialize(); got != nil {
		t.Fatalf("expected nil for oversized ConferenceCreateRequest, got %d bytes", len(got))
	}
}

func buildValidGCCResponse() []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x00, 0x05, 0x00, 20, 124, 0, 1, 0x0e, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00})
	buf.Write([]byte{'M', 'c', 'D', 'n', 0x00})
	return buf.Bytes()
}

func BenchmarkConferenceCreateRequestSerialize(b *testing.B) {
	req := NewConferenceCreateRequest(bytes.Repeat([]byte{0x00}, 256))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = req.Serialize()
	}
}

func BenchmarkConferenceCreateResponseDeserialize(b *testing.B) {
	data := buildValidGCCResponse()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var resp ConferenceCreateResponse
		_ = resp.Deserialize(bytes.NewReader(data))
	}
}
