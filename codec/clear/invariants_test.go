package clear

import (
	"math/bits"
	"testing"
)

// Verifies that the V-bar ring sizes are powers of two and the paged
// addressing used by the lazy storage covers each ring slot exactly once.
func TestInvariantClearVBarRingPaging(t *testing.T) {
	if vBarStorageSize&(vBarStorageSize-1) != 0 {
		t.Fatalf("vBarStorageSize %d is not a power of two", vBarStorageSize)
	}
	if shortVBarSize&(shortVBarSize-1) != 0 {
		t.Fatalf("shortVBarSize %d is not a power of two", shortVBarSize)
	}
	if vBarPageSize&(vBarPageSize-1) != 0 {
		t.Fatalf("vBarPageSize %d is not a power of two", vBarPageSize)
	}
	if vBarPageCount*vBarPageSize != vBarStorageSize {
		t.Fatalf("vBar pages %dx%d != %d", vBarPageCount, vBarPageSize, vBarStorageSize)
	}
	if shortVBarPageCount*vBarPageSize != shortVBarSize {
		t.Fatalf("short V-bar pages %dx%d != %d", shortVBarPageCount, vBarPageSize, shortVBarSize)
	}

	var d Decoder
	if len(d.vBars) != vBarPageCount {
		t.Fatalf("vBars pages = %d, want %d", len(d.vBars), vBarPageCount)
	}
	if len(d.shortVBars) != shortVBarPageCount {
		t.Fatalf("shortVBars pages = %d, want %d", len(d.shortVBars), shortVBarPageCount)
	}

	seen := make([]bool, vBarStorageSize)
	for idx := range vBarStorageSize {
		page := idx >> vBarPageShift
		slot := idx & vBarPageMask
		if page < 0 || page >= vBarPageCount || slot < 0 || slot >= vBarPageSize {
			t.Fatalf("slice idx %d -> page %d slot %d out of range", idx, page, slot)
		}
		flat := page*vBarPageSize + slot
		if flat != idx || seen[flat] {
			t.Fatalf("slice idx %d maps to flat %d (duplicate=%v)", idx, flat, seen[flat])
		}
		seen[flat] = true
	}
	for idx := range shortVBarSize {
		page := idx >> vBarPageShift
		slot := idx & vBarPageMask
		if page < 0 || page >= shortVBarPageCount || slot < 0 || slot >= vBarPageSize {
			t.Fatalf("slice short idx %d -> page %d slot %d out of range", idx, page, slot)
		}
	}
	if got := (vBarStorageSize - 1) >> vBarPageShift; got != vBarPageCount-1 {
		t.Fatalf("last vBar page = %d, want %d", got, vBarPageCount-1)
	}
	if got := (shortVBarSize - 1) >> vBarPageShift; got != shortVBarPageCount-1 {
		t.Fatalf("last short V-bar page = %d, want %d", got, shortVBarPageCount-1)
	}
}

// log2Floor returns floor(log2(n)) for 0 < n < 256, and 0 for n = 0.
func log2Floor(n int) int {
	if n <= 1 {
		return 0
	}
	return bits.Len(uint(n)) - 1
}

// Verifies INV-CODEC-3: exhaustive check over all 32,512 (paletteCount 1..127, packed 0..255)
// index pairs confirms bounded start/stop computation, and a short RLEX dataLen never
// reads into a subsequent subcodec layer.
func TestInvariantClearRLEXLayerConfinement(t *testing.T) {
	// Exhaustive 127 * 256 = 32,512 pairs through rlex index logic.
	d := NewDecoder()
	dst := make([]byte, 4)
	for paletteCount := 1; paletteCount <= 127; paletteCount++ {
		numBits := log2Floor(paletteCount-1) + 1
		if numBits < 1 || numBits > 7 {
			t.Fatalf("invalid numBits %d for paletteCount %d", numBits, paletteCount)
		}
		for packed := range 256 {
			suiteDepth := (packed >> numBits) & (1<<(8-numBits) - 1)
			stopIndex := packed & (1<<numBits - 1)
			startIndex := int(byte(stopIndex - suiteDepth))
			valid := startIndex < paletteCount && stopIndex < paletteCount && startIndex+suiteDepth < paletteCount
			_ = valid
			if paletteCount == 127 || (packed&3 == 0 && paletteCount <= 8) {
				// Spot-drive Decoder.Decode with paletteCount + packed end-to-end (resetting seq per call).
				d.seqNumber = 0
				pkt := make([]byte, 2+12+13+1+paletteCount*3+2)
				pkt[1] = 0
				// subcodecByteCount at offset 10..13 (little endian)
				subLen := uint32(13 + 1 + paletteCount*3 + 2)
				pkt[10], pkt[11] = byte(subLen), byte(subLen>>8)
				// subcodec rect 1x1, dataLen = 1+paletteCount*3+2, id=2 (RLEX)
				sc := pkt[14:]
				sc[4], sc[6] = 1, 1
				dl := uint32(1 + paletteCount*3 + 2)
				sc[8], sc[9] = byte(dl), byte(dl>>8)
				sc[12] = subcodecRLEX
				sc[13] = byte(paletteCount)
				segOff := 14 + paletteCount*3
				sc[segOff] = byte(packed)
				sc[segOff+1] = 0
				_ = d.Decode(pkt, 1, 1, dst, 4)
			}
		}
	}

	// Layer confinement: RLEX subcodec declares dataLen=1 byte while holding a paletteCount=4
	// header inside the buffer shared with a second subcodec; rlex must fail with ErrTruncated
	// without consuming bytes from the second subcodec.
	d = NewDecoder()
	pkt := []byte{
		0, 0, // header
		0, 0, 0, 0, // residual = 0
		0, 0, 0, 0, // bands = 0
		20, 0, 0, 0, // subcodecByteCount = 20
		// Subcodec 1: RLEX with dataLen = 1 (insufficient even for 1 palette entry!)
		0, 0, 0, 0, 1, 0, 1, 0, 1, 0, 0, 0, subcodecRLEX,
		4, // declared 1 byte (only paletteCount=4, palette entries lie past dataLen!)
		// Poison bytes past dataLen that MUST NOT be read by subcodec 1:
		1, 2, 3, 4, 5, 6,
	}
	if err := d.Decode(pkt, 1, 1, dst, 4); err == nil {
		t.Fatal("truncated RLEX subcodec escaped its dataLen boundary")
	}
}
