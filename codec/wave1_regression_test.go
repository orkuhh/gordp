package codec

import (
	"bytes"
	"encoding/binary"
	"math"
	"sync"
	"testing"
)

func TestPaletteNilToRGBA(t *testing.T) {
	var p *Palette
	dst := bytes.Repeat([]byte{0xAA}, 8)
	p.ToRGBA([]byte{0, 1}, dst)
	if !bytes.Equal(dst, bytes.Repeat([]byte{0xAA}, 8)) {
		t.Fatalf("nil Palette.ToRGBA mutated dst: %x", dst)
	}
}

func TestFlipVerticalBadDimensions(t *testing.T) {
	orig := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	buf := bytes.Clone(orig)
	for _, tc := range []struct{ w, h, bpp int }{
		{0, 2, 4},
		{-1, 2, 4},
		{2, 0, 4},
		{2, -2, 4},
		{2, 2, 0},
		{2, 2, -4},
		{math.MaxInt, 2, 4},
		{2, 2, math.MaxInt},
		{3, 2, 2}, // needs 12 > 8
	} {
		FlipVertical(buf, tc.w, tc.h, tc.bpp)
		if !bytes.Equal(buf, orig) {
			t.Fatalf("FlipVertical(%+v) mutated buf: %x", tc, buf)
		}
	}
}

func TestExtractRunLengthNegativeIdx(t *testing.T) {
	src := []byte{0x21, 0x05, 0x06}
	cases := []struct {
		code    uint
		idx     int
		wantLen int
		wantNxt int
	}{
		{RegularBgRun, -1, 0x21 + 32, 1},
		{RegularBgRun, -2, 32, 0},
		{RegularBgRun, -10, 32, -8},
		{RegularFgBgImage, -1, 0x21 + 1, 1},
		{RegularFgBgImage, -2, 1, 0},
		{RegularFgBgImage, -10, 1, -8},
		{LiteSetFgFgRun, -1, 0x21 + 16, 1},
		{LiteSetFgFgRun, -2, 16, 0},
		{LiteSetFgFgRun, -10, 16, -8},
		{LiteSetFgFgBgImage, -1, 0x21 + 1, 1},
		{LiteSetFgFgBgImage, -2, 1, 0},
		{LiteSetFgFgBgImage, -10, 1, -8},
		{MegaMegaBgRun, -1, 0x0521, 2},
		{MegaMegaBgRun, -2, 0x2100, 1},
		{MegaMegaBgRun, -10, 0, -7},
		{SpecialFgBg1, -1, 0, 0},
		{SpecialFgBg1, -2, 0, -1},
		{SpecialFgBg1, -10, 0, -9},
	}
	for _, tc := range cases {
		gotLen, gotNxt := ExtractRunLength(tc.code, src, tc.idx)
		if gotLen != tc.wantLen || gotNxt != tc.wantNxt {
			t.Errorf("ExtractRunLength(code=0x%x, idx=%d) = (%d, %d), want (%d, %d)",
				tc.code, tc.idx, gotLen, gotNxt, tc.wantLen, tc.wantNxt)
		}
	}
}

func TestRLEUnalignedDestAndFgBg(t *testing.T) {
	// RegularFgBgImage (0x44 = code 2, length 4 -> 32 pixels) into unaligned destinations.
	src := []byte{0x44, 0xFF, 0xAA, 0x55, 0x0F}
	for _, tc := range []struct {
		name string
		fn   func(src, dst []byte, rowDelta int) bool
		sz   int
		rd   int
	}{
		{"16-bit odd len", RLEDecompress16, 5, 4},
		{"24-bit unaligned len", RLEDecompress24, 5, 6},
		{"32-bit unaligned len", RLEDecompress32, 6, 8},
	} {
		dst := make([]byte, tc.sz)
		if !tc.fn(src, dst, tc.rd) {
			t.Errorf("%s failed", tc.name)
		}
	}
}

func TestNSCodecHugePlaneCountRejected(t *testing.T) {
	hdr := make([]byte, 20)
	binary.LittleEndian.PutUint32(hdr[0:], 0xFFFFFFFF)
	binary.LittleEndian.PutUint32(hdr[4:], 1)
	binary.LittleEndian.PutUint32(hdr[8:], 1)
	binary.LittleEndian.PutUint32(hdr[12:], 0)
	hdr[16] = 1
	dst := make([]byte, 4)
	if err := DecodeNSCodecInto(dst, 4, hdr, 1, 1, false); err == nil {
		t.Fatal("accepted 0xFFFFFFFF plane byte count")
	}
}

func TestPutPooledBufDropsOversized(t *testing.T) {
	var pool sync.Pool
	// sync.Pool.Put may randomly drop entries under -race (~25%), so try multiple
	// puts to verify small buffers are admitted without flaking under -race.
	small := make([]byte, 1024)
	admitted := false
	for range 64 {
		putPooledBuf(&pool, &small)
		if pool.Get() != nil {
			admitted = true
			break
		}
	}
	if !admitted {
		t.Fatal("small buffer was never admitted to pool")
	}
	huge := make([]byte, maxPooledBufferCap+1)
	for range 16 {
		putPooledBuf(&pool, &huge)
		if pool.Get() != nil {
			t.Fatal("oversized buffer was retained in pool")
		}
	}
}
