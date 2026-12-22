package rdp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/orkuhh/gordp/protocol/pdu"
)

const pduType2SuppressOutput uint8 = 0x23

func (c *Client) supportsSuppressOutputLocked() bool {
	for _, capSet := range c.serverCapabilitySets {
		if capSet.CapabilitySetType == pdu.CapabilitySetTypeGeneral && capSet.GeneralCapabilitySet != nil {
			return capSet.GeneralCapabilitySet.SuppressOutputSupport != 0
		}
	}
	return false
}

// SuppressOutput sends a Client Suppress Output PDU (MS-RDPBCGR 2.2.11.3) to
// pause or resume server display updates while the remote desktop is hidden.
func (c *Client) SuppressOutput(allow bool, width, height int) error {
	c.mu.RLock()
	supported := c.supportsSuppressOutputLocked()
	desktopW, desktopH := int(c.desktopWidth), int(c.desktopHeight)
	shareID, userID := c.shareID, c.userID
	globalCh := c.channelIDMap["global"]
	c.mu.RUnlock()
	if !supported {
		return nil
	}
	var body []byte
	if !allow {
		body = []byte{0, 0, 0, 0}
	} else {
		if width <= 0 || height <= 0 {
			width, height = desktopW, desktopH
		}
		right := max(min(width-1, 0xffff), 0)
		bottom := max(min(height-1, 0xffff), 0)
		var buf [12]byte
		buf[0] = 1
		// left = 0 (buf[4:6]), top = 0 (buf[6:8])
		binary.LittleEndian.PutUint16(buf[8:10], uint16(right))   // #nosec G115 -- clamped
		binary.LittleEndian.PutUint16(buf[10:12], uint16(bottom)) // #nosec G115 -- clamped
		body = buf[:]
	}
	shareDataHeaderData, err := buildShareDataHeaderChecked(shareID, pduType2SuppressOutput, body)
	if err != nil {
		return err
	}
	shareControlData, err := buildShareControlHeaderChecked(0x0007, userID, shareDataHeaderData)
	if err != nil {
		return err
	}
	return c.mcsLayer.Send(userID, globalCh, shareControlData)
}

func (c *Client) supportsRefreshRectLocked() bool {
	for _, capSet := range c.serverCapabilitySets {
		if capSet.CapabilitySetType == pdu.CapabilitySetTypeGeneral && capSet.GeneralCapabilitySet != nil {
			return capSet.GeneralCapabilitySet.RefreshRectSupport != 0
		}
	}
	return true
}

// RefreshRect sends a Client Refresh Rect PDU (MS-RDPBCGR 2.2.11.2) requesting
// a full repaint of the negotiated desktop bounds.
func (c *Client) RefreshRect() error {
	return c.RefreshRectSize(0, 0)
}

// RefreshRectSize sends a Client Refresh Rect PDU (MS-RDPBCGR 2.2.11.2) for
// (0, 0, width-1, height-1), falling back to the negotiated desktop size when
// width or height is <= 0.
func (c *Client) RefreshRectSize(width, height int) error {
	c.mu.RLock()
	supported := c.supportsRefreshRectLocked()
	desktopW, desktopH := int(c.desktopWidth), int(c.desktopHeight)
	shareID, userID := c.shareID, c.userID
	globalCh := c.channelIDMap["global"]
	c.mu.RUnlock()
	if !supported {
		return nil
	}
	if width <= 0 || height <= 0 {
		width, height = desktopW, desktopH
	}
	right := max(min(width-1, 0xffff), 0)
	bottom := max(min(height-1, 0xffff), 0)

	// numberOfAreas (1) + pad3Octets (3) + TS_RECTANGLE16 (8) = 12 bytes
	var body [12]byte
	body[0] = 1
	// left = 0 (body[4:6]), top = 0 (body[6:8])
	binary.LittleEndian.PutUint16(body[8:10], uint16(right))   // #nosec G115 -- clamped
	binary.LittleEndian.PutUint16(body[10:12], uint16(bottom)) // #nosec G115 -- clamped

	// PDUTYPE_DATAPDU (0x0007), pduType2 = 0x21 (PDUTYPE2_REFRESH_RECT)
	shareDataHeaderData, err := buildShareDataHeaderChecked(shareID, 0x21, body[:])
	if err != nil {
		return err
	}
	shareControlData, err := buildShareControlHeaderChecked(0x0007, userID, shareDataHeaderData)
	if err != nil {
		return err
	}
	return c.mcsLayer.Send(userID, globalCh, shareControlData)
}

// sendRefreshRect sends a Refresh Rect PDU to request a full screen update
// [MS-RDPBCGR] 2.2.11.2 Client Refresh Rect PDU
func (c *Client) sendRefreshRect() error {
	return c.RefreshRectSize(0, 0)
}

func buildShareDataHeaderChecked(shareID uint32, pduType2 uint8, data []byte) ([]byte, error) {
	if 4+len(data) > math.MaxUint16 {
		return nil, fmt.Errorf("share data PDU too large: %d bytes", len(data))
	}
	buf := new(bytes.Buffer)

	// shareID (4 bytes)
	_ = binary.Write(buf, binary.LittleEndian, shareID)
	// pad1 (1 byte)
	_ = binary.Write(buf, binary.LittleEndian, uint8(0))
	// streamId (1 byte) - STREAM_LOW = 1
	_ = binary.Write(buf, binary.LittleEndian, uint8(1))
	// uncompressedLength (2 bytes) - includes pduType2, compressedType, compressedLength
	uncompressedLen := uint16(4 + len(data)) // #nosec G115 -- checked above
	_ = binary.Write(buf, binary.LittleEndian, uncompressedLen)
	// pduType2 (1 byte)
	_ = binary.Write(buf, binary.LittleEndian, pduType2)
	// compressedType (1 byte)
	_ = binary.Write(buf, binary.LittleEndian, uint8(0))
	// compressedLength (2 bytes)
	_ = binary.Write(buf, binary.LittleEndian, uint16(0))
	// data
	buf.Write(data)

	return buf.Bytes(), nil
}

// buildShareDataHeader creates a Share Data Header for a PDU
func buildShareDataHeader(shareID uint32, _ uint16, pduType2 uint8, data []byte) []byte {
	out, err := buildShareDataHeaderChecked(shareID, pduType2, data)
	if err != nil {
		return nil
	}
	return out
}

func buildShareControlHeaderChecked(pduType uint16, pduSource uint16, data []byte) ([]byte, error) {
	if 6+len(data) > math.MaxUint16 {
		return nil, fmt.Errorf("share control PDU too large: %d bytes", len(data))
	}
	buf := new(bytes.Buffer)

	// totalLength (2 bytes) - includes this header
	totalLen := uint16(6 + len(data)) // #nosec G115 -- checked above
	_ = binary.Write(buf, binary.LittleEndian, totalLen)
	// pduType (2 bytes) - low 4 bits = pduType, high 12 bits = version (1)
	pduTypeWithVersion := pduType | (1 << 4) // version 1
	_ = binary.Write(buf, binary.LittleEndian, pduTypeWithVersion)
	// pduSource (2 bytes)
	_ = binary.Write(buf, binary.LittleEndian, pduSource)
	// data
	buf.Write(data)

	return buf.Bytes(), nil
}

// buildShareControlHeader creates a Share Control Header wrapping a Share Data Header
func buildShareControlHeader(pduType uint16, pduSource uint16, data []byte) []byte {
	out, err := buildShareControlHeaderChecked(pduType, pduSource, data)
	if err != nil {
		return nil
	}
	return out
}
