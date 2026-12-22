package zgfx

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"
)

// Samples from MS-RDPEGFX, as FreeRDP's TestFreeRDPCodecZGfx.c has them
// (Apache-2.0).
var (
	fox       = []byte("The quick brown fox jumps over the lazy dog")
	foxSingle = []byte("\xE0\x04\x54\x68\x65\x20\x71\x75\x69\x63\x6B\x20\x62\x72\x6F\x77" +
		"\x6E\x20\x66\x6F\x78\x20\x6A\x75\x6D\x70\x73\x20\x6F\x76\x65\x72" +
		"\x20\x74\x68\x65\x20\x6C\x61\x7A\x79\x20\x64\x6F\x67")
	foxMultipart = []byte("\xE1\x03\x00\x2B\x00\x00\x00\x11\x00\x00\x00\x04\x54\x68\x65\x20" +
		"\x71\x75\x69\x63\x6B\x20\x62\x72\x6F\x77\x6E\x20\x0E\x00\x00\x00" +
		"\x04\x66\x6F\x78\x20\x6A\x75\x6D\x70\x73\x20\x6F\x76\x65\x10\x00" +
		"\x00\x00\x24\x39\x08\x0E\x91\xF8\xD8\x61\x3D\x1E\x44\x06\x43\x79" +
		"\x9C\x02")
)

func TestDecompress(t *testing.T) {
	for name, in := range map[string][]byte{"single": foxSingle, "multipart": foxMultipart} {
		got, err := NewDecompressor().Decompress(in)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !bytes.Equal(got, fox) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestHistoryCarriesOver(t *testing.T) {
	// The multipart sample's compressed segment refers to what the first
	// two put in the history: decoded by the same decompressor after
	// them, it decodes the same.
	z := NewDecompressor()
	if _, err := z.Decompress(foxMultipart); err != nil {
		t.Fatal(err)
	}
	got, err := z.Decompress(foxMultipart)
	if err != nil || !bytes.Equal(got, fox) {
		t.Fatalf("again: %q %v", got, err)
	}
}

func TestNilAndZeroValueDecompressor(t *testing.T) {
	var nilZ *Decompressor
	if _, err := nilZ.Decompress(foxSingle); err == nil {
		t.Fatal("nil Decompressor.Decompress succeeded")
	}
	if _, err := nilZ.DecompressAppend(nil, foxSingle); err == nil {
		t.Fatal("nil Decompressor.DecompressAppend succeeded")
	}

	var zero Decompressor
	got, err := zero.Decompress(foxSingle)
	if err != nil || !bytes.Equal(got, fox) {
		t.Fatalf("zero Decompressor single: %q %v", got, err)
	}
	got, err = zero.Decompress(foxMultipart)
	if err != nil || !bytes.Equal(got, fox) {
		t.Fatalf("zero Decompressor multipart: %q %v", got, err)
	}
}

func TestDecompressorReset(t *testing.T) {
	var nilZ *Decompressor
	nilZ.Reset()

	var zero Decompressor
	zero.Reset()
	if zero.history != nil || zero.pos != 0 {
		t.Fatalf("zero Reset allocated or changed pos: len=%d pos=%d", len(zero.history), zero.pos)
	}

	z := NewDecompressor()
	bufPtr := &z.history[0]
	if _, err := z.Decompress(foxMultipart); err != nil {
		t.Fatal(err)
	}
	if z.pos == 0 {
		t.Fatal("expected non-zero pos after Decompress")
	}

	z.Reset()
	if z.pos != 0 {
		t.Fatalf("pos after Reset = %d, want 0", z.pos)
	}
	if &z.history[0] != bufPtr {
		t.Fatal("Reset reallocated history buffer")
	}
	for i, b := range z.history {
		if b != 0 {
			t.Fatalf("history[%d] = %#x after Reset, want 0", i, b)
		}
	}

	// Decoding only the compressed third segment after Reset must not see prior history.
	// Feed the first two segments of foxMultipart so history ends right where segment 3 expects.
	prefix := append([]byte(nil), foxMultipart[:7]...)
	binary.LittleEndian.PutUint16(prefix[1:3], 2)
	binary.LittleEndian.PutUint32(prefix[3:7], 29)
	prefix = append(prefix, foxMultipart[7:7+4+17+4+14]...)
	if _, err := z.Decompress(prefix); err != nil {
		t.Fatalf("prefix Decompress after Reset failed: %v", err)
	}
	seg3 := append([]byte{segmentedSingle}, foxMultipart[7+4+17+4+14+4:]...)
	got, err := z.Decompress(seg3)
	if err != nil || !bytes.Equal(got, []byte("r the lazy dog")) {
		t.Fatalf("compressed segment with live history: got %q, err %v", got, err)
	}
	z.Reset()
	got, err = z.Decompress(seg3)
	if err != nil {
		t.Fatalf("compressed segment after Reset failed: %v", err)
	}
	if bytes.Equal(got, []byte("r the lazy dog")) {
		t.Fatalf("Reset did not clear history: still decoded %q", got)
	}
}

func TestUnencoded(t *testing.T) {
	// A match of distance 0 is a run of raw bytes: prefix 10001, 5 bits of
	// 0, 15 bits of count 2, then to the next byte, "hi".
	// Bits: 10001 00000 000000000000010, 7 to align: 4 bytes, then h, i;
	// no padding.
	seg := []byte{0x24, 0x88, 0x00, 0x01, 0x00, 'h', 'i', 0}
	got, err := NewDecompressor().Decompress(append([]byte{segmentedSingle}, seg...))
	if err != nil || string(got) != "hi" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestCorruptNeverPanics(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	z := NewDecompressor()
	for _, in := range [][]byte{foxSingle, foxMultipart} {
		for i := range in {
			_, _ = z.Decompress(in[:i])
		}
	}
	for range 2000 {
		b := make([]byte, rng.Intn(64))
		rng.Read(b)
		if len(b) > 0 {
			b[0] = segmentedSingle + byte(rng.Intn(2))
		}
		if len(b) > 1 {
			b[1] |= packetCompressed
		}
		_, _ = z.Decompress(b)
	}
	if _, err := NewDecompressor().Decompress([]byte{0x00}); err == nil {
		t.Error("decoded an unknown descriptor")
	}
}
