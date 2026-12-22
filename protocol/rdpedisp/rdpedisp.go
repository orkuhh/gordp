// Package rdpedisp implements the Display Control Virtual Channel Extension (MS-RDPEDISP).
// This protocol allows dynamic display resolution changes without reconnecting.
package rdpedisp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
)

// Dynamic channel name for display control
const ChannelName = "Microsoft::Windows::RDS::DisplayControl"

// PDU types (MS-RDPEDISP 2.2.2)
const (
	PDUTypeCaps          uint32 = 0x00000005 // CYCNVC_CAPS_PDU
	PDUTypeMonitorLayout uint32 = 0x00000002 // DISPLAYCONTROL_MONITOR_LAYOUT_PDU
)

// Monitor flags
const (
	MonitorFlagPrimary uint32 = 0x00000001
)

// Orientation values
const (
	OrientationLandscape        uint32 = 0
	OrientationPortrait         uint32 = 90
	OrientationLandscapeFlipped uint32 = 180
	OrientationPortraitFlipped  uint32 = 270
)

// CapsPDU represents DISPLAYCONTROL_CAPS_PDU (MS-RDPEDISP 2.2.2.1)
// Sent by server to client after channel is created
type CapsPDU struct {
	MaxNumMonitors uint32 // Maximum number of monitors supported
	// The maximum area of a monitor is factor A times factor B
	// (MS-RDPEDISP 2.2.2.1).
	MaxMonitorAreaFactorA uint32
	MaxMonitorAreaFactorB uint32
	// MaxMonitorAreaSize is the maximum area of all the monitors, in
	// pixels.
	MaxMonitorAreaSize uint32
}

// Deserialize decodes CapsPDU from wire format
func (c *CapsPDU) Deserialize(r io.Reader) error {
	var pduType, length uint32

	if err := binary.Read(r, binary.LittleEndian, &pduType); err != nil {
		return fmt.Errorf("caps pdu type: %w", err)
	}
	if pduType != PDUTypeCaps {
		return fmt.Errorf("unexpected PDU type: 0x%08X (expected 0x%08X)", pduType, PDUTypeCaps)
	}

	if err := binary.Read(r, binary.LittleEndian, &length); err != nil {
		return fmt.Errorf("caps length: %w", err)
	}
	if length < 20 {
		return fmt.Errorf("caps length too short: %d", length)
	}

	if err := binary.Read(r, binary.LittleEndian, &c.MaxNumMonitors); err != nil {
		return fmt.Errorf("caps max monitors: %w", err)
	}
	if err := binary.Read(r, binary.LittleEndian, &c.MaxMonitorAreaFactorA); err != nil {
		return fmt.Errorf("caps max monitor area factor A: %w", err)
	}
	if err := binary.Read(r, binary.LittleEndian, &c.MaxMonitorAreaFactorB); err != nil {
		return fmt.Errorf("caps max monitor area factor B: %w", err)
	}
	ab := min(uint64(c.MaxMonitorAreaFactorA)*uint64(c.MaxMonitorAreaFactorB), math.MaxUint32)
	area := min(uint64(c.MaxNumMonitors)*ab, math.MaxUint32)
	c.MaxMonitorAreaSize = uint32(area) // #nosec G115

	return nil
}

// MonitorDef represents DISPLAYCONTROL_MONITOR_LAYOUT (MS-RDPEDISP 2.2.2.2.1)
type MonitorDef struct {
	Flags              uint32 // MonitorFlagPrimary if primary monitor
	Left               int32  // X position of top-left corner
	Top                int32  // Y position of top-left corner
	Width              uint32 // Width in pixels
	Height             uint32 // Height in pixels
	PhysicalWidth      uint32 // Physical width in millimeters
	PhysicalHeight     uint32 // Physical height in millimeters
	Orientation        uint32 // Rotation: 0, 90, 180, or 270
	DesktopScaleFactor uint32 // Desktop scale factor (100-500)
	DeviceScaleFactor  uint32 // Device scale factor (100, 140, or 180)
}

// Serialize encodes MonitorDef to wire format.
func (m *MonitorDef) Serialize() []byte {
	var out [MonitorLayoutSize]byte
	m.put(out[:])
	return out[:]
}

func (m *MonitorDef) put(dst []byte) {
	le := binary.LittleEndian
	le.PutUint32(dst[0:4], m.Flags)
	le.PutUint32(dst[4:8], uint32(m.Left)) // #nosec G115
	le.PutUint32(dst[8:12], uint32(m.Top)) // #nosec G115
	le.PutUint32(dst[12:16], m.Width)
	le.PutUint32(dst[16:20], m.Height)
	le.PutUint32(dst[20:24], m.PhysicalWidth)
	le.PutUint32(dst[24:28], m.PhysicalHeight)
	le.PutUint32(dst[28:32], m.Orientation)
	le.PutUint32(dst[32:36], m.DesktopScaleFactor)
	le.PutUint32(dst[36:40], m.DeviceScaleFactor)
}

// MonitorLayoutPDU represents DISPLAYCONTROL_MONITOR_LAYOUT_PDU (MS-RDPEDISP 2.2.2.2).
// Sent by client to server to request display reconfiguration.
type MonitorLayoutPDU struct {
	Monitors []MonitorDef
}

// MonitorLayoutSize is the fixed size of DISPLAYCONTROL_MONITOR_LAYOUT structure (40 bytes).
const MonitorLayoutSize = 40

// Serialize encodes MonitorLayoutPDU to wire format.
// Per MS-RDPEDISP 2.2.2.2 and FreeRDP disp_main.c:disp_send_display_control_monitor_layout_pdu.
func (m *MonitorLayoutPDU) Serialize() []byte {
	monitorCount := uint32(len(m.Monitors)) // #nosec G115
	// Header is 8 bytes (Type + Length), then 8 bytes (MonitorLayoutSize + NumMonitors), then monitors.
	length := uint32(16 + monitorCount*MonitorLayoutSize)
	out := make([]byte, length)
	le := binary.LittleEndian
	le.PutUint32(out[0:4], PDUTypeMonitorLayout)
	le.PutUint32(out[4:8], length)
	le.PutUint32(out[8:12], uint32(MonitorLayoutSize))
	le.PutUint32(out[12:16], monitorCount)

	for i := range m.Monitors {
		// FreeRDP enforces constraints: Width must be even, min 200, max 8192.
		mon := m.Monitors[i]
		mon.Width -= mon.Width % 2
		mon.Width = min(max(mon.Width, 200), 8192)
		mon.Height = min(max(mon.Height, 200), 8192)
		off := 16 + i*MonitorLayoutSize
		mon.put(out[off : off+MonitorLayoutSize])
	}

	return out
}

// NewMonitorLayout creates a MonitorLayoutPDU containing a copy of monitors.
func NewMonitorLayout(monitors ...MonitorDef) *MonitorLayoutPDU {
	return &MonitorLayoutPDU{
		Monitors: slices.Clone(monitors),
	}
}

// NewSingleMonitorLayout creates a MonitorLayoutPDU for a single primary monitor.
func NewSingleMonitorLayout(width, height uint32) *MonitorLayoutPDU {
	return NewMonitorLayout(MonitorDef{
		Flags:              MonitorFlagPrimary,
		Left:               0,
		Top:                0,
		Width:              width,
		Height:             height,
		PhysicalWidth:      0, // Let server calculate
		PhysicalHeight:     0, // Let server calculate
		Orientation:        OrientationLandscape,
		DesktopScaleFactor: 100,
		DeviceScaleFactor:  100,
	})
}

// ParsePDUType determines the PDU type from the first 4 bytes
func ParsePDUType(data []byte) (uint32, error) {
	if len(data) < 4 {
		return 0, errors.New("data too short for PDU type")
	}
	return binary.LittleEndian.Uint32(data[:4]), nil
}
