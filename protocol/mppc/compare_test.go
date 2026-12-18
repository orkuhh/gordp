package mppc

import (
	"bytes"
	"math/rand"
	"testing"
)

// TestMatchesReference checks the decompressor against the one it
// replaced, on whole, cut short and corrupted data.
func TestMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	var a Decompressor
	var b refDecompressor
	msgs := [][]byte{rdp5Compressed, islandRDP5, bellsRDP5, bellsRDP4, encode64K(uiLike(60000, 3)), encode64K(uiLike(8000, 4))}
	for range 100000 {
		m := msgs[rng.Intn(len(msgs))]
		m = append([]byte(nil), m[:rng.Intn(len(m)+1)]...)
		for range rng.Intn(3) {
			if len(m) > 0 {
				m[rng.Intn(len(m))] ^= byte(1 << rng.Intn(8))
			}
		}
		flags := byte(Compressed) | byte(rng.Intn(2))
		if rng.Intn(3) == 0 {
			flags |= AtFront
		}
		x, e1 := a.Decompress(m, flags)
		y, e2 := b.Decompress(m, flags)
		if (e1 == nil) != (e2 == nil) || !bytes.Equal(x, y) {
			t.Fatalf("differ: %v %v", e1, e2)
		}
	}
}

// Test data: a greedy encoder, and data like a desktop's.

// bitWriter writes bits most significant first.
type bitWriter struct {
	b    []byte
	acc  uint64
	nacc uint
}

func (w *bitWriter) put(v uint32, n uint) {
	for i := int(n) - 1; i >= 0; i-- {
		w.acc = w.acc<<1 | uint64(v>>uint(i)&1)
		w.nacc++
		if w.nacc == 8 {
			w.b = append(w.b, byte(w.acc))
			w.acc, w.nacc = 0, 0
		}
	}
}

func (w *bitWriter) flush() []byte {
	if w.nacc > 0 {
		w.b = append(w.b, byte(w.acc<<(8-w.nacc)))
	}
	return w.b
}

// encode64K is a greedy MPPC 64K encoder (one packet, AtFront).
func encode64K(src []byte) []byte {
	w := &bitWriter{}
	head := map[uint32]int{}
	for i := 0; i < len(src); {
		bestLen, bestOff := 0, 0
		if i+3 <= len(src) {
			k := uint32(src[i]) | uint32(src[i+1])<<8 | uint32(src[i+2])<<16
			if j, ok := head[k]; ok && i-j < 65536 && i-j > 0 {
				n := 0
				for i+n < len(src) && src[j+n] == src[i+n] && n < 65535 {
					n++
				}
				if n >= 3 {
					bestLen, bestOff = n, i-j
				}
			}
			head[k] = i
		}
		if bestLen < 3 {
			c := src[i]
			if c < 0x80 {
				w.put(uint32(c), 8)
			} else {
				w.put(0b10, 2)
				w.put(uint32(c&0x7f), 7)
			}
			i++
			continue
		}
		switch o := bestOff; {
		case o < 64:
			w.put(0b11111, 5)
			w.put(uint32(o), 6)
		case o < 320:
			w.put(0b11110, 5)
			w.put(uint32(o-64), 8)
		case o < 2368:
			w.put(0b1110, 4)
			w.put(uint32(o-320), 11)
		default:
			w.put(0b110, 3)
			w.put(uint32(o-2368), 16)
		}
		n := bestLen
		if n == 3 {
			w.put(0, 1)
		} else {
			k := 0
			for 1<<(k+2) <= n {
				k++
			}
			// n in [2^(k+1), 2^(k+2))
			for range k {
				w.put(1, 1)
			}
			w.put(0, 1)
			w.put(uint32(n-1<<(k+1)), uint(k+1))
		}
		for p := i + 1; p < i+n && p+3 <= len(src); p++ {
			head[uint32(src[p])|uint32(src[p+1])<<8|uint32(src[p+2])<<16] = p
		}
		i += n
	}
	return w.flush()
}

// uiLike is screen-ish data: runs, repeated rows, some noise.
func uiLike(n int, seed int64) []byte {
	rng := rand.New(rand.NewSource(seed))
	out := make([]byte, 0, n)
	for len(out) < n {
		switch rng.Intn(4) {
		case 0: // run of a 4-byte pixel
			px := []byte{byte(rng.Intn(256)), byte(rng.Intn(256)), byte(rng.Intn(256)), 0xff}
			for range 4 + rng.Intn(200) {
				out = append(out, px...)
			}
		case 1: // copy of earlier
			if len(out) > 64 {
				src := len(out) - 1 - rng.Intn(min(len(out)-1, 60000))
				l := 4 + rng.Intn(500)
				for k := 0; k < l && src+k < len(out); k++ {
					out = append(out, out[src+k])
				}
			}
		default: // noise
			for range 1 + rng.Intn(40) {
				out = append(out, byte(rng.Intn(256)))
			}
		}
	}
	return out[:n]
}

func BenchmarkMPPCVector(b *testing.B) {
	var d Decompressor
	b.SetBytes(int64(len(rdp5Uncompressed)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := d.Decompress(rdp5Compressed, Compressed|AtFront|Type64K); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMPPCUILike(b *testing.B) {
	src := uiLike(60000, 1)
	enc := encode64K(src)
	var d Decompressor
	got, err := d.Decompress(enc, Compressed|AtFront|Type64K)
	if err != nil || !bytes.Equal(got, src) {
		b.Fatalf("roundtrip: %v %v", err, bytes.Equal(got, src))
	}
	b.Logf("ui-like: %d -> %d bytes", len(src), len(enc))
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := d.Decompress(enc, Compressed|AtFront|Type64K); err != nil {
			b.Fatal(err)
		}
	}
}
