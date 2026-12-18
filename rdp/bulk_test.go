package rdp

import (
	"bytes"
	"testing"
)

func TestDecompressFastPath(t *testing.T) {
	// "abc" compressed: a byte under 0x80 is a literal of itself, 0 + 7 bits.
	lits := []byte("abc")
	plain := []byte{0x01, 2, 0, 'x', 'y'}
	// Compressed: the header's compression bits, flags, size, data.
	comp := append([]byte{0x0b | 0x80, 0x20 | 0x40 | 0x01, byte(len(lits)), 0}, lits...)
	var c Client
	got, err := c.decompressFastPath(append(append([]byte{}, plain...), comp...))
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]byte{}, plain...), 0x0b, 3, 0, 'a', 'b', 'c')
	if !bytes.Equal(got, want) {
		t.Errorf("got % x\nwant % x", got, want)
	}
	// Nothing compressed: the same bytes.
	if got, _ := c.decompressFastPath(plain); !bytes.Equal(got, plain) {
		t.Errorf("plain % x", got)
	}
	if _, err := c.decompressFastPath(comp[:3]); err == nil {
		t.Error("decoded a short update")
	}
}
