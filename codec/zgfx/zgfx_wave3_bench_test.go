package zgfx

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func BenchmarkWave3_Zgfx_DecompressAppend_Single(b *testing.B) {
	src := uiLike(65000, 1)
	msg := append([]byte{segmentedSingle}, encodeSegment(src)...)
	z := NewDecompressor()
	dst := make([]byte, 0, len(src))
	got, err := z.DecompressAppend(dst[:0], msg)
	if err != nil || !bytes.Equal(got, src) {
		b.Fatalf("roundtrip: %v", err)
	}
	dst = got[:0]

	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var err error
		if dst, err = z.DecompressAppend(dst[:0], msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWave3_Zgfx_DecompressAppend_Multipart(b *testing.B) {
	src := uiLike(16*65000, 2)
	le := binary.LittleEndian
	msg := []byte{segmentedMultipart}
	msg = le.AppendUint16(msg, 16)
	msg = le.AppendUint32(msg, uint32(len(src)))
	for i := range 16 {
		seg := encodeSegment(src[i*65000 : (i+1)*65000])
		msg = le.AppendUint32(msg, uint32(len(seg)))
		msg = append(msg, seg...)
	}
	z := NewDecompressor()
	dst := make([]byte, 0, len(src))
	got, err := z.DecompressAppend(dst[:0], msg)
	if err != nil || !bytes.Equal(got, src) {
		b.Fatalf("roundtrip: %v", err)
	}
	dst = got[:0]

	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var err error
		if dst, err = z.DecompressAppend(dst[:0], msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWave3_Zgfx_DecompressAppend_RingWraparound(b *testing.B) {
	const segs = 48
	const segSize = 64000
	src := uiLike(segs*segSize, 24)
	le := binary.LittleEndian
	msg := []byte{segmentedMultipart}
	msg = le.AppendUint16(msg, segs)
	msg = le.AppendUint32(msg, uint32(len(src)))
	for i := range segs {
		seg := encodeSegment(src[i*segSize : (i+1)*segSize])
		msg = le.AppendUint32(msg, uint32(len(seg)))
		msg = append(msg, seg...)
	}
	z := NewDecompressor()
	dst := make([]byte, 0, len(src))
	got, err := z.DecompressAppend(dst[:0], msg)
	if err != nil || !bytes.Equal(got, src) {
		b.Fatalf("roundtrip: %v", err)
	}
	dst = got[:0]

	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var err error
		if dst, err = z.DecompressAppend(dst[:0], msg); err != nil {
			b.Fatal(err)
		}
	}
}
