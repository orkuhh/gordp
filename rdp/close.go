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
	c.readWatchMu.Lock()
	c.connMu.Lock()
	if c.closed {
		c.connMu.Unlock()
		c.lastReadDoneCh = nil
		c.readWatchMu.Unlock()
		return nil
	}
	c.closed = true
	conn := c.conn
	c.connMu.Unlock()
	// Stop and release any cached ReadUpdate cancellation registration so a
	// long-lived context cannot retain the client or fire after Close.
	c.clearReadWatchLocked()
	c.lastReadDoneCh = nil
	c.readWatchMu.Unlock()

	var err error
	if conn != nil {
		err = conn.Close()
	}

	// Release retained EGFX reassembly/decompression buffers only after
	// closing the transport, preserving the dataMu -> mu lock order. A
	// callback calling Close holds dataMu; releaseBuffers is non-blocking and
	// the callback's finishing path drops its buffers via isClosed.
	c.mu.RLock()
	dc := c.displayControl
	g := c.graphics
	c.mu.RUnlock()
	if dc != nil {
		dc.releaseBuffers()
	} else if g != nil {
		g.releaseBuffers()
	}
	return err
}

// isClosed reports whether Close has been called.
func (c *Client) isClosed() bool {
	if c == nil {
		return false
	}
	c.connMu.RLock()
	closed := c.closed
	c.connMu.RUnlock()
	return closed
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
			_, hasDeadline := ctx.Deadline()
			if !hasDeadline {
				c.connMu.Lock()
				if !c.closed && c.conn != nil {
					_ = c.conn.SetWriteDeadline(time.Now().Add(defaultDisconnectWait))
				}
				c.connMu.Unlock()
			}
			// Rely solely on context.AfterFunc for ctx deadlines (never
			// conn.SetWriteDeadline(ctxDeadline)) so ctx.Err() is guaranteed
			// non-nil before a blocked write unblocks.
			stop := func() {
				c.connMu.Lock()
				if !c.closed && c.conn != nil {
					_ = c.conn.SetWriteDeadline(time.Time{})
				}
				c.connMu.Unlock()
			}
			if ctx.Done() != nil {
				done := make(chan struct{})
				s := context.AfterFunc(ctx, func() {
					defer close(done)
					c.connMu.Lock()
					if !c.closed && c.conn != nil {
						_ = c.conn.SetWriteDeadline(time.Unix(1, 0))
					}
					c.connMu.Unlock()
				})
				stop = func() {
					if !s() {
						<-done
					}
					c.connMu.Lock()
					if !c.closed && c.conn != nil {
						_ = c.conn.SetWriteDeadline(time.Time{})
					}
					c.connMu.Unlock()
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
