package fastpath

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func buildUpdate(code UpdateCode, frag, comp, compFlags uint8, payload []byte) []byte {
	hdrByte := byte(code) | (frag&0x03)<<4 | (comp&0x03)<<6
	out := []byte{hdrByte}
	if comp&CompressionUsed != 0 {
		out = append(out, compFlags)
	}
	out = binary.LittleEndian.AppendUint16(out, uint16(len(payload)))
	return append(out, payload...)
}

func TestNextUpdate(t *testing.T) {
	u1 := buildUpdate(UpdatePtrPosition, FragmentSingle, 0, 0, []byte{10, 0, 20, 0})
	u2 := buildUpdate(UpdateBitmap, FragmentFirst, CompressionUsed, 0x20, []byte{0xAA, 0xBB})
	stream := append(append([]byte(nil), u1...), u2...)

	hdr1, p1, rest, err := NextUpdate(stream)
	if err != nil {
		t.Fatalf("NextUpdate 1: %v", err)
	}
	if hdr1.Code != UpdatePtrPosition || hdr1.Fragmentation != FragmentSingle || hdr1.Compression != 0 {
		t.Fatalf("unexpected hdr1: %+v", hdr1)
	}
	if !bytes.Equal(p1, []byte{10, 0, 20, 0}) {
		t.Fatalf("unexpected p1: %x", p1)
	}

	hdr2, p2, rest, err := NextUpdate(rest)
	if err != nil {
		t.Fatalf("NextUpdate 2: %v", err)
	}
	if hdr2.Code != UpdateBitmap || hdr2.Fragmentation != FragmentFirst || hdr2.Compression != CompressionUsed || hdr2.CompressionFlags != 0x20 {
		t.Fatalf("unexpected hdr2: %+v", hdr2)
	}
	if !bytes.Equal(p2, []byte{0xAA, 0xBB}) || len(rest) != 0 {
		t.Fatalf("unexpected p2=%x rest=%x", p2, rest)
	}

	if _, _, _, err := NextUpdate([]byte{0x01, 0x02}); err == nil {
		t.Fatal("accepted 2-byte update")
	}
	if _, _, _, err := NextUpdate([]byte{byte(CompressionUsed << 6), 0x00, 0x00}); err == nil {
		t.Fatal("accepted 3-byte compressed update")
	}
	if _, _, _, err := NextUpdate([]byte{0x01, 0x05, 0x00, 0xAA}); err == nil {
		t.Fatal("accepted truncated update payload")
	}
}

func TestParseBitmapUpdate(t *testing.T) {
	le := binary.LittleEndian
	var raw []byte
	raw = le.AppendUint16(raw, updateTypeBitmap)
	raw = le.AppendUint16(raw, 2)
	data1 := []byte{1, 2, 3, 4}
	raw = le.AppendUint16(raw, 0)
	raw = le.AppendUint16(raw, 0)
	raw = le.AppendUint16(raw, 15)
	raw = le.AppendUint16(raw, 15)
	raw = le.AppendUint16(raw, 16)
	raw = le.AppendUint16(raw, 16)
	raw = le.AppendUint16(raw, 32)
	raw = le.AppendUint16(raw, BitmapFlagCompressed|BitmapFlagNoCompressionHdr)
	raw = le.AppendUint16(raw, uint16(len(data1)))
	raw = append(raw, data1...)

	data2 := []byte{9, 8}
	raw = le.AppendUint16(raw, 16)
	raw = le.AppendUint16(raw, 32)
	raw = le.AppendUint16(raw, 31)
	raw = le.AppendUint16(raw, 47)
	raw = le.AppendUint16(raw, 16)
	raw = le.AppendUint16(raw, 16)
	raw = le.AppendUint16(raw, 24)
	raw = le.AppendUint16(raw, 0)
	raw = le.AppendUint16(raw, uint16(len(data2)))
	raw = append(raw, data2...)

	rects, err := ParseBitmapUpdate(raw)
	if err != nil {
		t.Fatalf("ParseBitmapUpdate: %v", err)
	}
	if len(rects) != 2 {
		t.Fatalf("len(rects) = %d, want 2", len(rects))
	}
	if rects[0].BitsPerPixel != 32 || !bytes.Equal(rects[0].Data, data1) {
		t.Fatalf("unexpected rect[0]: %+v", rects[0])
	}
	if rects[1].DestLeft != 16 || rects[1].DestTop != 32 || !bytes.Equal(rects[1].Data, data2) {
		t.Fatalf("unexpected rect[1]: %+v", rects[1])
	}
	// Verify zero-copy aliasing.
	rects[0].Data[0] = 0xEE
	if raw[22] != 0xEE {
		t.Fatal("BitmapRect.Data copied instead of aliasing payload")
	}

	if _, err := ParseBitmapUpdate(raw[:3]); err == nil {
		t.Fatal("accepted short bitmap update")
	}
	badType := append([]byte(nil), raw...)
	le.PutUint16(badType[0:2], 0x0002)
	if _, err := ParseBitmapUpdate(badType); err == nil {
		t.Fatal("accepted wrong updateType")
	}
	badCount := []byte{1, 0, 0xFF, 0x00}
	if _, err := ParseBitmapUpdate(badCount); err == nil {
		t.Fatal("accepted excessive rectangle count")
	}
	if _, err := ParseBitmapUpdate(raw[:len(raw)-1]); err == nil {
		t.Fatal("accepted truncated rectangle data")
	}
}

func TestPointerParsers(t *testing.T) {
	le := binary.LittleEndian

	pos, err := ParsePointerPosition([]byte{0x10, 0x00, 0x20, 0x01})
	if err != nil || pos != (PointerPosition{X: 16, Y: 288}) {
		t.Fatalf("ParsePointerPosition = (%+v, %v)", pos, err)
	}
	if _, err := ParsePointerPosition([]byte{1, 2, 3}); err == nil {
		t.Fatal("accepted short pointer position")
	}

	xorMask := []byte{0xAA, 0xBB, 0xCC, 0xDD}
	andMask := []byte{0x0F, 0xF0}
	var colorRaw []byte
	colorRaw = le.AppendUint16(colorRaw, 5)
	colorRaw = le.AppendUint16(colorRaw, 2)
	colorRaw = le.AppendUint16(colorRaw, 3)
	colorRaw = le.AppendUint16(colorRaw, 16)
	colorRaw = le.AppendUint16(colorRaw, 16)
	colorRaw = le.AppendUint16(colorRaw, uint16(len(andMask)))
	colorRaw = le.AppendUint16(colorRaw, uint16(len(xorMask)))
	colorRaw = append(colorRaw, xorMask...)
	colorRaw = append(colorRaw, andMask...)

	cp, err := ParseColorPointer(colorRaw)
	if err != nil {
		t.Fatalf("ParseColorPointer: %v", err)
	}
	if cp.CacheIndex != 5 || cp.HotSpotX != 2 || cp.HotSpotY != 3 || !bytes.Equal(cp.XorMask, xorMask) || !bytes.Equal(cp.AndMask, andMask) {
		t.Fatalf("unexpected ColorPointer: %+v", cp)
	}
	if _, err := ParseColorPointer(colorRaw[:13]); err == nil {
		t.Fatal("accepted short color pointer")
	}
	if _, err := ParseColorPointer(colorRaw[:len(colorRaw)-1]); err == nil {
		t.Fatal("accepted truncated color pointer")
	}

	newRaw := append(le.AppendUint16(nil, 32), colorRaw...)
	np, err := ParseNewPointer(newRaw)
	if err != nil || np.XorBpp != 32 || np.Color.CacheIndex != 5 || !bytes.Equal(np.Color.XorMask, xorMask) {
		t.Fatalf("ParseNewPointer = (%+v, %v)", np, err)
	}
	if _, err := ParseNewPointer(newRaw[:15]); err == nil {
		t.Fatal("accepted short new pointer")
	}
	if _, err := ParseNewPointer(newRaw[:len(newRaw)-1]); err == nil {
		t.Fatal("accepted truncated new pointer")
	}

	var largeRaw []byte
	largeRaw = le.AppendUint16(largeRaw, 32)
	largeRaw = le.AppendUint16(largeRaw, 9)
	largeRaw = le.AppendUint16(largeRaw, 4)
	largeRaw = le.AppendUint16(largeRaw, 8)
	largeRaw = le.AppendUint16(largeRaw, 96)
	largeRaw = le.AppendUint16(largeRaw, 96)
	largeRaw = le.AppendUint32(largeRaw, uint32(len(andMask)))
	largeRaw = le.AppendUint32(largeRaw, uint32(len(xorMask)))
	largeRaw = append(largeRaw, xorMask...)
	largeRaw = append(largeRaw, andMask...)

	lp, err := ParseLargePointer(largeRaw)
	if err != nil || lp.XorBpp != 32 || lp.CacheIndex != 9 || lp.Width != 96 || !bytes.Equal(lp.XorMask, xorMask) || !bytes.Equal(lp.AndMask, andMask) {
		t.Fatalf("ParseLargePointer = (%+v, %v)", lp, err)
	}
	if _, err := ParseLargePointer(largeRaw[:19]); err == nil {
		t.Fatal("accepted short large pointer")
	}
	if _, err := ParseLargePointer(largeRaw[:len(largeRaw)-1]); err == nil {
		t.Fatal("accepted truncated large pointer")
	}
	overflowRaw := append([]byte(nil), largeRaw...)
	le.PutUint32(overflowRaw[12:16], 0xFFFFFFFF)
	le.PutUint32(overflowRaw[16:20], 0xFFFFFFFF)
	if _, err := ParseLargePointer(overflowRaw); err == nil {
		t.Fatal("accepted overflowing large pointer lengths")
	}

	idx, err := ParseCachedPointer([]byte{0x07, 0x00})
	if err != nil || idx != 7 {
		t.Fatalf("ParseCachedPointer = (%d, %v)", idx, err)
	}
	if _, err := ParseCachedPointer([]byte{0x07}); err == nil {
		t.Fatal("accepted short cached pointer")
	}
}
