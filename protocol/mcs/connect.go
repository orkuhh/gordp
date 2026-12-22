package mcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/orkuhh/gordp/protocol/encoding"
	"github.com/orkuhh/gordp/protocol/gcc"
)

// ConnectPDUApplication identifies an MCS Connect PDU application tag (T.125).
type ConnectPDUApplication uint8

const (
	connectInitial ConnectPDUApplication = iota + 101
	connectResponse
	connectAdditional
	connectResult
)

// ConnectPDU wraps an MCS Connect Initial or Connect Response PDU.
type ConnectPDU struct {
	Application           ConnectPDUApplication
	ClientConnectInitial  *ClientConnectInitial
	ServerConnectResponse *ServerConnectResponse
}

// Serialize encodes the connect PDU to wire format.
func (pdu *ConnectPDU) Serialize() []byte {
	var data []byte

	switch pdu.Application {
	case connectInitial:
		data = pdu.ClientConnectInitial.Serialize()
	}

	buf := new(bytes.Buffer)

	encoding.BerWriteApplicationTag(uint8(pdu.Application), len(data), buf)
	buf.Write(data)

	return buf.Bytes()
}

// Deserialize decodes an MCS Connect PDU from wire format.
func (pdu *ConnectPDU) Deserialize(wire io.Reader) error {
	var (
		application uint8
		err         error
	)

	application, err = encoding.BerReadApplicationTag(wire)
	if err != nil {
		return err
	}
	pdu.Application = ConnectPDUApplication(application)

	_, err = encoding.BerReadLength(wire)
	if err != nil {
		return err
	}

	switch pdu.Application {
	case connectResponse:
		pdu.ServerConnectResponse = &ServerConnectResponse{}

		return pdu.ServerConnectResponse.Deserialize(wire)
	}

	return fmt.Errorf("%w: application=%v", ErrUnknownConnectApplication, pdu.Application)
}

// ClientConnectInitial represents an MCS Connect Initial PDU (T.125).
type ClientConnectInitial struct {
	calledDomainSelector  []byte
	callingDomainSelector []byte
	upwardFlag            bool
	targetParameters      domainParameters
	minimumParameters     domainParameters
	maximumParameters     domainParameters
	userData              *gcc.ConferenceCreateRequest
}

// NewClientMCSConnectInitial constructs a ClientConnectInitial wrapping userData.
func NewClientMCSConnectInitial(userData []byte) *ClientConnectInitial {
	pdu := ClientConnectInitial{
		calledDomainSelector:  []byte{0x01},
		callingDomainSelector: []byte{0x01},
		upwardFlag:            true,
		targetParameters: domainParameters{
			maxChannelIds:   34,
			maxUserIds:      2,
			maxTokenIds:     0,
			numPriorities:   1,
			minThroughput:   0,
			maxHeight:       1,
			maxMCSPDUsize:   65535,
			protocolVersion: 2,
		},
		minimumParameters: domainParameters{
			maxChannelIds:   1,
			maxUserIds:      1,
			maxTokenIds:     1,
			numPriorities:   1,
			minThroughput:   0,
			maxHeight:       1,
			maxMCSPDUsize:   1056,
			protocolVersion: 2,
		},
		maximumParameters: domainParameters{
			maxChannelIds:   65535,
			maxUserIds:      65535,
			maxTokenIds:     65535,
			numPriorities:   1,
			minThroughput:   0,
			maxHeight:       1,
			maxMCSPDUsize:   65535,
			protocolVersion: 2,
		},
		userData: gcc.NewConferenceCreateRequest(userData),
	}

	return &pdu
}

// Serialize encodes the Connect Initial PDU payload to wire format.
func (pdu *ClientConnectInitial) Serialize() []byte {
	buf := new(bytes.Buffer)

	encoding.BerWriteOctetString(pdu.calledDomainSelector, buf)
	encoding.BerWriteOctetString(pdu.callingDomainSelector, buf)
	encoding.BerWriteBoolean(pdu.upwardFlag, buf)
	encoding.BerWriteSequence(pdu.targetParameters.Serialize(), buf)
	encoding.BerWriteSequence(pdu.minimumParameters.Serialize(), buf)
	encoding.BerWriteSequence(pdu.maximumParameters.Serialize(), buf)
	encoding.BerWriteOctetString(pdu.userData.Serialize(), buf)

	return buf.Bytes()
}

// ServerConnectResponse represents an MCS Connect Response PDU (T.125).
type ServerConnectResponse struct {
	Result           uint8
	calledConnectId  int
	DomainParameters domainParameters
	UserData         gcc.ConferenceCreateResponse
}

// Deserialize decodes the Connect Response PDU payload from wire format.
func (pdu *ServerConnectResponse) Deserialize(wire io.Reader) error {
	var err error

	pdu.Result, err = encoding.BerReadEnumerated(wire)
	if err != nil {
		return err
	}

	pdu.calledConnectId, err = encoding.BerReadInteger(wire)
	if err != nil {
		return err
	}

	universalTag, err := encoding.BerReadUniversalTag(encoding.TagSequence, true, wire)
	if err != nil {
		return err
	}

	if !universalTag {
		return errors.New("bad BER tags")
	}

	_, err = encoding.BerReadLength(wire)
	if err != nil {
		return err
	}

	err = pdu.DomainParameters.Deserialize(wire)
	if err != nil {
		return err
	}

	universalTag, err = encoding.BerReadUniversalTag(encoding.TagOctetString, false, wire)
	if err != nil {
		return err
	}

	if !universalTag {
		return errors.New("invalid expected BER tag")
	}

	_, err = encoding.BerReadLength(wire)
	if err != nil {
		return err
	}

	return pdu.UserData.Deserialize(wire)
}

// Connect sends MCS Connect Initial and receives MCS Connect Response.
func (p *Protocol) Connect(userData []byte) (io.Reader, error) {
	if err := p.SendConnectInitial(userData); err != nil {
		return nil, err
	}
	return p.ReceiveConnectResponse()
}

// SendConnectInitial sends the MCS Connect Initial PDU with the client
// user data.
func (p *Protocol) SendConnectInitial(userData []byte) error {
	req := ConnectPDU{
		Application:          connectInitial,
		ClientConnectInitial: NewClientMCSConnectInitial(userData),
	}
	if err := p.x224Conn.Send(req.Serialize()); err != nil {
		return fmt.Errorf("client MCS connect initial request: %w", err)
	}
	return nil
}

// ReceiveConnectResponse reads the MCS Connect Response PDU and returns
// the server user data after it.
func (p *Protocol) ReceiveConnectResponse() (io.Reader, error) {
	wire, err := p.x224Conn.Receive()
	if err != nil {
		return nil, err
	}

	var resp ConnectPDU
	if err = resp.Deserialize(wire); err != nil {
		return nil, fmt.Errorf("server MCS connect response: %w", err)
	}

	if resp.ServerConnectResponse.Result != RTSuccessful {
		return nil, fmt.Errorf("unsuccessful MCS connect initial; result=%d", resp.ServerConnectResponse.Result)
	}

	return wire, nil
}
