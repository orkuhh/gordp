package audio

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestAudioFormatSerializeDeserializeAndString(t *testing.T) {
	in := AudioFormat{
		FormatTag:      WAVE_FORMAT_GSM610,
		Channels:       1,
		SamplesPerSec:  8000,
		AvgBytesPerSec: 1625,
		BlockAlign:     65,
		BitsPerSample:  0,
		ExtraDataSize:  999, // intentionally mismatched; Serialize derives from ExtraData
		ExtraData:      []byte{0x40, 0x01},
	}
	raw := in.Serialize()
	if len(raw) != 20 {
		t.Fatalf("len(Serialize) = %d, want 20", len(raw))
	}
	if got := binary.LittleEndian.Uint16(raw[16:18]); got != 2 {
		t.Fatalf("ExtraDataSize = %d, want 2", got)
	}
	var out AudioFormat
	if err := out.Deserialize(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Deserialize: %v", err)
	}
	if !bytes.Equal(out.ExtraData, in.ExtraData) {
		t.Fatalf("ExtraData = %x, want %x", out.ExtraData, in.ExtraData)
	}
	if !strings.Contains(out.String(), "GSM 6.10") {
		t.Fatalf("String() = %q, want GSM 6.10", out.String())
	}

	// ExtraDataSize exceeding remaining bytes must fail before allocating.
	bad := make([]byte, 18)
	binary.LittleEndian.PutUint16(bad[16:18], 0xffff)
	if err := (&AudioFormat{}).Deserialize(bytes.NewReader(bad)); err == nil {
		t.Fatal("AudioFormat.Deserialize accepted oversized ExtraDataSize")
	}
}

func TestServerAndClientAudioFormats(t *testing.T) {
	// Shorter than 20 bytes must be rejected.
	var saf ServerAudioFormats
	if err := saf.Deserialize(make([]byte, 19)); err == nil {
		t.Fatal("ServerAudioFormats.Deserialize accepted 19-byte buffer")
	}

	// NumFormats exceeding remaining bytes / 18 must fail before allocating.
	hdr := make([]byte, 20)
	binary.LittleEndian.PutUint16(hdr[14:16], 100)
	if err := saf.Deserialize(hdr); err == nil {
		t.Fatal("ServerAudioFormats.Deserialize accepted excessive NumFormats")
	}

	cf := ClientAudioFormats{
		NumFormats: 99, // intentionally wrong; Serialize derives from len(Formats)
		Formats: []AudioFormat{
			{FormatTag: WAVE_FORMAT_PCM, Channels: 2, SamplesPerSec: 44100, BitsPerSample: 16},
		},
	}
	raw := cf.Serialize()
	if got := binary.LittleEndian.Uint16(raw[14:16]); got != 1 {
		t.Fatalf("NumFormats = %d, want 1", got)
	}
	if err := saf.Deserialize(raw); err != nil {
		t.Fatalf("ServerAudioFormats.Deserialize(valid): %v", err)
	}
	if len(saf.Formats) != 1 || saf.Formats[0].FormatTag != WAVE_FORMAT_PCM {
		t.Fatalf("unexpected formats: %+v", saf.Formats)
	}
}

func TestWave2PDUValidation(t *testing.T) {
	var w Wave2PDU
	if err := w.Deserialize(make([]byte, 11)); err == nil {
		t.Fatal("Wave2PDU.Deserialize accepted 11-byte buffer")
	}

	// Bytes 8..12 carry dwAudioTimeStamp (MS-RDPEA), not a payload length:
	// a timestamp larger than the remaining bytes must succeed and preserve
	// the entire trailing audio payload.
	buf := make([]byte, 16)
	const ts = uint32(0x12345678)
	binary.LittleEndian.PutUint32(buf[8:12], ts)
	payload := []byte{0x01, 0x02, 0x03, 0xff}
	copy(buf[12:], payload)
	if err := w.Deserialize(buf); err != nil {
		t.Fatalf("Wave2PDU.Deserialize(large dwAudioTimeStamp): %v", err)
	}
	if w.DataSize != ts {
		t.Fatalf("Wave2PDU.DataSize (dwAudioTimeStamp) = %#x, want %#x", w.DataSize, ts)
	}
	if !bytes.Equal(w.Data, payload) {
		t.Fatalf("Wave2PDU.Data = %x, want %x", w.Data, payload)
	}

	// Header-only PDU (empty payload) sets Data to nil.
	empty := make([]byte, 12)
	binary.LittleEndian.PutUint32(empty[8:12], ts)
	if err := w.Deserialize(empty); err != nil {
		t.Fatalf("Wave2PDU.Deserialize(empty payload): %v", err)
	}
	if w.Data != nil {
		t.Fatalf("Wave2PDU.Data = %x, want nil", w.Data)
	}
}

func TestChannelDefragmenter(t *testing.T) {
	var d ChannelDefragmenter

	// Fragmented valid message.
	if out, ok := d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 6, Flags: ChannelFlagFirst},
		Data:   []byte("abc"),
	}); ok || out != nil {
		t.Fatalf("expected incomplete after first chunk, got (%q, %v)", out, ok)
	}
	out, ok := d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 6, Flags: ChannelFlagLast},
		Data:   []byte("def"),
	})
	if !ok || string(out) != "abcdef" {
		t.Fatalf("reassembled = (%q, %v), want (\"abcdef\", true)", out, ok)
	}

	// Complete chunk resets stale partial state.
	d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 10, Flags: ChannelFlagFirst},
		Data:   []byte("1234"),
	})
	out, ok = d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 2, Flags: ChannelFlagFirst | ChannelFlagLast},
		Data:   []byte("ok"),
	})
	if !ok || string(out) != "ok" {
		t.Fatalf("complete chunk = (%q, %v), want (\"ok\", true)", out, ok)
	}
	if d.buffer.Len() != 0 {
		t.Fatalf("expected buffer reset after IsComplete, got len=%d", d.buffer.Len())
	}

	// Exceeding maxChannelMessageSize is rejected.
	if out, ok := d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: maxChannelMessageSize + 1, Flags: ChannelFlagFirst},
		Data:   []byte("x"),
	}); ok || out != nil {
		t.Fatal("accepted chunk header exceeding maxChannelMessageSize")
	}

	// Exceeding declared totalLen aborts reassembly.
	d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 4, Flags: ChannelFlagFirst},
		Data:   []byte("ab"),
	})
	if out, ok := d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 4, Flags: ChannelFlagLast},
		Data:   []byte("cde"),
	}); ok || out != nil {
		t.Fatal("accepted fragments exceeding totalLen")
	}

	// Short final chunk relative to declared totalLen is dropped.
	d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 5, Flags: ChannelFlagFirst},
		Data:   []byte("ab"),
	})
	if out, ok := d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 5, Flags: ChannelFlagLast},
		Data:   []byte("cd"),
	}); ok || out != nil {
		t.Fatal("accepted fragments shorter than totalLen")
	}

	// Single-chunk complete PDU with declared Length > len(Data) is rejected
	// and resets stale partial state.
	d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 10, Flags: ChannelFlagFirst},
		Data:   []byte("1234"),
	})
	if out, ok := d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 10, Flags: ChannelFlagFirst | ChannelFlagLast},
		Data:   []byte("short"),
	}); ok || out != nil {
		t.Fatalf("accepted truncated complete chunk, got (%q, %v)", out, ok)
	}
	if d.buffer.Len() != 0 || d.receiving {
		t.Fatalf("expected state reset after truncated complete chunk, len=%d receiving=%v", d.buffer.Len(), d.receiving)
	}

	// Single-chunk complete PDU with trailing padding is sliced to declared Length.
	out, ok = d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 2, Flags: ChannelFlagFirst | ChannelFlagLast},
		Data:   []byte("ok\xde\xad"),
	})
	if !ok || string(out) != "ok" {
		t.Fatalf("padded complete chunk = (%q, %v), want (\"ok\", true)", out, ok)
	}

	// Single-chunk complete PDU with Length == 0 and empty payload succeeds.
	out, ok = d.Process(&ChannelChunk{
		Header: ChannelPDUHeader{Length: 0, Flags: ChannelFlagFirst | ChannelFlagLast},
		Data:   nil,
	})
	if !ok || len(out) != 0 {
		t.Fatalf("empty complete chunk = (%q, %v), want (\"\", true)", out, ok)
	}
}
