package rdp

import (
	"io"
	"net"
	"testing"

	"github.com/orkuhh/gordp/protocol/pdu"
	"github.com/orkuhh/gordp/protocol/tpkt"
	"github.com/orkuhh/gordp/protocol/x224"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConnectionInitiationRejectsPlaintextDowngrade(t *testing.T) {
	runWithServerReply := func(requested pdu.NegotiationProtocol, useNLA bool) error {
		cliConn, srvConn := net.Pipe()
		defer cliConn.Close()
		defer srvConn.Close()

		go func() {
			// Read client's TPKT+X224 Connection Request, then reply with X.224 CC selecting RDP (0).
			srvTPKT := tpkt.New(srvConn)
			if r, err := srvTPKT.Receive(); err == nil {
				_, _ = io.Copy(io.Discard, r)
			}
			// X.224 CC (LI=14, CC=0xD0, dstRef=0, srcRef=0, class=0) + RDP_NEG_RSP (type=2, flags=0, len=8, proto=0/RDP).
			cc := []byte{
				0x0e, 0xd0, 0x00, 0x00, 0x00, 0x00, 0x00,
				0x02, 0x00, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00,
			}
			_ = srvTPKT.Send(cc)
		}()

		tpktLayer := tpkt.New(cliConn)
		c := &Client{
			conn:             cliConn,
			tpktLayer:        tpktLayer,
			x224Layer:        x224.New(tpktLayer),
			selectedProtocol: requested,
			useNLA:           useNLA,
		}
		return c.connectionInitiation()
	}

	// Requesting TLS or NLA and receiving plaintext RDP must be rejected.
	err := runWithServerReply(pdu.NegotiationProtocolSSL, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "downgrade")

	err = runWithServerReply(pdu.NegotiationProtocolSSL, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "downgrade")

	// Requesting unencrypted standard RDP is also strictly rejected.
	err = runWithServerReply(pdu.NegotiationProtocolRDP, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "downgrade")
}
