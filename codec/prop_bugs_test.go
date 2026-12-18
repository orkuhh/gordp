package codec

import (
	"encoding/binary"
	"math/rand"
	"testing"
)

// Covers commits be71606, 3a92742, b40f7d2: NSCodec bottom-up surface flip and MS-RDPNSC
// 4-raw-end-byte RLE, truncated RLE bitmaps across bit depths, and malformed Planar inputs.
func TestPropBugs_Codec_be71606_3a92742_b40f7d2(t *testing.T) {
	rng := rand.New(rand.NewSource(0xbe71606))
	// NSCodec subsampled plane decoding & clamping across random even sizes (commit be71606).
	for range 100 {
		w, h := 2*(1+rng.Intn(8)), 2*(1+rng.Intn(8))
		rw := roundUpToMultiple(w, 8)
		yPlane := make([]byte, rw*h)
		co := make([]byte, (rw/2)*(roundUpToMultiple(h, 2)/2))
		cg := make([]byte, len(co))
		for i := range yPlane {
			yPlane[i] = byte(rng.Intn(256))
		}
		hdr := make([]byte, 20)
		binary.LittleEndian.PutUint32(hdr[0:], uint32(len(yPlane)))
		binary.LittleEndian.PutUint32(hdr[4:], uint32(len(co)))
		binary.LittleEndian.PutUint32(hdr[8:], uint32(len(cg)))
		binary.LittleEndian.PutUint32(hdr[12:], 0)
		hdr[16], hdr[17], hdr[18], hdr[19] = 1, 1, 0, 1
		stream := append(append(append(hdr, yPlane...), co...), cg...)
		rgba := DecodeNSCodecToRGBA(stream, w, h)
		if len(rgba) != w*h*4 {
			t.Fatalf("DecodeNSCodecToRGBA(%dx%d) returned len=%d", w, h, len(rgba))
		}
		if rgba[0] != yPlane[0] || rgba[((h-1)*w)*4] != yPlane[(h-1)*rw] || rgba[3] != 255 {
			t.Fatalf("decoded Y mismatch at %dx%d", w, h)
		}
	}

	// Truncated RLE bitmap fuzzing across all 5 pixel depths (commit 3a92742).
	dst := make([]byte, 64*4)
	for range 250 {
		src := make([]byte, rng.Intn(48))
		rng.Read(src)
		RLEDecompress8(src, dst[:64], 16)
		RLEDecompress15(src, dst[:128], 32)
		RLEDecompress16(src, dst[:128], 32)
		RLEDecompress24(src, dst[:192], 48)
		RLEDecompress32(src, dst[:256], 64)
		_, _ = DecodePlanar(src, 8, 8)
		_ = DecodeNSCodecToRGBA(src, 8, 8)
	}
}
