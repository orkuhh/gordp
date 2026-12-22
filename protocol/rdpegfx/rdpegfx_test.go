package rdpegfx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestNextPDUStreamIteration(t *testing.T) {
	var stream []byte
	stream = AppendFrameAcknowledge(stream, 1, 42, 100)
	stream = AppendCapsAdvertise(stream, []CapSet{
		NewCapSet(CapVersion107, CapFlagThinClient|CapFlagScaledMapDisable),
		NewCapSet(CapVersion81, CapFlagAVC420Enabled),
	})

	hdr1, payload1, rest, err := NextPDU(stream)
	if err != nil {
		t.Fatalf("NextPDU 1: %v", err)
	}
	if hdr1.CmdID != CmdFrameAcknowledge || hdr1.PDULen != 20 || len(payload1) != 12 {
		t.Fatalf("unexpected hdr1=%+v len(payload)=%d", hdr1, len(payload1))
	}
	if binary.LittleEndian.Uint32(payload1[4:8]) != 42 {
		t.Fatalf("frameID mismatch: %x", payload1)
	}

	hdr2, payload2, rest, err := NextPDU(rest)
	if err != nil {
		t.Fatalf("NextPDU 2: %v", err)
	}
	if hdr2.CmdID != CmdCapsAdvertise || len(rest) != 0 {
		t.Fatalf("unexpected hdr2=%+v len(rest)=%d", hdr2, len(rest))
	}
	if binary.LittleEndian.Uint16(payload2[0:2]) != 2 {
		t.Fatalf("capsSetCount = %d, want 2", binary.LittleEndian.Uint16(payload2[0:2]))
	}

	if _, _, _, err := NextPDU(stream[:7]); !errors.Is(err, ErrShortHeader) {
		t.Fatalf("short header err = %v, want %v", err, ErrShortHeader)
	}
	badLen := make([]byte, 8)
	binary.LittleEndian.PutUint32(badLen[4:8], 4)
	if _, _, _, err := NextPDU(badLen); !errors.Is(err, ErrInvalidPDULen) {
		t.Fatalf("invalid PDULen err = %v, want %v", err, ErrInvalidPDULen)
	}
	if _, _, _, err := NextPDU(stream[:12]); !errors.Is(err, ErrTruncatedPDU) {
		t.Fatalf("truncated PDU err = %v, want %v", err, ErrTruncatedPDU)
	}
}

func TestBuilders(t *testing.T) {
	ack := BuildFrameAcknowledge(2, 7, 99)
	if got := AppendFrameAcknowledge(nil, 2, 7, 99); !bytes.Equal(ack, got) {
		t.Fatalf("BuildFrameAcknowledge != AppendFrameAcknowledge")
	}
	hdr, payload, rest, err := NextPDU(ack)
	if err != nil || len(rest) != 0 || hdr.CmdID != CmdFrameAcknowledge {
		t.Fatalf("frame ack NextPDU failed: hdr=%+v err=%v", hdr, err)
	}
	le := binary.LittleEndian
	if le.Uint32(payload[0:4]) != 2 || le.Uint32(payload[4:8]) != 7 || le.Uint32(payload[8:12]) != 99 {
		t.Fatalf("unexpected frame ack payload: %x", payload)
	}

	adv := BuildCapsAdvertise([]CapSet{NewCapSet(CapVersion106, CapFlagSmallCache)})
	hdr, payload, _, err = NextPDU(adv)
	if err != nil || hdr.CmdID != CmdCapsAdvertise {
		t.Fatalf("caps adv NextPDU failed: %+v %v", hdr, err)
	}
	if le.Uint16(payload[0:2]) != 1 || le.Uint32(payload[2:6]) != CapVersion106 || le.Uint32(payload[6:10]) != 4 {
		t.Fatalf("unexpected caps advertise payload: %x", payload)
	}
	cs, err := ParseCapsConfirm(payload[2:])
	if err != nil {
		t.Fatalf("ParseCapsConfirm: %v", err)
	}
	flags, ok := cs.Flags()
	if !ok || cs.Version != CapVersion106 || flags != CapFlagSmallCache {
		t.Fatalf("unexpected parsed CapSet: %+v flags=%#x ok=%v", cs, flags, ok)
	}

	reply := BuildCacheImportReply([]uint16{3, 9, 15})
	hdr, payload, _, err = NextPDU(reply)
	if err != nil || hdr.CmdID != CmdCacheImportReply || len(payload) != 8 {
		t.Fatalf("cache import reply failed: hdr=%+v len=%d err=%v", hdr, len(payload), err)
	}
	if le.Uint16(payload[0:2]) != 3 || le.Uint16(payload[2:4]) != 3 || le.Uint16(payload[4:6]) != 9 || le.Uint16(payload[6:8]) != 15 {
		t.Fatalf("unexpected cache import reply payload: %x", payload)
	}
}

func TestServerPDUParsers(t *testing.T) {
	le := binary.LittleEndian

	t.Run("CapsConfirm", func(t *testing.T) {
		var b []byte
		b = le.AppendUint32(b, CapVersion107)
		b = le.AppendUint32(b, 4)
		b = le.AppendUint32(b, CapFlagAVCThinClient)
		cs, err := ParseCapsConfirm(b)
		if err != nil || cs.Version != CapVersion107 {
			t.Fatalf("got (%+v, %v)", cs, err)
		}
		if _, err := ParseCapsConfirm(b[:7]); err == nil {
			t.Fatal("accepted short caps confirm")
		}
		if _, err := ParseCapsConfirm(b[:10]); err == nil {
			t.Fatal("accepted truncated caps data")
		}
		if _, ok := (CapSet{Version: CapVersion8}).Flags(); ok {
			t.Fatal("Flags() reported ok on empty data")
		}
	})

	t.Run("ResetGraphics", func(t *testing.T) {
		var b []byte
		b = le.AppendUint32(b, 3840)
		b = le.AppendUint32(b, 1080)
		b = le.AppendUint32(b, 2)
		b = le.AppendUint32(b, 0)
		b = le.AppendUint32(b, 0)
		b = le.AppendUint32(b, 1919)
		b = le.AppendUint32(b, 1079)
		b = le.AppendUint32(b, 1)
		neg := int32(-1920)
		negRight := int32(-1)
		b = le.AppendUint32(b, uint32(neg))
		b = le.AppendUint32(b, 0)
		b = le.AppendUint32(b, uint32(negRight))
		b = le.AppendUint32(b, 1079)
		b = le.AppendUint32(b, 0)
		b = append(b, make([]byte, 16)...) // trailing padding
		rg, err := ParseResetGraphics(b)
		if err != nil || rg.Width != 3840 || rg.Height != 1080 || len(rg.Monitors) != 2 {
			t.Fatalf("got (%+v, %v)", rg, err)
		}
		if rg.Monitors[1].Left != -1920 || rg.Monitors[1].Right != -1 {
			t.Fatalf("unexpected monitor 1: %+v", rg.Monitors[1])
		}
		if _, err := ParseResetGraphics(b[:11]); err == nil {
			t.Fatal("accepted short reset graphics")
		}
		bad := make([]byte, 12)
		le.PutUint32(bad[8:12], 0xFFFFFFFF)
		if _, err := ParseResetGraphics(bad); err == nil {
			t.Fatal("accepted excessive monitor count")
		}
	})

	t.Run("SurfaceAndFramePDUs", func(t *testing.T) {
		csRaw := []byte{1, 0, 0x80, 0x07, 0x38, 0x04, PixelFormatXRGB8888}
		cs, err := ParseCreateSurface(csRaw)
		if err != nil || cs.SurfaceID != 1 || cs.Width != 1920 || cs.Height != 1080 || cs.PixelFormat != PixelFormatXRGB8888 {
			t.Fatalf("CreateSurface = (%+v, %v)", cs, err)
		}
		if _, err := ParseCreateSurface(csRaw[:6]); err == nil {
			t.Fatal("accepted short create surface")
		}

		ds, err := ParseDeleteSurface([]byte{5, 0})
		if err != nil || ds.SurfaceID != 5 {
			t.Fatalf("DeleteSurface = (%+v, %v)", ds, err)
		}
		if _, err := ParseDeleteSurface([]byte{5}); err == nil {
			t.Fatal("accepted short delete surface")
		}

		var mapRaw []byte
		mapRaw = le.AppendUint16(mapRaw, 2)
		mapRaw = le.AppendUint16(mapRaw, 0)
		mapRaw = le.AppendUint32(mapRaw, 100)
		mapRaw = le.AppendUint32(mapRaw, 200)
		mo, err := ParseMapSurfaceToOutput(mapRaw)
		if err != nil || mo.SurfaceID != 2 || mo.OutputOriginX != 100 || mo.OutputOriginY != 200 {
			t.Fatalf("MapSurfaceToOutput = (%+v, %v)", mo, err)
		}
		if _, err := ParseMapSurfaceToOutput(mapRaw[:11]); err == nil {
			t.Fatal("accepted short map surface to output")
		}

		scaledRaw := append(append([]byte(nil), mapRaw...), 0x80, 0x07, 0, 0, 0x38, 0x04, 0, 0)
		ms, err := ParseMapSurfaceToScaledOutput(scaledRaw)
		if err != nil || ms.TargetWidth != 1920 || ms.TargetHeight != 1080 {
			t.Fatalf("MapSurfaceToScaledOutput = (%+v, %v)", ms, err)
		}
		if _, err := ParseMapSurfaceToScaledOutput(scaledRaw[:19]); err == nil {
			t.Fatal("accepted short map surface to scaled output")
		}

		var sfRaw []byte
		sfRaw = le.AppendUint32(sfRaw, 1234)
		sfRaw = le.AppendUint32(sfRaw, 5678)
		sf, err := ParseStartFrame(sfRaw)
		if err != nil || sf.Timestamp != 1234 || sf.FrameID != 5678 {
			t.Fatalf("StartFrame = (%+v, %v)", sf, err)
		}
		if _, err := ParseStartFrame(sfRaw[:7]); err == nil {
			t.Fatal("accepted short start frame")
		}

		ef, err := ParseEndFrame(sfRaw[4:8])
		if err != nil || ef.FrameID != 5678 {
			t.Fatalf("EndFrame = (%+v, %v)", ef, err)
		}
		if _, err := ParseEndFrame(sfRaw[:3]); err == nil {
			t.Fatal("accepted short end frame")
		}
	})

	t.Run("BlitAndCachePDUs", func(t *testing.T) {
		var sf []byte
		sf = le.AppendUint16(sf, 3)
		sf = append(sf, 0x11, 0x22, 0x33, 0xFF)
		sf = le.AppendUint16(sf, 1)
		sf = le.AppendUint16(sf, 10)
		sf = le.AppendUint16(sf, 20)
		sf = le.AppendUint16(sf, 30)
		sf = le.AppendUint16(sf, 40)
		fill, err := ParseSolidFill(sf)
		if err != nil || fill.SurfaceID != 3 || fill.FillPixel != (Color32{0x11, 0x22, 0x33, 0xFF}) || len(fill.FillRects) != 1 {
			t.Fatalf("SolidFill = (%+v, %v)", fill, err)
		}
		if _, err := ParseSolidFill(sf[:15]); err == nil {
			t.Fatal("accepted truncated solid fill rect")
		}

		var s2s []byte
		s2s = le.AppendUint16(s2s, 1)
		s2s = le.AppendUint16(s2s, 2)
		s2s = le.AppendUint16(s2s, 0)
		s2s = le.AppendUint16(s2s, 0)
		s2s = le.AppendUint16(s2s, 64)
		s2s = le.AppendUint16(s2s, 64)
		s2s = le.AppendUint16(s2s, 1)
		s2s = le.AppendUint16(s2s, 128)
		s2s = le.AppendUint16(s2s, 256)
		gotS2S, err := ParseSurfaceToSurface(s2s)
		if err != nil || gotS2S.SurfaceIDSrc != 1 || gotS2S.SurfaceIDDest != 2 || gotS2S.DestPts[0] != (Point{128, 256}) {
			t.Fatalf("SurfaceToSurface = (%+v, %v)", gotS2S, err)
		}
		if _, err := ParseSurfaceToSurface(s2s[:15]); err == nil {
			t.Fatal("accepted truncated surface to surface")
		}

		var s2c []byte
		s2c = le.AppendUint16(s2c, 4)
		s2c = le.AppendUint64(s2c, 0x0102030405060708)
		s2c = le.AppendUint16(s2c, 7)
		s2c = le.AppendUint16(s2c, 1)
		s2c = le.AppendUint16(s2c, 2)
		s2c = le.AppendUint16(s2c, 3)
		s2c = le.AppendUint16(s2c, 4)
		gotS2C, err := ParseSurfaceToCache(s2c)
		if err != nil || gotS2C.SurfaceID != 4 || gotS2C.CacheKey != 0x0102030405060708 || gotS2C.CacheSlot != 7 {
			t.Fatalf("SurfaceToCache = (%+v, %v)", gotS2C, err)
		}
		if _, err := ParseSurfaceToCache(s2c[:19]); err == nil {
			t.Fatal("accepted short surface to cache")
		}

		var c2s []byte
		c2s = le.AppendUint16(c2s, 7)
		c2s = le.AppendUint16(c2s, 4)
		c2s = le.AppendUint16(c2s, 1)
		c2s = le.AppendUint16(c2s, 9)
		c2s = le.AppendUint16(c2s, 10)
		gotC2S, err := ParseCacheToSurface(c2s)
		if err != nil || gotC2S.CacheSlot != 7 || gotC2S.SurfaceID != 4 || gotC2S.DestPts[0] != (Point{9, 10}) {
			t.Fatalf("CacheToSurface = (%+v, %v)", gotC2S, err)
		}
		if _, err := ParseCacheToSurface(c2s[:9]); err == nil {
			t.Fatal("accepted truncated cache to surface")
		}

		ev, err := ParseEvictCacheEntry([]byte{7, 0})
		if err != nil || ev.CacheSlot != 7 {
			t.Fatalf("EvictCacheEntry = (%+v, %v)", ev, err)
		}
		if _, err := ParseEvictCacheEntry([]byte{7}); err == nil {
			t.Fatal("accepted short evict cache entry")
		}

		var dec []byte
		dec = le.AppendUint16(dec, 2)
		dec = le.AppendUint32(dec, 0xCAFEBABE)
		gotDEC, err := ParseDeleteEncodingContext(dec)
		if err != nil || gotDEC.SurfaceID != 2 || gotDEC.CodecContextID != 0xCAFEBABE {
			t.Fatalf("DeleteEncodingContext = (%+v, %v)", gotDEC, err)
		}
		if _, err := ParseDeleteEncodingContext(dec[:5]); err == nil {
			t.Fatal("accepted short delete encoding context")
		}
	})

	t.Run("WireToSurface1And2", func(t *testing.T) {
		payloadData := []byte{0, 0, 0, 1, 0x67}
		var w1 []byte
		w1 = le.AppendUint16(w1, 1)
		w1 = le.AppendUint16(w1, CodecAVC420)
		w1 = append(w1, PixelFormatXRGB8888)
		w1 = le.AppendUint16(w1, 0)
		w1 = le.AppendUint16(w1, 0)
		w1 = le.AppendUint16(w1, 100)
		w1 = le.AppendUint16(w1, 50)
		w1 = le.AppendUint32(w1, uint32(len(payloadData)))
		w1 = append(w1, payloadData...)
		gotW1, err := ParseWireToSurface1(w1)
		if err != nil || gotW1.CodecID != CodecAVC420 || !bytes.Equal(gotW1.BitmapData, payloadData) {
			t.Fatalf("WireToSurface1 = (%+v, %v)", gotW1, err)
		}
		if _, err := ParseWireToSurface1(w1[:len(w1)-1]); err == nil {
			t.Fatal("accepted truncated wire to surface 1")
		}

		var w2 []byte
		w2 = le.AppendUint16(w2, 2)
		w2 = le.AppendUint16(w2, CodecProgressive)
		w2 = le.AppendUint32(w2, 99)
		w2 = append(w2, PixelFormatARGB8888)
		w2 = le.AppendUint32(w2, uint32(len(payloadData)))
		w2 = append(w2, payloadData...)
		gotW2, err := ParseWireToSurface2(w2)
		if err != nil || gotW2.CodecContextID != 99 || gotW2.PixelFormat != PixelFormatARGB8888 || !bytes.Equal(gotW2.BitmapData, payloadData) {
			t.Fatalf("WireToSurface2 = (%+v, %v)", gotW2, err)
		}
		if _, err := ParseWireToSurface2(w2[:len(w2)-1]); err == nil {
			t.Fatal("accepted truncated wire to surface 2")
		}
	})
}

func buildTestAVC420(rects []Rect, qqs []QuantQuality, nal []byte) []byte {
	le := binary.LittleEndian
	var out []byte
	out = le.AppendUint32(out, uint32(len(rects)))
	for _, r := range rects {
		out = le.AppendUint16(out, r.Left)
		out = le.AppendUint16(out, r.Top)
		out = le.AppendUint16(out, r.Right)
		out = le.AppendUint16(out, r.Bottom)
	}
	for _, qq := range qqs {
		out = append(out, qq.Quant, qq.Quality)
	}
	return append(out, nal...)
}

func TestAVC420AndAVC444Demux(t *testing.T) {
	lumaNAL := []byte{0x00, 0x00, 0x00, 0x01, 0x67, 0x42, 0x00, 0x1F}
	chromaNAL := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84}
	lumaRaw := buildTestAVC420(
		[]Rect{{0, 0, 64, 64}, {64, 0, 128, 64}},
		[]QuantQuality{{22, 100}, {24, 90}},
		lumaRawCopy(lumaNAL),
	)
	chromaRaw := buildTestAVC420(
		[]Rect{{0, 0, 128, 64}},
		[]QuantQuality{{26, 80}},
		lumaRawCopy(chromaNAL),
	)

	s420, err := ParseAVC420BitmapStream(lumaRaw)
	if err != nil {
		t.Fatalf("ParseAVC420BitmapStream: %v", err)
	}
	if len(s420.Meta.Regions) != 2 || s420.Meta.Regions[1] != (Rect{64, 0, 128, 64}) {
		t.Fatalf("unexpected regions: %+v", s420.Meta.Regions)
	}
	if s420.Meta.QuantQualities[0] != (QuantQuality{22, 100}) || s420.Meta.QuantQualities[1] != (QuantQuality{24, 90}) {
		t.Fatalf("unexpected quant qualities: %+v", s420.Meta.QuantQualities)
	}
	if !bytes.Equal(s420.Bitstream, lumaNAL) {
		t.Fatalf("bitstream mismatch: %x vs %x", s420.Bitstream, lumaNAL)
	}
	// Verify zero-copy aliasing.
	orig := s420.Bitstream[0]
	s420.Bitstream[0] = 0xAA
	if lumaRaw[len(lumaRaw)-len(lumaNAL)] != 0xAA {
		t.Fatal("AVC420 Bitstream copied instead of aliasing input")
	}
	s420.Bitstream[0] = orig

	// AVC420 error cases.
	if _, err := ParseAVC420BitmapStream([]byte{1, 2, 3}); err == nil {
		t.Fatal("accepted short avc420 stream")
	}
	badCount := make([]byte, 8)
	binary.LittleEndian.PutUint32(badCount[0:4], 100)
	if _, err := ParseAVC420BitmapStream(badCount); err == nil {
		t.Fatal("accepted oversized avc420 region count")
	}

	le := binary.LittleEndian
	// LC=0: both luma and chroma.
	rawLC0 := le.AppendUint32(nil, (0<<30)|uint32(len(lumaRaw)))
	rawLC0 = append(rawLC0, lumaRaw...)
	rawLC0 = append(rawLC0, chromaRaw...)
	gotLC0, err := ParseAVC444BitmapStream(rawLC0)
	if err != nil {
		t.Fatalf("ParseAVC444BitmapStream LC=0: %v", err)
	}
	if gotLC0.LC != 0 || !bytes.Equal(gotLC0.Luma.Bitstream, lumaNAL) || !bytes.Equal(gotLC0.Chroma.Bitstream, chromaNAL) {
		t.Fatalf("unexpected LC=0 stream: %+v", gotLC0)
	}

	// LC=1: luma only (both explicit length and cb=0).
	for _, cb := range []uint32{uint32(len(lumaRaw)), 0} {
		raw := append(le.AppendUint32(nil, (1<<30)|cb), lumaRaw...)
		got, err := ParseAVC444BitmapStream(raw)
		if err != nil || got.LC != 1 || !bytes.Equal(got.Luma.Bitstream, lumaNAL) || got.Chroma.Bitstream != nil {
			t.Fatalf("LC=1 cb=%d: got (%+v, %v)", cb, got, err)
		}
	}

	// LC=2: chroma only (both explicit length and cb=0).
	for _, cb := range []uint32{uint32(len(chromaRaw)), 0} {
		raw := append(le.AppendUint32(nil, (2<<30)|cb), chromaRaw...)
		got, err := ParseAVC444BitmapStream(raw)
		if err != nil || got.LC != 2 || !bytes.Equal(got.Chroma.Bitstream, chromaNAL) || got.Luma.Bitstream != nil {
			t.Fatalf("LC=2 cb=%d: got (%+v, %v)", cb, got, err)
		}
	}

	// Invalid LC=3, short header, and oversized cb.
	if _, err := ParseAVC444BitmapStream(append(le.AppendUint32(nil, 3<<30), lumaRaw...)); err == nil {
		t.Fatal("accepted invalid LC=3")
	}
	if _, err := ParseAVC444BitmapStream([]byte{1, 2, 3}); err == nil {
		t.Fatal("accepted short avc444 header")
	}
	if _, err := ParseAVC444BitmapStream(append(le.AppendUint32(nil, 999), lumaRaw...)); err == nil {
		t.Fatal("accepted oversized LC=0 luma length")
	}
	if _, err := ParseAVC444BitmapStream(append(le.AppendUint32(nil, (1<<30)|999), lumaRaw...)); err == nil {
		t.Fatal("accepted oversized LC=1 luma length")
	}
	if _, err := ParseAVC444BitmapStream(append(le.AppendUint32(nil, (2<<30)|999), chromaRaw...)); err == nil {
		t.Fatal("accepted oversized LC=2 chroma length")
	}
}

func lumaRawCopy(b []byte) []byte {
	return append([]byte(nil), b...)
}
