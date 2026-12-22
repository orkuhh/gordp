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

type Protocol struct {
	conn  io.ReadWriteCloser
	rxHdr [headerLen]byte
	rxBuf []byte
	rx    bytes.Reader

	txMu  sync.Mutex
	txBuf []byte
}

func New(conn io.ReadWriteCloser) *Protocol {
	return &Protocol{
		conn: conn,
	}
}
