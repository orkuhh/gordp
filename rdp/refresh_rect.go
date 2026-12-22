package rdp

import (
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
	buf := make([]byte, 12+len(data))
	binary.LittleEndian.PutUint32(buf[0:4], shareID)
	buf[4] = 0                                                   // pad1
	buf[5] = 1                                                   // streamId = STREAM_LOW
	binary.LittleEndian.PutUint16(buf[6:8], uint16(4+len(data))) // #nosec G115 -- checked above
	buf[8] = pduType2
	buf[9] = 0 // compressedType
	// compressedLength = 0 (buf[10:12])
	copy(buf[12:], data)
	return buf, nil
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
	buf := make([]byte, 6+len(data))
	binary.LittleEndian.PutUint16(buf[0:2], uint16(6+len(data))) // #nosec G115 -- checked above
	binary.LittleEndian.PutUint16(buf[2:4], pduType|(1<<4))      // version 1
	binary.LittleEndian.PutUint16(buf[4:6], pduSource)
	copy(buf[6:], data)
	return buf, nil
}

// buildShareControlHeader creates a Share Control Header wrapping a Share Data Header
func buildShareControlHeader(pduType uint16, pduSource uint16, data []byte) []byte {
	out, err := buildShareControlHeaderChecked(pduType, pduSource, data)
	if err != nil {
		return nil
	}
	return out
}
