package encoding

import (
	"bytes"
	"testing"
)

func TestBerIntegerTwoComplementRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		val  int
		want []byte
	}{
		{"zero", 0, []byte{0x02, 0x01, 0x00}},
		{"max_int8", 127, []byte{0x02, 0x01, 0x7f}},
		{"128", 128, []byte{0x02, 0x02, 0x00, 0x80}},
		{"min_int8", -128, []byte{0x02, 0x01, 0x80}},
		{"minus_1", -1, []byte{0x02, 0x01, 0xff}},
		{"minus_129", -129, []byte{0x02, 0x02, 0xff, 0x7f}},
		{"max_int16", 32767, []byte{0x02, 0x02, 0x7f, 0xff}},
		{"32768", 32768, []byte{0x02, 0x03, 0x00, 0x80, 0x00}},
		{"65535", 65535, []byte{0x02, 0x03, 0x00, 0xff, 0xff}},
		{"min_int16", -32768, []byte{0x02, 0x02, 0x80, 0x00}},
		{"minus_32769", -32769, []byte{0x02, 0x03, 0xff, 0x7f, 0xff}},
		{"max_int32", 0x7fffffff, []byte{0x02, 0x04, 0x7f, 0xff, 0xff, 0xff}},
		{"min_int32", -0x80000000, []byte{0x02, 0x04, 0x80, 0x00, 0x00, 0x00}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			BerWriteInteger(tc.val, &buf)
			if !bytes.Equal(buf.Bytes(), tc.want) {
				t.Fatalf("BerWriteInteger(%d) = %x, want %x", tc.val, buf.Bytes(), tc.want)
			}
			got, err := BerReadInteger(&buf)
			if err != nil {
				t.Fatalf("BerReadInteger(%x): %v", tc.want, err)
			}
			if got != tc.val {
				t.Fatalf("BerReadInteger(%x) = %d, want %d", tc.want, got, tc.val)
			}
		})
	}
}

func TestBerReadWriteOther(t *testing.T) {
	var buf bytes.Buffer
	BerWriteInteger16(0x1234, &buf)
	got16, err := BerReadInteger16(&buf)
	if err != nil || got16 != 0x1234 {
		t.Fatalf("BerReadInteger16 = (%#x, %v), want (0x1234, nil)", got16, err)
	}

	// Truncated BER reads must return errors instead of zero values.
	if _, err := BerReadEnumerated(bytes.NewReader([]byte{TagEnumerated, 0x01})); err == nil {
		t.Fatal("BerReadEnumerated accepted truncated input")
	}
	if _, err := BerReadInteger(bytes.NewReader([]byte{TagInteger, 0x02, 0x01})); err == nil {
		t.Fatal("BerReadInteger accepted truncated input")
	}
	if _, err := BerReadInteger(bytes.NewReader([]byte{TagInteger, 0x00})); err == nil {
		t.Fatal("BerReadInteger accepted zero-length integer")
	}
	if _, err := BerReadInteger16(bytes.NewReader([]byte{TagInteger, 0x02, 0x01})); err == nil {
		t.Fatal("BerReadInteger16 accepted truncated input")
	}
	if _, err := BerReadApplicationTag(bytes.NewReader([]byte{0x00, 0x65})); err == nil {
		t.Fatal("BerReadApplicationTag accepted invalid identifier")
	}
	if _, err := BerReadLength(bytes.NewReader([]byte{0x83, 0x01, 0x02, 0x03})); err == nil {
		t.Fatal("BerReadLength accepted 3-byte length")
	}

	buf.Reset()
	BerWriteApplicationTag(101, 200, &buf)
	tag, err := BerReadApplicationTag(&buf)
	if err != nil || tag != 101 {
		t.Fatalf("BerReadApplicationTag = (%d, %v), want (101, nil)", tag, err)
	}
	ln, err := BerReadLength(&buf)
	if err != nil || ln != 200 {
		t.Fatalf("BerReadLength = (%d, %v), want (200, nil)", ln, err)
	}

	buf.Reset()
	BerWriteBoolean(true, &buf)
	ok, err := BerReadUniversalTag(TagBoolean, false, &buf)
	if err != nil || !ok {
		t.Fatalf("BerReadUniversalTag(Boolean) = (%v, %v)", ok, err)
	}
}

func TestPerReadWrite(t *testing.T) {
	// Length round-trip (short and long) and fragmented rejection.
	for _, want := range []uint16{0, 1, 127, 128, 0x3fff} {
		var buf bytes.Buffer
		PerWriteLength(want, &buf)
		got, err := PerReadLength(&buf)
		if err != nil || got != int(want) {
			t.Fatalf("PerLength(%d) = (%d, %v)", want, got, err)
		}
	}
	if _, err := PerReadLength(bytes.NewReader([]byte{0xC0})); err == nil {
		t.Fatal("PerReadLength accepted fragmented length 0xC0")
	}
	if _, err := PerReadLength(bytes.NewReader([]byte{0xC1, 0x00})); err == nil {
		t.Fatal("PerReadLength accepted fragmented length 0xC1")
	}

	// Truncated PER reads must return errors.
	if _, err := PerReadChoice(bytes.NewReader(nil)); err == nil {
		t.Fatal("PerReadChoice accepted empty input")
	}
	if _, err := PerReadEnumerates(bytes.NewReader(nil)); err == nil {
		t.Fatal("PerReadEnumerates accepted empty input")
	}
	if _, err := PerReadNumberOfSet(bytes.NewReader(nil)); err == nil {
		t.Fatal("PerReadNumberOfSet accepted empty input")
	}
	if _, err := PerReadInteger(bytes.NewReader([]byte{0x02, 0x01})); err == nil {
		t.Fatal("PerReadInteger accepted truncated input")
	}
	if _, err := PerReadOctetStream([]byte("ab"), -1, bytes.NewReader([]byte{0x00})); err == nil {
		t.Fatal("PerReadOctetStream accepted negative minValue")
	}

	// Integer round-trips.
	for _, v := range []int{0, 42, 255, 256, 65535, 65536} {
		var buf bytes.Buffer
		PerWriteInteger(v, &buf)
		got, err := PerReadInteger(&buf)
		if err != nil || got != v {
			t.Fatalf("PerInteger(%d) = (%d, %v)", v, got, err)
		}
	}

	// PerWriteNumericString with len < minValue and non-digits must not underflow.
	var buf bytes.Buffer
	PerWriteNumericString("1a!", 5, &buf)
	if got := buf.Bytes(); !bytes.Equal(got, []byte{0x00, 0x10, 0x00}) {
		t.Fatalf("PerWriteNumericString(\"1a!\", 5) = %x, want 001000", got)
	}

	// PerWriteOctetStream with len < minValue writes length 0 + raw bytes.
	buf.Reset()
	PerWriteOctetStream("ab", 4, &buf)
	if got := buf.Bytes(); !bytes.Equal(got, []byte{0x00, 'a', 'b'}) {
		t.Fatalf("PerWriteOctetStream(\"ab\", 4) = %x, want 006162", got)
	}
	// Normal octet stream round-trip.
	buf.Reset()
	PerWriteOctetStream("McDn", 4, &buf)
	ok, err := PerReadOctetStream([]byte("McDn"), 4, &buf)
	if err != nil || !ok {
		t.Fatalf("PerReadOctetStream = (%v, %v), want (true, nil)", ok, err)
	}

	// PerWritePadding with non-positive length is a no-op.
	buf.Reset()
	PerWritePadding(0, &buf)
	PerWritePadding(-5, &buf)
	if buf.Len() != 0 {
		t.Fatalf("PerWritePadding wrote %d bytes for non-positive lengths", buf.Len())
	}
	PerWritePadding(3, &buf)
	if !bytes.Equal(buf.Bytes(), []byte{0, 0, 0}) {
		t.Fatalf("PerWritePadding(3) = %x", buf.Bytes())
	}

	// OID round-trip.
	oid := [6]byte{0, 0, 20, 124, 0, 1}
	buf.Reset()
	PerWriteObjectIdentifier(oid, &buf)
	ok, err = PerReadObjectIdentifier(oid, &buf)
	if err != nil || !ok {
		t.Fatalf("PerReadObjectIdentifier = (%v, %v), want (true, nil)", ok, err)
	}
}
