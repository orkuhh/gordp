package rdp

import "net"

// Read reads raw bytes from the RDP connection's buffered reader.
func (c *Client) Read(b []byte) (int, error) {
	c.connMu.RLock()
	br := c.buffReader
	closed := c.closed
	c.connMu.RUnlock()
	if closed || br == nil {
		return 0, net.ErrClosed
	}
	return br.Read(b)
}
