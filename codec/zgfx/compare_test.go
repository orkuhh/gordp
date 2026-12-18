package zgfx

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"
)

// TestMatchesReference checks the decompressor against the one it
// replaced, on whole, cut short and corrupted messages, the history
// carried from one to the next: the same data, or the same failure.
func TestMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	a, b := NewDecompressor(), newRefDecompressor()
	src := uiLike(200000, 9)
	var msgs [][]byte
	for i := 0; i+60000 <= len(src); i += 60000 {
		msgs = append(msgs, append([]byte{segmentedSingle}, encodeSegment(src[i:i+60000])...))
	}
	msgs = append(msgs, foxSingle, foxMultipart)
	n := 200000
	if testing.Short() {
		n = 20000
	}
	for range n {
		m := msgs[rng.Intn(len(msgs))]
		m = append([]byte(nil), m[:rng.Intn(len(m)+1)]...)
		for range rng.Intn(4) {
			if len(m) > 1 {
				m[1+rng.Intn(len(m)-1)] ^= byte(1 << rng.Intn(8))
			}
		}
		x, e1 := a.Decompress(m)
		y, e2 := b.Decompress(m)
		if (e1 == nil) != (e2 == nil) || !bytes.Equal(x, y) {
			t.Fatalf("differ on %x: %v %v", m, e1, e2)
		}
	}
}

// Test data: a greedy encoder, and data like a desktop's.

type bitWriter struct {
	b    []byte
	acc  uint64
	nacc uint
}

func (w *bitWriter) put(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		w.acc = w.acc<<1 | uint64(v>>uint(i)&1)
		if w.nacc++; w.nacc == 8 {
			w.b = append(w.b, byte(w.acc))
			w.acc, w.nacc = 0, 0
		}
	}
}

// finish returns the bits, then the padding count byte.
func (w *bitWriter) finish() []byte {
	pad := 0
	if w.nacc > 0 {
		pad = int(8 - w.nacc)
		w.b = append(w.b, byte(w.acc<<(8-w.nacc)))
	}
	return append(w.b, byte(pad))
}

// encodeSegment is a greedy RDP8 bulk encoder of one segment (no history
// before it): an RDP8_BULK_ENCODED_DATA with PACKET_COMPRESSED.
func encodeSegment(src []byte) []byte {
	lit := map[byte]token{}
	for _, t := range tokens {
		if !t.match && t.valueBits == 0 {
			lit[byte(t.valueBase)] = t
		}
	}
	w := &bitWriter{}
	head := map[uint32]int{}
	for i := 0; i < len(src); {
		bestLen, bestDist := 0, 0
		if i+3 <= len(src) {
			k := uint32(src[i]) | uint32(src[i+1])<<8 | uint32(src[i+2])<<16
			if j, ok := head[k]; ok {
				n := 0
				for i+n < len(src) && src[j+n] == src[i+n] && n < 65535 {
					n++
				}
				bestLen, bestDist = n, i-j
			}
			head[k] = i
		}
		if bestLen < 3 {
			c := src[i]
			if t, ok := lit[c]; ok {
				w.put(t.prefixCode, t.prefixLen)
			} else {
				w.put(0, 1)
				w.put(uint32(c), 8)
			}
			i++
			continue
		}
		for _, t := range tokens {
			if t.match && uint32(bestDist) >= t.valueBase && uint32(bestDist)-t.valueBase < 1<<t.valueBits {
				w.put(t.prefixCode, t.prefixLen)
				w.put(uint32(bestDist)-t.valueBase, t.valueBits)
				break
			}
		}
		n := bestLen
		if n == 3 {
			w.put(0, 1)
		} else {
			// 4<<m .. 8<<m-1: m+1 ones, a 0, m+2 bits.
			m := 0
			for 8<<m <= n {
				m++
			}
			for range m + 1 {
				w.put(1, 1)
			}
			w.put(0, 1)
			w.put(uint32(n-4<<m), m+2)
		}
		for p := i + 1; p < i+n && p+3 <= len(src); p++ {
			head[uint32(src[p])|uint32(src[p+1])<<8|uint32(src[p+2])<<16] = p
		}
		i += n
	}
	return append([]byte{packetCompressed | 0x04}, w.finish()...)
}

func uiLike(n int, seed int64) []byte {
	rng := rand.New(rand.NewSource(seed))
	out := make([]byte, 0, n)
	for len(out) < n {
		switch rng.Intn(4) {
		case 0:
			px := []byte{byte(rng.Intn(256)), byte(rng.Intn(256)), byte(rng.Intn(256)), 0xff}
			for range 4 + rng.Intn(200) {
				out = append(out, px...)
			}
		case 1:
			if len(out) > 64 {
				src := len(out) - 1 - rng.Intn(min(len(out)-1, 60000))
				l := 4 + rng.Intn(500)
				for k := 0; k < l && src+k < len(out); k++ {
					out = append(out, out[src+k])
				}
			}
		default:
			for range 1 + rng.Intn(40) {
				out = append(out, byte(rng.Intn(256)))
			}
		}
	}
	return out[:n]
}

func BenchmarkZgfxSingle(b *testing.B) {
	src := uiLike(65000, 1)
	msg := append([]byte{segmentedSingle}, encodeSegment(src)...)
	z := NewDecompressor()
	got, err := z.Decompress(msg)
	if err != nil || !bytes.Equal(got, src) {
		b.Fatalf("roundtrip: %v", err)
	}
	b.Logf("%d -> %d", len(src), len(msg))
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := z.Decompress(msg); err != nil {
			b.Fatal(err)
		}
	}
}

// A 1 MB message in 16 segments, as a big frame comes.
func BenchmarkZgfxMultipart(b *testing.B) {
	src := uiLike(16*65000, 2)
	le := binary.LittleEndian
	msg := []byte{segmentedMultipart}
	msg = le.AppendUint16(msg, 16)
	msg = le.AppendUint32(msg, uint32(len(src)))
	for i := range 16 {
		seg := encodeSegment(src[i*65000 : (i+1)*65000])
		msg = le.AppendUint32(msg, uint32(len(seg)))
		msg = append(msg, seg...)
	}
	z := NewDecompressor()
	got, err := z.Decompress(msg)
	if err != nil || !bytes.Equal(got, src) {
		b.Fatalf("roundtrip: %v", err)
	}
	b.Logf("%d -> %d", len(src), len(msg))
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := z.Decompress(msg); err != nil {
			b.Fatal(err)
		}
	}
}

// Uncompressed segments: the write path only.
func BenchmarkZgfxRaw(b *testing.B) {
	src := uiLike(65000, 3)
	msg := append([]byte{segmentedSingle, 0x04}, src...)
	z := NewDecompressor()
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := z.Decompress(msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkZgfxFox(b *testing.B) {
	z := NewDecompressor()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := z.Decompress(foxMultipart); err != nil {
			b.Fatal(err)
		}
	}
}
