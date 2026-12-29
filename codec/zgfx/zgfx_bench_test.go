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

// benchMatchSegment builds a single compressed segment containing one match
// token of the given distance and length.
func benchMatchSegment(distance, n int) []byte {
	w := &bitWriter{}
	ok := false
	for _, t := range tokens {
		if !t.match {
			continue
		}
		if uint32(distance) >= t.valueBase && uint32(distance)-t.valueBase < 1<<t.valueBits {
			w.put(t.prefixCode, t.prefixLen)
			w.put(uint32(distance)-t.valueBase, t.valueBits)
			ok = true
			break
		}
	}
	if !ok {
		panic("zgfx bench: no token for distance")
	}
	if n == 3 {
		w.put(0, 1)
	} else {
		m := 0
		for 8<<m <= n {
			m++
		}
		for range m + 1 {
			w.put(1, 1)
		}
		w.put(0, 1)
		w.put(uint32(n-(4<<m)), m+2)
	}
	return append([]byte{packetCompressed | 0x04}, w.finish()...)
}

func benchLongMatch(b *testing.B, distance, n, pos int) {
	z := NewDecompressor()
	// Seed only the source pattern before pos.
	pat := make([]byte, distance)
	for i := range pat {
		p := pos - distance + i
		if p < 0 {
			p += historySize
		}
		pat[i] = byte(0x30 + i*7)
		z.history[p] = pat[i]
	}
	expected := make([]byte, n)
	for i := range expected {
		expected[i] = pat[i%distance]
	}
	msg := append([]byte{segmentedSingle}, benchMatchSegment(distance, n)...)
	z.pos = pos
	got, err := z.DecompressAppend(make([]byte, 0, n), msg)
	if err != nil || !bytes.Equal(got, expected) {
		b.Fatalf("roundtrip: err=%v len=%d/%d", err, len(got), len(expected))
	}
	dst := make([]byte, 0, n)
	b.SetBytes(int64(n))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		z.pos = pos
		if dst, err = z.DecompressAppend(dst[:0], msg); err != nil {
			b.Fatal(err)
		}
	}
}

// Long match crossing the history ring boundary (distance 1).
func BenchmarkZgfx_WrapDist1Long(b *testing.B) {
	benchLongMatch(b, 1, maxSegment, historySize-50)
}

// Long match crossing the history ring boundary (distance 4).
func BenchmarkZgfx_WrapDist4Long(b *testing.B) {
	benchLongMatch(b, 4, maxSegment, historySize-50)
}

// Long match crossing the history ring boundary (distance 8).
func BenchmarkZgfx_WrapDist8Long(b *testing.B) {
	benchLongMatch(b, 8, maxSegment, historySize-50)
}

// Long non-wrapped overlapping match (distance 1).
func BenchmarkZgfx_Dist1Long(b *testing.B) {
	benchLongMatch(b, 1, maxSegment, 20000)
}

// Long non-wrapped overlapping match (distance 4).
func BenchmarkZgfx_Dist4Long(b *testing.B) {
	benchLongMatch(b, 4, maxSegment, 20000)
}

func benchMultipartHighComp(b *testing.B, size int) {
	src := make([]byte, size)
	le := binary.LittleEndian
	count := (size + maxSegment - 1) / maxSegment
	msg := []byte{segmentedMultipart}
	msg = le.AppendUint16(msg, uint16(count))
	msg = le.AppendUint32(msg, uint32(size))
	for i := 0; i < size; i += maxSegment {
		seg := encodeSegment(src[i:min(i+maxSegment, size)])
		msg = le.AppendUint32(msg, uint32(len(seg)))
		msg = append(msg, seg...)
	}
	z := NewDecompressor()
	got, err := z.Decompress(msg)
	if err != nil || !bytes.Equal(got, src) {
		b.Fatalf("roundtrip: err=%v len=%d/%d", err, len(got), len(src))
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

func BenchmarkZgfx_MultipartHighComp_1MB(b *testing.B) {
	benchMultipartHighComp(b, 1<<20)
}

func BenchmarkZgfx_MultipartHighComp_16MB(b *testing.B) {
	benchMultipartHighComp(b, 16<<20)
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
