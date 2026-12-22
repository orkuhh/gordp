// Package mcs implements the Multipoint Communication Service (T.125) protocol
// layer for RDP connections as specified in MS-RDPBCGR.
package mcs

import "github.com/orkuhh/gordp/protocol/x224"

// Protocol implements the T.125 MCS layer over an X.224 connection.
type Protocol struct {
	x224Conn x224Conn
}

// New creates a new MCS Protocol layered over x224Conn.
func New(x224Conn *x224.Protocol) *Protocol {
	return &Protocol{
		x224Conn: x224Conn,
	}
}

// newWithConn creates a Protocol with a custom x224Conn (for testing)
func newWithConn(conn x224Conn) *Protocol {
	return &Protocol{
		x224Conn: conn,
	}
}
