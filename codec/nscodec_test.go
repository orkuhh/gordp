package codec

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestNSCodecRLEDecompress(t *testing.T) {
	for _, c := range []struct {
		name string
		in   []byte
		size int
		want []byte
	}{
		// As large as the plane: raw.
		{"raw", []byte{1, 2, 3, 4, 5}, 5, []byte{1, 2, 3, 4, 5}},
		// 7 repeated, a run of 3+2; then the last four bytes raw.
		{"run", []byte{7, 7, 3, 9, 8, 7, 6}, 9, []byte{7, 7, 7, 7, 7, 9, 8, 7, 6}},
		// Bytes that don't repeat stand for themselves: 1 and 2, then a
		// run of seven 3s, then the last four raw.
		{"literals", []byte{1, 2, 3, 3, 5, 4, 5, 6, 7}, 13, []byte{1, 2, 3, 3, 3, 3, 3, 3, 3, 4, 5, 6, 7}},
		// A long run: 0xFF, then its length in 32 bits.
		{"long run", append([]byte{5, 5, 0xff, 0x2c, 0x01, 0, 0}, 1, 2, 3, 4), 304, append(bytes.Repeat([]byte{5}, 300), 1, 2, 3, 4)},
		// Shorter than it says: none.
		{"truncated", []byte{7, 7, 9}, 20, nil},
	} {
		got := NSCodecRLEDecompress(c.in, c.size)
		if !bytes.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// nscStream makes an NSCodec stream of raw planes.
func nscStream(colorLoss, subsampling byte, planes ...[]byte) []byte {
	out := make([]byte, 20)
	for i, p := range planes {
		binary.LittleEndian.PutUint32(out[4*i:], uint32(len(p)))
	}
	out[16], out[17] = colorLoss, subsampling
	for _, p := range planes {
		out = append(out, p...)
	}
	return out
}

func TestDecodeNSCodecToRGBA(t *testing.T) {
	// One pixel: Y 100, Co +20, Cg -10, as signed bytes, no alpha plane.
	co, cg := int8(20), int8(-10)
	got := DecodeNSCodecToRGBA(nscStream(1, 0, []byte{100}, []byte{byte(co)}, []byte{byte(cg)}), 1, 1)
	// R = Y + Co - Cg, G = Y + Cg, B = Y - Co - Cg; alpha 255.
	if want := []byte{130, 90, 90, 255}; !bytes.Equal(got, want) {
		t.Errorf("pixel %v, want %v", got, want)
	}
	// Color loss 3 stores chroma shifted right by 2: it shifts back.
	got = DecodeNSCodecToRGBA(nscStream(3, 0, []byte{100}, []byte{5}, []byte{0}), 1, 1)
	if want := []byte{120, 100, 80, 255}; !bytes.Equal(got, want) {
		t.Errorf("color loss: %v, want %v", got, want)
	}
	// Chroma subsampling: luma rows of 8, chroma of 2×2 pixels.
	luma := make([]byte, 8*2)
	for i := range luma {
		luma[i] = 50
	}
	got = DecodeNSCodecToRGBA(nscStream(1, 1, luma, make([]byte, 4), make([]byte, 4)), 2, 2)
	if len(got) != 16 || got[12] != 50 || got[15] != 255 {
		t.Errorf("subsampled %v", got)
	}
	if DecodeNSCodecToRGBA(make([]byte, 10), 1, 1) != nil {
		t.Error("decoded a short stream")
	}
	if DecodeNSCodecToRGBA(nscStream(0, 0, []byte{1}, []byte{1}, []byte{1}), 1, 1) != nil {
		t.Error("decoded color loss 0")
	}
}

func clampByteNS(v int) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}

func TestClampByteNS(t *testing.T) {
	if clampByteNS(-5) != 0 || clampByteNS(300) != 255 || clampByteNS(77) != 77 {
		t.Error("clamp")
	}
}
