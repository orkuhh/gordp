package rdpedisp

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func buildCaps(pduType, length, monitors, factorA, factorB uint32) []byte {
	var buf bytes.Buffer
	for _, v := range []uint32{pduType, length, monitors, factorA, factorB} {
		_ = binary.Write(&buf, binary.LittleEndian, v)
	}
	return buf.Bytes()
}

func TestCapsPDUDeserialize(t *testing.T) {
	var c CapsPDU
	if err := c.Deserialize(bytes.NewReader(buildCaps(PDUTypeCaps, 20, 2, 1920, 1080))); err != nil {
		t.Fatalf("valid caps: %v", err)
	}
	if c.MaxMonitorAreaSize != 2*1920*1080 {
		t.Fatalf("MaxMonitorAreaSize = %d, want %d", c.MaxMonitorAreaSize, 2*1920*1080)
	}

	// Extreme values must saturate to MaxUint32 rather than overflowing uint64.
	if err := c.Deserialize(bytes.NewReader(buildCaps(PDUTypeCaps, 20, math.MaxUint32, math.MaxUint32, math.MaxUint32))); err != nil {
		t.Fatalf("overflow caps: %v", err)
	}
	if c.MaxMonitorAreaSize != math.MaxUint32 {
		t.Fatalf("MaxMonitorAreaSize = %d, want %d", c.MaxMonitorAreaSize, uint32(math.MaxUint32))
	}

	// length < 20 must fail.
	if err := c.Deserialize(bytes.NewReader(buildCaps(PDUTypeCaps, 19, 1, 100, 100))); err == nil {
		t.Fatal("CapsPDU.Deserialize accepted length < 20")
	}

	// Wrong PDU type must fail.
	if err := c.Deserialize(bytes.NewReader(buildCaps(PDUTypeMonitorLayout, 20, 1, 100, 100))); err == nil {
		t.Fatal("CapsPDU.Deserialize accepted wrong PDU type")
	}
}

func TestMonitorLayoutAndParsePDUType(t *testing.T) {
	raw := NewSingleMonitorLayout(101, 9000).Serialize()
	typ, err := ParsePDUType(raw)
	if err != nil || typ != PDUTypeMonitorLayout {
		t.Fatalf("ParsePDUType = (%#x, %v)", typ, err)
	}
	// Clamped: width 101 -> even 100 -> min 200; height 9000 -> max 8192.
	if got := binary.LittleEndian.Uint32(raw[28:32]); got != 200 {
		t.Fatalf("clamped width = %d, want 200", got)
	}
	if got := binary.LittleEndian.Uint32(raw[32:36]); got != 8192 {
		t.Fatalf("clamped height = %d, want 8192", got)
	}
	if _, err := ParsePDUType([]byte{1, 2, 3}); err == nil {
		t.Fatal("ParsePDUType accepted 3-byte input")
	}
}
