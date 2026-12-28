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
