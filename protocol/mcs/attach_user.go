package mcs

import (
	"errors"
	"fmt"
	"io"

	"github.com/orkuhh/gordp/protocol/encoding"
)

// ClientAttachUserRequest represents an MCS Attach User Request PDU (T.125).
type ClientAttachUserRequest struct{}

// Serialize encodes the attach user request (empty in T.125).
func (pdu *ClientAttachUserRequest) Serialize() []byte {
	// empty structure in T.125, section 7, page 18
	return nil
}

// ServerAttachUserConfirm represents an MCS Attach User Confirm PDU (T.125).
type ServerAttachUserConfirm struct {
	Result    uint8
	Initiator uint16
}

// Deserialize decodes the attach user confirm from wire format.
func (pdu *ServerAttachUserConfirm) Deserialize(wire io.Reader) error {
	var err error

	pdu.Result, err = encoding.PerReadEnumerates(wire)
	if err != nil {
		return err
	}

	pdu.Initiator, err = encoding.PerReadInteger16(1001, wire)
	if err != nil {
		if pdu.Result != RTSuccessful && errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}

	return nil
}

// AttachUser sends an MCS Attach User Request and returns the assigned user channel ID.
func (p *Protocol) AttachUser() (uint16, error) {
	req := DomainPDU{
		Application:             attachUserRequest,
		ClientAttachUserRequest: &ClientAttachUserRequest{},
	}

	if err := p.x224Conn.Send(req.Serialize()); err != nil {
		return 0, fmt.Errorf("client MCS attach user request: %w", err)
	}

	wire, err := p.x224Conn.Receive()
	if err != nil {
		return 0, err
	}

	var resp DomainPDU
	if err = resp.Deserialize(wire); err != nil {
		return 0, fmt.Errorf("server MCS attach user confirm response: %w", err)
	}

	if resp.ServerAttachUserConfirm == nil {
		return 0, errors.New("server MCS attach user confirm missing payload")
	}

	if resp.ServerAttachUserConfirm.Result != RTSuccessful {
		return 0, fmt.Errorf("unsuccessful MCS attach user; result=%d", resp.ServerAttachUserConfirm.Result)
	}

	return resp.ServerAttachUserConfirm.Initiator, nil
}
