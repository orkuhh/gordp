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

func TestNewMonitorLayoutMultiMonitor(t *testing.T) {
	m1 := MonitorDef{Flags: MonitorFlagPrimary, Left: 0, Top: 0, Width: 1921, Height: 1080, DesktopScaleFactor: 100, DeviceScaleFactor: 100}
	m2 := MonitorDef{Flags: 0, Left: -1920, Top: 0, Width: 1920, Height: 1080, Orientation: OrientationPortrait, DesktopScaleFactor: 150, DeviceScaleFactor: 140}
	in := []MonitorDef{m1, m2}
	pdu := NewMonitorLayout(in...)
	in[0].Width = 999 // mutating caller slice must not affect PDU

	raw := pdu.Serialize()
	wantLen := 16 + 2*MonitorLayoutSize
	if len(raw) != wantLen {
		t.Fatalf("len = %d, want %d", len(raw), wantLen)
	}
	le := binary.LittleEndian
	if got := le.Uint32(raw[4:8]); got != uint32(wantLen) {
		t.Fatalf("header length = %d, want %d", got, wantLen)
	}
	if got := le.Uint32(raw[8:12]); got != MonitorLayoutSize {
		t.Fatalf("MonitorLayoutSize = %d, want %d", got, MonitorLayoutSize)
	}
	if got := le.Uint32(raw[12:16]); got != 2 {
		t.Fatalf("monitorCount = %d, want 2", got)
	}
	// Monitor 0: width 1921 rounded down to even 1920.
	if got := le.Uint32(raw[16+12 : 16+16]); got != 1920 {
		t.Fatalf("m0.Width = %d, want 1920", got)
	}
	// Monitor 1: negative Left (-1920) preserved in two's complement.
	if got := int32(le.Uint32(raw[16+40+4 : 16+40+8])); got != -1920 {
		t.Fatalf("m1.Left = %d, want -1920", got)
	}
	if got := le.Uint32(raw[16+40+28 : 16+40+32]); got != OrientationPortrait {
		t.Fatalf("m1.Orientation = %d, want %d", got, OrientationPortrait)
	}
	if got := (&m2).Serialize(); len(got) != MonitorLayoutSize || !bytes.Equal(got, raw[16+40:]) {
		t.Fatalf("MonitorDef.Serialize mismatch against MonitorLayoutPDU slice")
	}
}
