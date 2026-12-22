package codec

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"io"
	"testing"
)

// Ports of FreeRDP's TestFreeRDPCodecPlanar.c (Apache-2.0, FreeRDP
// contributors). FreeRDP's test encodes each source bitmap with its planar
// encoder (flags NA|RLE, bottom-up like a bitmap update) and checks the
// result against planar-enc-*.bin; here those encoded streams are decoded
// and checked against the source bitmaps they were made from.

func planarVector(t *testing.T, name string) []byte {
	t.Helper()
	s, ok := planarFreeRDPVectors[name]
	if !ok {
		t.Fatalf("no vector %s", name)
	}
	z, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	r, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return b
}

func flipRowsRGBA(p []byte, w, h int) []byte {
	out := make([]byte, len(p))
	for y := range h {
		copy(out[y*w*4:(y+1)*w*4], p[(h-1-y)*w*4:(h-y)*w*4])
	}
	return out
}

func comparePlanarRGBA(t *testing.T, name string, got, want []byte, w int) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: got %d bytes, want %d", name, len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			p := i / 4
			t.Fatalf("%s: pixel (%d,%d) channel %d: got %#x want %#x", name, p%w, p/w, i%4, got[i], want[i])
		}
	}
}

func TestPlanarFreeRDPVectorsRGBX32(t *testing.T) {
	for _, n := range []string{
		"TEST_RLE_BITMAP_EXPERIMENTAL_01",
		"TEST_RLE_BITMAP_EXPERIMENTAL_02",
		"TEST_RLE_BITMAP_EXPERIMENTAL_03",
	} {
		t.Run(n, func(t *testing.T) {
			const w, h = 64, 64
			src := planarVector(t, "bmp-"+n) // PIXEL_FORMAT_RGBX32: bytes R, G, B, X
			enc := planarVector(t, "enc-"+n)
			if enc[0] != PlanarFlagRLE|PlanarFlagNoAlpha {
				t.Fatalf("format header %#x", enc[0])
			}
			want := make([]byte, len(src))
			copy(want, src)
			for i := 3; i < len(want); i += 4 {
				want[i] = 0xFF // NA: alpha is 255
			}

			// Bitmap update path: bottom-up stream, top-down result.
			comparePlanarRGBA(t, n+" DecompressPlanar", DecompressPlanar(enc, w, h), want, w)

			// Stream order (graphics pipeline): the stream's first row is
			// the source's bottom row, since the encoder wrote bottom-up.
			got, err := DecodePlanar(enc, w, h)
			if err != nil {
				t.Fatal(err)
			}
			comparePlanarRGBA(t, n+" DecodePlanar", got, flipRowsRGBA(want, w, h), w)

			// And through ProcessBitmap, as a 32 bpp compressed bitmap update.
			comparePlanarRGBA(t, n+" ProcessBitmap", ProcessBitmap(enc, w, h, 32, true, w*4, true), want, w)
		})
	}
}

func clampByte(v int) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}

func TestPlanarFreeRDPVector16bpp(t *testing.T) {
	const w, h = 32, 32
	src := planarVector(t, "bmp-TEST_RLE_UNCOMPRESSED_BITMAP_16BPP") // PIXEL_FORMAT_RGB16, little endian
	enc := planarVector(t, "enc-TEST_RLE_UNCOMPRESSED_BITMAP_16BPP")
	want := make([]byte, w*h*4)
	for i := range w * h {
		c := uint16(src[2*i]) | uint16(src[2*i+1])<<8
		r := int(c>>11) & 0x1F
		g := int(c>>5) & 0x3F
		b := int(c) & 0x1F
		// FreeRDPSplitColor's RGB16 expansion (libfreerdp/codec/color.c).
		want[4*i] = clampByte(r<<3 + r/4)
		want[4*i+1] = clampByte(g<<2 + g/8)
		want[4*i+2] = clampByte(b<<3 + b/4)
		want[4*i+3] = 0xFF
	}
	comparePlanarRGBA(t, "16bpp", DecompressPlanar(enc, w, h), want, w)
}
