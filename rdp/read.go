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

// ReadByte reads and returns the next byte from the RDP connection's buffered
// reader. Implementing io.ByteReader lets protocol readers (such as FastPath)
// consume header bytes directly without a temporary slice or io.ReadFull.
func (c *Client) ReadByte() (byte, error) {
	c.connMu.RLock()
	br := c.buffReader
	closed := c.closed
	c.connMu.RUnlock()
	if closed || br == nil {
		return 0, net.ErrClosed
	}
	return br.ReadByte()
}
