package mppc

import (
	"bytes"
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
