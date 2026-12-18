package zgfx

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"
)

// encodeUnencodedSegment builds a compressed ZGFX segment whose payload is
// carried via distance=0 unencoded blocks (common for high-entropy H.264/AVC
// NALUs embedded inside compressed EGFX frames).
func encodeUnencodedSegment(src []byte) []byte {
	w := &bitWriter{}
	for len(src) > 0 {
		chunk := min(len(src), 32000) // fits 15-bit count
		// Prefix 10001 (5 bits = 17) + 5 bits distance=0 + 15 bits count.
		w.put(17, 5)
		w.put(0, 5)
		w.put(uint32(chunk), 15)
		if w.nacc > 0 {
			w.put(0, int(8-w.nacc))
		}
		w.b = append(w.b, src[:chunk]...)
		src = src[chunk:]
	}
	return append([]byte{packetCompressed | 0x04}, w.finish()...)
}

// encodeShortDistRLESegment builds a segment dominated by overlapping short-distance
// matches (distance 1..4, length 50..2000), representative of solid UI backgrounds,
// ClearCodec bands, and Planar RGBA spans.
func encodeShortDistRLESegment(size int, seed int64) (raw, msg []byte) {
	rng := rand.New(rand.NewSource(seed))
	raw = make([]byte, 0, size)
	for len(raw) < size {
		dist := 1 + rng.Intn(4)
		// Seed dist literal bytes then repeat them.
		for range dist {
			if len(raw) < size {
				raw = append(raw, byte(rng.Intn(256)))
			}
		}
		rep := 48 + rng.Intn(600)
		for range rep {
			if len(raw) >= size {
				break
			}
			raw = append(raw, raw[len(raw)-dist])
		}
	}
	raw = raw[:size]
	msg = append([]byte{segmentedSingle}, encodeSegment(raw)...)
	return raw, msg
}

// Small 2 KB EGFX packet (typing, cursor, tiny dirty rect at 60-120 Hz).
func BenchmarkZgfx_SmallTyping_2KB(b *testing.B) {
	src := uiLike(2048, 21)
	msg := append([]byte{segmentedSingle}, encodeSegment(src)...)
	z := NewDecompressor()
	got, err := z.Decompress(msg)
	if err != nil || !bytes.Equal(got, src) {
		b.Fatalf("roundtrip: %v", err)
	}
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := z.Decompress(msg); err != nil {
			b.Fatal(err)
		}
	}
}

// Overlapping short-distance matches (dist=1..4, len=50..650).
func BenchmarkZgfx_ShortDistRLE(b *testing.B) {
	src, msg := encodeShortDistRLESegment(65000, 22)
	z := NewDecompressor()
	got, err := z.Decompress(msg)
	if err != nil || !bytes.Equal(got, src) {
		b.Fatalf("roundtrip: %v", err)
	}
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := z.Decompress(msg); err != nil {
			b.Fatal(err)
		}
	}
}

// High-entropy payload wrapped in ZGFX distance=0 unencoded blocks (H.264/AVC).
func BenchmarkZgfx_UnencodedChunk(b *testing.B) {
	rng := rand.New(rand.NewSource(23))
	src := make([]byte, 64000)
	rng.Read(src)
	msg := append([]byte{segmentedSingle}, encodeUnencodedSegment(src)...)
	z := NewDecompressor()
	got, err := z.Decompress(msg)
	if err != nil || !bytes.Equal(got, src) {
		b.Fatalf("roundtrip: %v", err)
	}
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := z.Decompress(msg); err != nil {
			b.Fatal(err)
		}
	}
}

// 48 x 64 KB segments (~3.07 MB) continuously wrapping across the 2.5 MB ring history
// with cross-segment and wraparound match distances.
func BenchmarkZgfx_RingWraparound(b *testing.B) {
	const (
		segSize = 64000
		nSegs   = 48 // 3.072 MB > 2.5 MB historySize, forces wrap every op
	)
	rng := rand.New(rand.NewSource(24))
	// Build a single multipart message with 48 segments so each op wraps history.
	base := uiLike(segSize, 25)
	le := binary.LittleEndian
	msg := []byte{segmentedMultipart}
	msg = le.AppendUint16(msg, nSegs)
	msg = le.AppendUint32(msg, uint32(segSize*nSegs))
	expected := make([]byte, 0, segSize*nSegs)
	for i := range nSegs {
		// Perturb each segment slightly so encoder emits varied literals/matches.
		segSrc := append([]byte(nil), base...)
		for k := 0; k < 256; k++ {
			segSrc[rng.Intn(len(segSrc))] ^= byte(i + 1)
		}
		expected = append(expected, segSrc...)
		seg := encodeSegment(segSrc)
		msg = le.AppendUint32(msg, uint32(len(seg)))
		msg = append(msg, seg...)
	}

	z := NewDecompressor()
	got, err := z.Decompress(msg)
	if err != nil || !bytes.Equal(got, expected) {
		b.Fatalf("roundtrip: err=%v len=%d/%d", err, len(got), len(expected))
	}
	b.SetBytes(int64(len(expected)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := z.Decompress(msg); err != nil {
			b.Fatal(err)
		}
	}
}
