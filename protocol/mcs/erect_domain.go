package mcs

import (
	"bytes"
	"fmt"

	"github.com/orkuhh/gordp/protocol/encoding"
)

// ClientErectDomainRequest represents an MCS Erect Domain Request PDU (T.125).
type ClientErectDomainRequest struct{}

// Serialize encodes the erect domain request to wire format.
func (pdu *ClientErectDomainRequest) Serialize() []byte {
	buf := new(bytes.Buffer)

	encoding.PerWriteInteger(0, buf)
	encoding.PerWriteInteger(0, buf)

	return buf.Bytes()
}

// ErectDomain sends an MCS Erect Domain Request PDU.
func (p *Protocol) ErectDomain() error {
	req := DomainPDU{
		Application:              erectDomainRequest,
		ClientErectDomainRequest: &ClientErectDomainRequest{},
	}

	if err := p.x224Conn.Send(req.Serialize()); err != nil {
		return fmt.Errorf("client MCS erect domain request: %w", err)
	}

	return nil
}
