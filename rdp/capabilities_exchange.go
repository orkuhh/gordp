package rdp

import (
	"github.com/orkuhh/gordp/protocol/pdu"
)

func (c *Client) capabilitiesExchange() error {
	wire, err := c.receiveIO()
	if err != nil {
		return err
	}

	var resp pdu.ServerDemandActive
	if err = resp.Deserialize(wire); err != nil {
		return err
	}

	c.mu.Lock()
	c.shareID = resp.ShareID
	c.serverCapabilitySets = resp.CapabilitySets
	// The desktop is the size the server gives, which a resize changes.
	c.serverVCChunkSize = channelChunkLength
	for _, cs := range resp.CapabilitySets {
		if b := cs.BitmapCapabilitySet; b != nil && b.DesktopWidth > 0 && b.DesktopHeight > 0 {
			c.desktopWidth, c.desktopHeight = b.DesktopWidth, b.DesktopHeight
		}
		if vc := cs.VirtualChannelCapabilitySet; vc != nil && vc.VCChunkSize >= channelChunkLength {
			chunk := int(vc.VCChunkSize)
			if chunk > pdu.MaxVCChunkSize {
				chunk = pdu.MaxVCChunkSize
			}
			c.serverVCChunkSize = chunk
		}
	}
	userID := c.userID
	desktopW, desktopH := c.desktopWidth, c.desktopHeight
	globalCh := c.channelIDMap["global"]
	c.mu.Unlock()

	req := pdu.NewClientConfirmActive(resp.ShareID, userID, desktopW, desktopH)
	for _, cs := range req.CapabilitySets {
		if in := cs.InputCapabilitySet; in != nil {
			in.KeyboardLayout = c.opts.layout()
		}
	}

	if c.enableRFX {
		// Set MultifragmentUpdate MaxRequestSize large enough for RFX tiles
		for i, cap := range req.CapabilitySets {
			if cap.MultifragmentUpdateCapabilitySet != nil {
				req.CapabilitySets[i].MultifragmentUpdateCapabilitySet.MaxRequestSize = 0x200000 // 2MB
				break
			}
		}
		req.CapabilitySets = append(req.CapabilitySets,
			pdu.NewSurfaceCommandsCapabilitySet(),
			pdu.NewBitmapCodecsWithRFXCapabilitySet(),
		)
	}

	return c.mcsLayer.Send(userID, globalCh, req.Serialize())
}
