// Package fastpath implements the RDP Fast-Path protocol as specified in MS-RDPBCGR.
// Fast-Path provides optimized encoding for input and output PDUs.
package fastpath

import (
	"io"
)

// Protocol reads Fast-Path Update PDUs from an underlying io.ReadWriter.
type Protocol struct {
	conn io.ReadWriter

	rxHdr         [3]byte
	rxPDU         UpdatePDU
	updatePDUData []byte
}

// New creates a new Fast-Path Protocol reading from conn.
func New(conn io.ReadWriter) *Protocol {
	return &Protocol{
		conn: conn,

		updatePDUData: make([]byte, 32*1024),
	}
}
