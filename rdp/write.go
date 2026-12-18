package rdp

import "net"

// Write writes raw bytes to the underlying RDP connection, serialized so
// concurrent control/reply writes cannot interleave with input or channel PDUs.
func (c *Client) Write(b []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	c.connMu.RLock()
	conn := c.conn
	closed := c.closed
	c.connMu.RUnlock()
	if closed || conn == nil {
		return 0, net.ErrClosed
	}
	return conn.Write(b)
}
