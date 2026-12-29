package mppc

import (
	"bytes"
	"fmt"
	"testing"
)

func TestDecompress(t *testing.T) {
	for _, c := range []struct {
		name     string
		in, want []byte
		flags    byte
	}{
		{"bells, 8K", bellsRDP4, bells, Compressed | AtFront | Type8K},
		{"bells, 64K", bellsRDP5, bells, Compressed | AtFront | Type64K},
		{"island, 64K", islandRDP5, island, Compressed | AtFront | Type64K},
		{"rdp5 data", rdp5Compressed, rdp5Uncompressed, Compressed | AtFront | Type64K},
	} {
		var d Decompressor
		got, err := d.Decompress(c.in, c.flags)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !bytes.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestHistory(t *testing.T) {
	var d Decompressor
	// An uncompressed packet is the data itself, and doesn't enter the
	// history.
	if got, err := d.Decompress([]byte("raw"), Type64K); err != nil || string(got) != "raw" {
		t.Fatalf("uncompressed: %q %v", got, err)
	}
	// Two packets in a row: the second goes on after the first.
	if _, err := d.Decompress(bellsRDP5, Compressed|AtFront|Type64K); err != nil {
		t.Fatal(err)
	}
	got, err := d.Decompress(bellsRDP5, Compressed|Type64K)
	if err != nil || !bytes.Equal(got, bells) {
		t.Fatalf("second: %q %v", got, err)
	}
	// Not compressed, type bits 0: not a change to the 8K history.
	if got, err := d.Decompress([]byte("raw"), 0); err != nil || string(got) != "raw" || !d.big {
		t.Fatalf("flags 0: %q %v, 64K %v", got, err, d.big)
	}
	if d.pos != 2*len(bells) {
		t.Errorf("history at %d, want %d", d.pos, 2*len(bells))
	}
	// Flushed: back to the start, emptied.
	if _, err := d.Decompress(bellsRDP5, Compressed|Flushed|Type64K); err != nil || d.pos != len(bells) {
		t.Errorf("flushed: at %d, %v", d.pos, err)
	}
}

func TestWrap(t *testing.T) {
	var d Decompressor
	d.setType(true)
	copy(d.history[len(d.history)-4:], "wxyz")
	// At the front, a match 4 back, of 3: from the end of the history.
	// 11111 + offset 000100, then length 0 (3); padded.
	got, err := d.Decompress([]byte{0xf8, 0x80}, Compressed|AtFront|Type64K)
	if err != nil || string(got) != "wxy" {
		t.Errorf("wrapped match: %q %v", got, err)
	}
}

func TestCorrupt(t *testing.T) {
	var d Decompressor
	// Past the end of the history.
	d.setType(false)
	d.pos = len(d.history)
	if _, err := d.Decompress([]byte{0x41}, Compressed|Type8K); err == nil {
		t.Error("wrote past the history")
	}
	if _, err := d.Decompress([]byte{1}, Compressed|2); err != ErrType {
		t.Errorf("RDP 6.0: %v", err)
	}
	if _, err := d.Decompress([]byte{1}, Flushed|2); err != ErrType {
		t.Errorf("Flushed without Compressed RDP 6.0: %v", err)
	}
	// Offset 0 is corrupt and must not mutate d.pos.
	var z Decompressor
	z.setType(true)
	z.pos = 10
	// 11111 + offset 000000 + length 0 (3) = 11111000 00000000
	if _, err := z.Decompress([]byte{0xf8, 0x00}, Compressed|Type64K); err != ErrCorrupt {
		t.Errorf("offset 0: got %v, want %v", err, ErrCorrupt)
	}
	if z.pos != 10 {
		t.Errorf("offset 0 mutated d.pos to %d, want 10", z.pos)
	}
	// Truncated input never panics.
	var e Decompressor
	for i := range islandRDP5 {
		_, _ = e.Decompress(islandRDP5[:i], Compressed|AtFront|Type64K)
	}
}

func TestWrappedSourceMatches(t *testing.T) {
	for _, big := range []bool{false, true} {
		kind, hLen, maxLen := "8K", 8<<10, 8191
		if big {
			kind, hLen, maxLen = "64K", 64<<10, 65535
		}
		hist := testHistory(hLen, 42)
		offsets := []int{1, 2, 4, 8, 4095}
		if big {
			offsets = append(offsets, 65535)
		}
		for _, offset := range offsets {
			// length > offset: overlapping wrapped source.
			l := max(3, offset+1)
			if l > offset && l <= maxLen && l <= hLen {
				checkParity(t, fmt.Sprintf("%s wrap off=%d len=%d overlap", kind, offset, l),
					big, hist, 0, matchPacket(big, offset, l))
			}
			// length <= offset: non-overlapping wrapped source (minimum match
			// length is 3, so this is only encodable for offset >= 3).
			if offset >= 3 {
				l = min(offset, maxLen)
				if l <= offset && l >= 3 && l <= hLen {
					checkParity(t, fmt.Sprintf("%s wrap off=%d len=%d no-overlap", kind, offset, l),
						big, hist, 0, matchPacket(big, offset, l))
				}
			}
		}

		// Wrapped source with pos > 0 exercises both the h[src:] and h[:...]
		// pieces, including dst overlapping the first source piece.
		type wrapCase struct{ pos, offset, length int }
		cases := []wrapCase{
			{0, 1, 9},         // wrapped byte fill
			{1, 2, 5},         // offset 2 seed crosses wrap, short run
			{1, 2, 9},         // offset 2 seed crosses wrap, 8-byte seed
			{3, 4, 5},         // offset 4 seed crosses wrap, short run
			{3, 4, 9},         // offset 4 seed crosses wrap, 8-byte seed
			{100, 200, 150},   // length <= offset, wraps past hLen
			{100, 200, 300},   // length > offset, wraps past hLen
			{1000, 6000, 7000}, // length > offset, seed crosses the wrap
		}
		if big {
			cases = append(cases, wrapCase{1000, 60000, 62000}) // length > offset, large piece
		} else {
			cases = append(cases, wrapCase{5000, 6000, 3000}) // source overlaps dst near end
		}
		for _, c := range cases {
			checkParity(t, fmt.Sprintf("%s wrap pos=%d off=%d len=%d", kind, c.pos, c.offset, c.length),
				big, hist, c.pos, matchPacket(big, c.offset, c.length))
		}

		// Offsets at or beyond the history size use the reference ring formula.
		var badOffsets []int
		if big {
			badOffsets = []int{65536, 66000, 67903}
		} else {
			badOffsets = []int{8192, 8200, 8500}
		}
		for _, offset := range badOffsets {
			for _, length := range []int{3, 200} {
				checkParity(t, fmt.Sprintf("%s wrap off=%d len=%d >=hLen", kind, offset, length),
					big, hist, 0, matchPacket(big, offset, length))
				if length <= hLen-100 {
					checkParity(t, fmt.Sprintf("%s wrap pos=100 off=%d len=%d >=hLen", kind, offset, length),
						big, hist, 100, matchPacket(big, offset, length))
				}
			}
		}
	}
}

func TestOffset1Runs(t *testing.T) {
	for _, big := range []bool{false, true} {
		kind, hLen := "8K", 8<<10
		if big {
			kind, hLen = "64K", 64<<10
		}
		hist := make([]byte, hLen)
		for n := 3; n <= 17; n++ {
			w := &bitWriter{}
			putLiteral(w, 'A')
			putMatch(w, big, 1, n)
			checkParity(t, fmt.Sprintf("%s offset=1 len=%d", kind, n), big, hist, 0, w.flush())
		}
	}
	w := &bitWriter{}
	putLiteral(w, 'A')
	putMatch(w, true, 1, 60000)
	got := func() []byte {
		var d Decompressor
		out, err := d.Decompress(w.flush(), Compressed|AtFront|Type64K)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}()
	if len(got) != 60001 {
		t.Fatalf("offset=1 len=60000: got %d bytes", len(got))
	}
	for i, b := range got {
		if b != 'A' {
			t.Fatalf("offset=1 len=60000: byte %d = %q", i, b)
		}
	}
	checkParity(t, "64K offset=1 len=60000", true, make([]byte, 64<<10), 0, w.flush())
}

func TestFillByteLengths(t *testing.T) {
	lengths := make([]int, 0, 18)
	for n := 1; n <= 17; n++ {
		lengths = append(lengths, n)
	}
	lengths = append(lengths, 60000)
	for _, n := range lengths {
		dst := make([]byte, n)
		fillByte(dst, 0xa5)
		for i, b := range dst {
			if b != 0xa5 {
				t.Fatalf("fillByte len=%d: dst[%d] = %#x, want 0xa5", n, i, b)
			}
		}
	}
}

// checkPair runs the same packet through the optimized decompressor and the
// reference, checking output, error, position and logical history.
func checkPair(t *testing.T, name string, a *Decompressor, b *refDecompressor, data []byte, flags byte) ([]byte, error) {
	t.Helper()
	x, e1 := a.Decompress(data, flags)
	y, e2 := b.Decompress(data, flags)
	if e1 != e2 || !bytes.Equal(x, y) {
		t.Fatalf("%s: decompress mismatch: (%q, %v) vs (%q, %v)", name, x, e1, y, e2)
	}
	if a.pos != b.pos || a.big != b.big {
		t.Fatalf("%s: state mismatch: pos=%d/%d big=%v/%v", name, a.pos, b.pos, a.big, b.big)
	}
	if a.valid < a.pos || a.valid > len(a.history) {
		t.Fatalf("%s: valid=%d violates pos=%d len=%d", name, a.valid, a.pos, len(a.history))
	}
	if len(a.history) != len(b.history) {
		t.Fatalf("%s: history sizes differ: %d/%d", name, len(a.history), len(b.history))
	}
	if !bytes.Equal(a.history[:a.valid], b.history[:a.valid]) {
		t.Fatalf("%s: history prefix mismatch (valid=%d)", name, a.valid)
	}
	for i := a.valid; i < len(b.history); i++ {
		if b.history[i] != 0 {
			t.Fatalf("%s: history[%d]=%#x behind valid=%d is not zero", name, i, b.history[i], a.valid)
		}
	}
	return x, e1
}

func TestFlushedLazyClear(t *testing.T) {
	warm := make([]byte, 64<<10)
	for i := range warm {
		warm[i] = byte(1 + i%127)
	}
	warmPkt := encodeLiterals(warm)
	for _, size := range []int{64, 1 << 10, 4 << 10} {
		t.Run(fmt.Sprintf("%dB", size), func(t *testing.T) {
			var a Decompressor
			var b refDecompressor
			if _, err := checkPair(t, "warm", &a, &b, warmPkt, Compressed|AtFront|Type64K); err != nil {
				t.Fatal(err)
			}
			payload := make([]byte, size)
			for i := range payload {
				payload[i] = byte('a' + i%26)
			}
			flushPkt := encodeLiterals(payload)
			if got, err := checkPair(t, "flush", &a, &b, flushPkt, Compressed|Flushed|Type64K); err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("flush: len=%d err=%v equal=%v", len(got), err, bytes.Equal(got, payload))
			}
			if a.valid != size {
				t.Fatalf("after flush valid=%d, want %d", a.valid, size)
			}
			w := &bitWriter{}
			for _, c := range []byte("ABCDEFGH") {
				w.putLiteral(c)
			}
			w.putMatch(size+8+100, 50, true)
			got, err := checkPair(t, "second", &a, &b, w.flush(), Compressed|Type64K)
			if err != nil {
				t.Fatal(err)
			}
			want := append([]byte("ABCDEFGH"), make([]byte, 50)...)
			if !bytes.Equal(got, want) {
				t.Fatalf("second: got %q want %q", got, want)
			}
			if _, err := checkPair(t, "reflush", &a, &b, flushPkt, Compressed|Flushed|Type64K); err != nil {
				t.Fatal(err)
			}
			w = &bitWriter{}
			w.putMatch(size, size, true)
			got, err = checkPair(t, "copy after flush", &a, &b, w.flush(), Compressed|Type64K)
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("copy after flush: len=%d err=%v", len(got), err)
			}
			if _, err := checkPair(t, "reflush 2", &a, &b, flushPkt, Compressed|Flushed|Type64K); err != nil {
				t.Fatal(err)
			}
			w = &bitWriter{}
			w.putMatch(100, size+200, true)
			got, err = checkPair(t, "atfront wrap", &a, &b, w.flush(), Compressed|AtFront|Type64K)
			if err != nil {
				t.Fatal(err)
			}
			want = make([]byte, size+200)
			if !bytes.Equal(got, want) {
				t.Fatalf("atfront wrap mismatch: got len=%d want len=%d", len(got), len(want))
			}
		})
	}
}

func TestFlushedErrCorruptLazy(t *testing.T) {
	warm := make([]byte, 64<<10)
	for i := range warm {
		warm[i] = byte(1 + i%127)
	}
	prefix := make([]byte, 65500)
	for i := range prefix {
		prefix[i] = byte('A' + i%26)
	}
	pkt := make([]byte, 0, len(prefix)+2)
	pkt = append(pkt, prefix...)
	pkt = append(pkt, 0xf8, 0x00) // offset 0 -> ErrCorrupt after prefix

	var a Decompressor
	var b refDecompressor
	if _, err := checkPair(t, "warm", &a, &b, encodeLiterals(warm), Compressed|AtFront|Type64K); err != nil {
		t.Fatal(err)
	}
	got, err := checkPair(t, "flushed corrupt", &a, &b, pkt, Compressed|Flushed|Type64K)
	if err != ErrCorrupt || got != nil {
		t.Fatalf("got (%d bytes, %v), want ErrCorrupt", len(got), err)
	}
	if a.pos != 0 || a.valid != len(prefix) {
		t.Fatalf("after corrupt flush: pos=%d valid=%d, want 0/%d", a.pos, a.valid, len(prefix))
	}
	// A wrapped match from the tail sees the 64 written prefix bytes
	// before the lazily zeroed tail, then wraps over its own output.
	w := &bitWriter{}
	w.putMatch(100, 150, true)
	got, err = checkPair(t, "after corrupt wrap", &a, &b, w.flush(), Compressed|AtFront|Type64K)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]byte, 150)
	copy(want[0:64], prefix[len(prefix)-64:])
	copy(want[100:150], prefix[len(prefix)-64:len(prefix)-14])
	if !bytes.Equal(got, want) {
		t.Fatalf("wrap after corrupt mismatch:\n got %q\nwant %q", got, want)
	}
}

func TestFlushedTypeSwitchLazy(t *testing.T) {
	var a Decompressor
	var b refDecompressor
	warm64 := make([]byte, 64<<10)
	for i := range warm64 {
		warm64[i] = byte(1 + i%127)
	}
	if _, err := checkPair(t, "warm 64K", &a, &b, encodeLiterals(warm64), Compressed|AtFront|Type64K); err != nil {
		t.Fatal(err)
	}
	// Full 64K valid -> fresh 8K history must reset valid and clear.
	if _, err := checkPair(t, "switch to 8K", &a, &b, []byte("abcdefgh"), Compressed|AtFront|Type8K); err != nil {
		t.Fatal(err)
	}
	warm8 := make([]byte, 8<<10)
	for i := range warm8 {
		warm8[i] = byte(1 + i%127)
	}
	if _, err := checkPair(t, "warm 8K", &a, &b, encodeLiterals(warm8), Compressed|AtFront|Type8K); err != nil {
		t.Fatal(err)
	}
	payload8 := make([]byte, 64)
	for i := range payload8 {
		payload8[i] = byte('a' + i%26)
	}
	if _, err := checkPair(t, "flush 8K", &a, &b, encodeLiterals(payload8), Compressed|Flushed|Type8K); err != nil {
		t.Fatal(err)
	}
	w := &bitWriter{}
	w.putMatch(64+100, 100, false)
	got, err := checkPair(t, "wrap 8K", &a, &b, w.flush(), Compressed|Type8K)
	if err != nil || !bytes.Equal(got, make([]byte, 100)) {
		t.Fatalf("wrap 8K: len=%d err=%v", len(got), err)
	}
	payload64 := make([]byte, 1<<10)
	for i := range payload64 {
		payload64[i] = byte('a' + i%26)
	}
	if _, err := checkPair(t, "flush 64K", &a, &b, encodeLiterals(payload64), Compressed|Flushed|Type64K); err != nil {
		t.Fatal(err)
	}
	w = &bitWriter{}
	w.putMatch(1<<10+100, 200, true)
	got, err = checkPair(t, "wrap 64K", &a, &b, w.flush(), Compressed|Type64K)
	if err != nil {
		t.Fatal(err)
	}
	want64 := append(make([]byte, 100), payload64[:100]...)
	if !bytes.Equal(got, want64) {
		t.Fatalf("wrap 64K: len=%d err=%v", len(got), err)
	}
	if _, err := checkPair(t, "back to 8K", &a, &b, []byte("0123456789abcdef"), Compressed|AtFront|Type8K); err != nil {
		t.Fatal(err)
	}
}

func TestAsciiLiteralRuns(t *testing.T) {
	for _, n := range []int{0, 1, 7, 8, 9, 15, 16, 17, 63, 64, 65, 4096, 65536} {
		t.Run(fmt.Sprintf("len%d", n), func(t *testing.T) {
			src := make([]byte, n)
			for i := range src {
				src[i] = byte(i*7) & 0x7f
			}
			var a Decompressor
			var b refDecompressor
			got, err := checkPair(t, "ascii", &a, &b, encodeLiterals(src), Compressed|AtFront|Type64K)
			if err != nil || !bytes.Equal(got, src) {
				t.Fatalf("len=%d err=%v equal=%v", n, err, bytes.Equal(got, src))
			}
		})
	}
}

func mixedStream(n int, big bool) []byte {
	w := &bitWriter{}
	for i := 0; i < 8; i++ {
		w.putLiteral(byte('A' + i))
	}
	if big {
		w.putMatch(1, 3, true)
		w.putMatch(1, 3, true)
	} else {
		w.putMatch(1, 8, false)
	}
	for i := 0; i < n; i++ {
		w.putLiteral(byte('a' + i%26))
	}
	w.putLiteral(0x80)
	for i := 0; i < n; i++ {
		w.putLiteral(byte(0x20 + i%48))
	}
	w.putMatch(1, 17, big)
	for i := 0; i < n; i++ {
		w.putLiteral(byte(i % 96))
	}
	w.putLiteral(0xff)
	w.putMatch(8, 65, big)
	for i := 0; i < n; i++ {
		w.putLiteral(byte('0' + i%10))
	}
	return w.flush()
}

func TestMixedLiteralMatches(t *testing.T) {
	lengths := []int{0, 1, 7, 8, 9, 15, 16, 17, 63, 64, 65, 4096}
	for _, big := range []bool{true, false} {
		for _, n := range lengths {
			if !big && 98+4*n > 8<<10 {
				continue
			}
			name := fmt.Sprintf("8K/%d", n)
			flags := byte(Compressed | AtFront | Type8K)
			base := 100
			if big {
				name = fmt.Sprintf("64K/%d", n)
				flags = Compressed | AtFront | Type64K
				base = 98
			}
			t.Run(name, func(t *testing.T) {
				var a Decompressor
				var b refDecompressor
				got, err := checkPair(t, name, &a, &b, mixedStream(n, big), flags)
				if err != nil {
					t.Fatal(err)
				}
				if len(got) != base+4*n {
					t.Fatalf("output length %d, want %d", len(got), base+4*n)
				}
			})
		}
	}
}

func TestFullHistoryAsciiRunAfterMixed(t *testing.T) {
	var a Decompressor
	var b refDecompressor
	if _, err := checkPair(t, "mixed", &a, &b, mixedStream(65, true), Compressed|AtFront|Type64K); err != nil {
		t.Fatal(err)
	}
	src := make([]byte, 64<<10)
	for i := range src {
		src[i] = byte(0x20 + i%95)
	}
	got, err := checkPair(t, "full ascii flush", &a, &b, encodeLiterals(src), Compressed|Flushed|Type64K)
	if err != nil || !bytes.Equal(got, src) {
		t.Fatalf("full ascii: len=%d err=%v", len(got), err)
	}
}

func TestHistoryOverflowBoundary(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hLen  int
		flags byte
	}{
		{"8K", 8 << 10, Type8K},
		{"64K", 64 << 10, Type64K},
	} {
		for _, delta := range []int{-1, 0, 1} {
			n := tc.hLen + delta
			t.Run(fmt.Sprintf("%s/%d", tc.name, delta), func(t *testing.T) {
				src := make([]byte, n)
				for i := range src {
					src[i] = byte(0x20 + i%95)
				}
				var a Decompressor
				var b refDecompressor
				got, err := checkPair(t, tc.name, &a, &b, encodeLiterals(src), Compressed|AtFront|tc.flags)
				if delta <= 0 {
					if err != nil || !bytes.Equal(got, src) {
						t.Fatalf("got len=%d err=%v want success", len(got), err)
					}
					if a.pos != n {
						t.Fatalf("pos=%d want %d", a.pos, n)
					}
					return
				}
				if err != ErrCorrupt || got != nil {
					t.Fatalf("got len=%d err=%v want ErrCorrupt", len(got), err)
				}
				if a.pos != 0 {
					t.Fatalf("pos=%d mutated on overflow, want 0", a.pos)
				}
			})
		}
	}
}
