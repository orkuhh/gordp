package rdp

import (
	"context"
	"errors"
	"time"
)

const (
	pduType2ShutdownRequest uint8 = 0x24
	defaultDisconnectWait         = 2 * time.Second
)

// Close closes the RDP connection and releases resources. It is idempotent and
// safe to call concurrently with writers; it does not write to the connection.
func (c *Client) Close() error {
	c.connMu.Lock()
	if c.closed {
		c.connMu.Unlock()
		return nil
	}
	c.closed = true
	conn := c.conn
	c.connMu.Unlock()
	if conn == nil {
		return nil
	}
	return conn.Close()
}

// Disconnect sends a best-effort MS-RDPBCGR Shutdown Request PDU when a
// session is active, bounded by ctx (or a 2s default timeout), and then closes
// the connection via Close.
func (c *Client) Disconnect(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	c.mu.RLock()
	userID := c.userID
	shareID := c.shareID
	globalCh := c.channelIDMap["global"]
	c.mu.RUnlock()

	conn, closed := c.currentConn()
	var sendErr error
	if !closed && conn != nil && c.mcsLayer != nil && userID != 0 && shareID != 0 && globalCh != 0 {
		if err := ctx.Err(); err != nil {
			sendErr = err
		} else {
			deadline, ok := ctx.Deadline()
			if !ok {
				deadline = time.Now().Add(defaultDisconnectWait)
			}
			_ = conn.SetWriteDeadline(deadline)
			stop := func() {}
			if ctx.Done() != nil {
				done := make(chan struct{})
				s := context.AfterFunc(ctx, func() {
					defer close(done)
					_ = conn.SetWriteDeadline(time.Now().Add(-time.Second))
				})
				stop = func() {
					if !s() {
						<-done
					}
					_ = conn.SetWriteDeadline(time.Time{})
				}
			} else {
				stop = func() {
					_ = conn.SetWriteDeadline(time.Time{})
				}
			}
			dataHdr, err := buildShareDataHeaderChecked(shareID, pduType2ShutdownRequest, nil)
			if err == nil {
				var pkt []byte
				pkt, err = buildShareControlHeaderChecked(0x0007, userID, dataHdr)
				if err == nil {
					err = c.mcsLayer.Send(userID, globalCh, pkt)
				}
			}
			stop()
			if err != nil {
				if ctx.Err() != nil {
					sendErr = ctx.Err()
				} else {
					sendErr = err
				}
			}
		}
	}
	return errors.Join(sendErr, c.Close())
}
