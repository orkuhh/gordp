package zgfx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"runtime"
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

// token helpers let tests emit exact ZGFX token streams (including matches
// that cross the 2.5 MB history ring) instead of relying on the greedy encoder.

func writeLiteralToken(w *bitWriter, c byte) {
	w.put(0, 1)
	w.put(uint32(c), 8)
}

func writeMatchToken(w *bitWriter, distance, n int) {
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
		panic("zgfx: no match token for distance")
	}
	if n == 3 {
		w.put(0, 1)
		return
	}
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

func tokenSegment(build func(*bitWriter)) []byte {
	w := &bitWriter{}
	build(w)
	return append([]byte{packetCompressed | 0x04}, w.finish()...)
}

// seedHistoryWindow fills the first and last 4 KiB of h deterministically.
// Ring-wrap tests only read/write near those ends, so the untouched middle
// can stay zeroed without affecting parity.
func seedHistoryWindow(h []byte) {
	const n = 4096
	for i := 0; i < n && i < len(h); i++ {
		h[i] = byte(i*131 + 17)
		j := len(h) - 1 - i
		h[j] = byte(j*131 + 17)
	}
}

func TestRingWrapMatchParity(t *testing.T) {
	z := NewDecompressor()
	r := newRefDecompressor()
	run := func(t *testing.T, pos int, seg []byte) {
		t.Helper()
		z.pos, r.pos = pos, pos
		seedHistoryWindow(z.history)
		seedHistoryWindow(r.history)
		msg := append([]byte{segmentedSingle}, seg...)
		got, err := z.Decompress(msg)
		want, refErr := r.Decompress(msg)
		if (err == nil) != (refErr == nil) || !bytes.Equal(got, want) {
			t.Fatalf("mismatch new=(len=%d err=%v) ref=(len=%d err=%v)", len(got), err, len(want), refErr)
		}
		if z.pos != r.pos {
			t.Fatalf("pos new=%d ref=%d", z.pos, r.pos)
		}
	}

	for _, d := range []int{1, 2, 3, 4, 7, 8, 16, 300} {
		d := d
		t.Run(fmt.Sprintf("dist%d", d), func(t *testing.T) {
			// Overlapping match crossing the history ring boundary.
			n := max(2*d+5, 200)
			run(t, historySize-37, tokenSegment(func(w *bitWriter) {
				writeMatchToken(w, d, n)
			}))

			// Non-overlapping match (distance >= length) crossing the boundary.
			if d >= 3 {
				n := min(d, 100)
				run(t, historySize-(n-1), tokenSegment(func(w *bitWriter) {
					writeMatchToken(w, d, n)
				}))
			}

			// Source wraps past historySize while seeding the repeat pattern.
			run(t, d/2, tokenSegment(func(w *bitWriter) {
				writeMatchToken(w, d, 2*d+37)
			}))

			// Max-length match crossing the ring boundary.
			run(t, historySize-100, tokenSegment(func(w *bitWriter) {
				writeMatchToken(w, d, maxSegment)
			}))
		})
	}

	// Mixed token sequence around the wrap point exercises src recomputation
	// across multiple matches and literals.
	run(t, historySize-13, tokenSegment(func(w *bitWriter) {
		writeLiteralToken(w, 0xAB)
		writeMatchToken(w, 7, 31)
		writeLiteralToken(w, 0xCD)
		writeMatchToken(w, 3, 19)
		writeMatchToken(w, 16, 200)
	}))

	// Distance equal to the full history ring (source and destination alias).
	run(t, historySize-37, tokenSegment(func(w *bitWriter) {
		writeMatchToken(w, historySize, 300)
	}))
}

func TestOverlapMatchParity(t *testing.T) {
	z := NewDecompressor()
	r := newRefDecompressor()
	const pos = 2048
	for _, d := range []int{1, 2, 3, 4, 7, 8, 16} {
		for n := 3; n <= 17; n++ {
			if !overlapParityCase(t, z, r, pos, d, n) {
				t.FailNow()
			}
		}
		if !overlapParityCase(t, z, r, pos, d, maxSegment) {
			t.FailNow()
		}
	}
}

func overlapParityCase(t *testing.T, z *Decompressor, r *refDecompressor, pos, distance, n int) bool {
	t.Helper()
	z.pos, r.pos = pos, pos
	seedHistoryWindow(z.history)
	seedHistoryWindow(r.history)
	msg := append([]byte{segmentedSingle}, tokenSegment(func(w *bitWriter) {
		writeMatchToken(w, distance, n)
	})...)
	got, err := z.Decompress(msg)
	want, refErr := r.Decompress(msg)
	if (err == nil) != (refErr == nil) || !bytes.Equal(got, want) {
		t.Errorf("dist=%d len=%d: mismatch new=(len=%d err=%v) ref=(len=%d err=%v)",
			distance, n, len(got), err, len(want), refErr)
		return false
	}
	if z.pos != r.pos {
		t.Errorf("dist=%d len=%d: pos new=%d ref=%d", distance, n, z.pos, r.pos)
		return false
	}
	return true
}

// TestFillOverlapChunkParity covers the overlap-chunk helper directly for
// every small length 1..17 (including the unreachable-by-token 1 and 2) and
// for the max segment length.
func TestFillOverlapChunkParity(t *testing.T) {
	h := make([]byte, historySize)
	seedHistoryWindow(h)
	lengths := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, maxSegment}
	srcs := []int{historySize - 1, historySize - 3, historySize - 5, 0, 12345}
	for _, distance := range []int{1, 2, 3, 4, 7, 8, 16, 300} {
		for _, n := range lengths {
			for _, src := range srcs {
				want := make([]byte, n)
				for i := range want {
					if i < distance {
						p := src + i
						if p >= historySize {
							p -= historySize
						}
						want[i] = h[p]
					} else {
						want[i] = want[i-distance]
					}
				}
				d := make([]byte, n)
				for i := range d {
					d[i] = 0xAA
				}
				fillOverlapChunk(d, h, src, distance)
				if !bytes.Equal(d, want) {
					t.Fatalf("dist=%d len=%d src=%d: mismatch", distance, n, src)
				}
			}
		}
	}
}

func encodeHighCompMultipart(size int) (src, msg []byte) {
	src = make([]byte, size)
	le := binary.LittleEndian
	count := (size + maxSegment - 1) / maxSegment
	msg = []byte{segmentedMultipart}
	msg = le.AppendUint16(msg, uint16(count))
	msg = le.AppendUint32(msg, uint32(size))
	for i := 0; i < size; i += maxSegment {
		end := min(i+maxSegment, size)
		seg := encodeSegment(src[i:end])
		msg = le.AppendUint32(msg, uint32(len(seg)))
		msg = append(msg, seg...)
	}
	return src, msg
}

func TestMultipartHighCompressionParity(t *testing.T) {
	sizes := []int{1 << 20}
	if !testing.Short() {
		sizes = append(sizes, 16<<20)
	}
	for _, size := range sizes {
		src, msg := encodeHighCompMultipart(size)
		z := NewDecompressor()
		got, err := z.Decompress(msg)
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("size=%d Decompress: len=%d err=%v", size, len(got), err)
		}
		// Non-empty destination verifies baseLen handling in adaptive reserve.
		z2 := NewDecompressor()
		prefix := []byte("zgfx:")
		got2, err := z2.DecompressAppend(append([]byte(nil), prefix...), msg)
		if err != nil || len(got2) != len(prefix)+len(src) ||
			!bytes.Equal(got2[:len(prefix)], prefix) || !bytes.Equal(got2[len(prefix):], src) {
			t.Fatalf("size=%d DecompressAppend(prefix): len=%d err=%v", size, len(got2), err)
		}
		r := newRefDecompressor()
		want, err := r.Decompress(msg)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("size=%d reference mismatch: len=%d err=%v", size, len(want), err)
		}
	}
}

func TestMultipartTinyHeaderHugeSizeNoAlloc(t *testing.T) {
	le := binary.LittleEndian
	count := (maxMultipartOutput + maxSegment - 1) / maxSegment
	header := func() []byte {
		msg := []byte{segmentedMultipart}
		msg = le.AppendUint16(msg, uint16(count))
		msg = le.AppendUint32(msg, uint32(maxMultipartOutput))
		return msg
	}

	// Tiny malformed packet claiming 64 MiB, truncated at the first segment.
	msg := header()
	msg = le.AppendUint32(msg, 0)
	if len(msg) >= 64 {
		t.Fatalf("test header unexpectedly large: %d bytes", len(msg))
	}
	z := NewDecompressor()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := z.Decompress(msg)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("first: err=%v, want ErrCorrupt", err)
	}
	if delta := after.TotalAlloc - before.TotalAlloc; delta > 4<<20 {
		t.Fatalf("first: tiny malformed header allocated %d bytes", delta)
	}

	// Same huge declaration with a tiny decoded prefix then truncation.
	msg2 := header()
	seg := append([]byte{0x04}, 'o', 'k')
	msg2 = le.AppendUint32(msg2, uint32(len(seg)))
	msg2 = append(msg2, seg...)
	z.Reset()
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err = z.Decompress(msg2)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("second: err=%v, want ErrCorrupt", err)
	}
	if delta := after.TotalAlloc - before.TotalAlloc; delta > 4<<20 {
		t.Fatalf("second: tiny malformed header allocated %d bytes", delta)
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
