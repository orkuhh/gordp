// Package tpkt implements the TPKT transport protocol (RFC 1006) used as
// the base transport layer for RDP connections.
package tpkt

import (
	"bytes"
	"io"
	"sync"
)

const (
	headerLen = 4
)

// Protocol frames RFC 1006 TPKT packets over an io.ReadWriteCloser.
type Protocol struct {
	conn  io.ReadWriteCloser
	rxHdr [headerLen]byte
	rxBuf []byte
	rx    bytes.Reader

	txMu   sync.Mutex
	txBuf  []byte
	txUsed int
}

// New creates a new TPKT Protocol over conn.
func New(conn io.ReadWriteCloser) *Protocol {
	return &Protocol{
		conn: conn,
	}
}
