package codec

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"
)

func BenchmarkWave3_DecodePlanarInto_1080p(b *testing.B) {
	const w, h = 1920, 1080
	cw, ch := (w+1)/2, (h+1)/2
	yPlane := make([]byte, w*h)
	coPlane := make([]byte, cw*ch)
	cgPlane := make([]byte, cw*ch)
	for y := range h {
		for x := range w {
			yPlane[y*w+x] = byte((x / 32) ^ (y / 32))
		}
	}
	for i := range coPlane {
		coPlane[i] = byte(i%8) - 4
		cgPlane[i] = byte((i/4)%8) - 4
	}
	var buf bytes.Buffer
	buf.WriteByte(PlanarFlagNoAlpha | PlanarFlagRLE | PlanarFlagCS | 1)
	buf.Write(planarRLEEncode(yPlane, w, h))
	buf.Write(planarRLEEncode(coPlane, cw, ch))
	buf.Write(planarRLEEncode(cgPlane, cw, ch))
	src := buf.Bytes()
	dst := make([]byte, w*h*4)

	if err := DecodePlanarInto(dst, w*4, src, w, h, false); err != nil {
		b.Fatal(err)
	}

	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := DecodePlanarInto(dst, w*4, src, w, h, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWave3_DecodePlanarInto_1080p_CLL0_Text(b *testing.B) {
	const w, h = 1920, 1080
	rng := rand.New(rand.NewSource(41))
	rPlane := makeRealisticUIPlane(rng, w, h)
	gPlane := makeRealisticUIPlane(rng, w, h)
	bPlane := makeRealisticUIPlane(rng, w, h)
	var buf bytes.Buffer
	buf.WriteByte(PlanarFlagNoAlpha | PlanarFlagRLE)
	buf.Write(planarRLEEncode(rPlane, w, h))
	buf.Write(planarRLEEncode(gPlane, w, h))
	buf.Write(planarRLEEncode(bPlane, w, h))
	src := buf.Bytes()
	dst := make([]byte, w*h*4)

	if err := DecodePlanarInto(dst, w*4, src, w, h, false); err != nil {
		b.Fatal(err)
	}

	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := DecodePlanarInto(dst, w*4, src, w, h, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWave3_DecodeNSCodecInto_1080p_MixedRLE(b *testing.B) {
	const w, h = 1920, 1080
	rng := rand.New(rand.NewSource(51))
	rw := roundUpToMultiple(w, 8)
	rh := roundUpToMultiple(h, 2)
	yRLE := encodeMixedNSCRLE(makeRealisticUIPlane(rng, rw, h))
	coRLE := encodeMixedNSCRLE(makeRealisticUIPlane(rng, rw/2, rh/2))
	cgRLE := encodeMixedNSCRLE(makeRealisticUIPlane(rng, rw/2, rh/2))
	hdr := make([]byte, 20)
	binary.LittleEndian.PutUint32(hdr[0:], uint32(len(yRLE)))
	binary.LittleEndian.PutUint32(hdr[4:], uint32(len(coRLE)))
	binary.LittleEndian.PutUint32(hdr[8:], uint32(len(cgRLE)))
	hdr[16] = 1
	hdr[17] = 1
	stream := make([]byte, 0, len(hdr)+len(yRLE)+len(coRLE)+len(cgRLE))
	stream = append(stream, hdr...)
	stream = append(stream, yRLE...)
	stream = append(stream, coRLE...)
	stream = append(stream, cgRLE...)
	dst := make([]byte, w*h*4)

	if err := DecodeNSCodecInto(dst, w*4, stream, w, h, true); err != nil {
		b.Fatal(err)
	}

	b.SetBytes(w * h * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := DecodeNSCodecInto(dst, w*4, stream, w, h, true); err != nil {
			b.Fatal(err)
		}
	}
}
