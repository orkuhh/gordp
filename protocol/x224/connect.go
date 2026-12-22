package x224

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
)

// ConnectionRequest represents an X.224 Connection Request (CR) TPDU.
type ConnectionRequest struct {
	li           uint8
	CRCDT        uint8
	DSTREF       uint16
	SRCREF       uint16
	ClassOption  uint8
	VariablePart []byte // unused/unsupported; kept for backwards compatibility
	UserData     []byte
}

// Serialize encodes the X.224 Connection Request TPDU to wire format.
func (pdu *ConnectionRequest) Serialize() []byte {
	const x224FixedPartLen = 6 // without length indicator (LI)

	li := x224FixedPartLen + len(pdu.UserData)
	if li > 0xfe {
		return nil
	}

	buf := new(bytes.Buffer)

	_ = binary.Write(buf, binary.BigEndian, uint8(li)) // #nosec G115 -- bounded above
	_ = binary.Write(buf, binary.BigEndian, pdu.CRCDT)
	_ = binary.Write(buf, binary.BigEndian, pdu.DSTREF)
	_ = binary.Write(buf, binary.BigEndian, pdu.SRCREF)
	_ = binary.Write(buf, binary.BigEndian, pdu.ClassOption)

	buf.Write(pdu.UserData)

	return buf.Bytes()
}

// ConnectionConfirm represents an X.224 Connection Confirm (CC) TPDU.
type ConnectionConfirm struct {
	LI          uint8
	CCCDT       uint8
	DSTREF      uint16
	SRCREF      uint16
	ClassOption uint8
}

// Deserialize decodes the X.224 Connection Confirm TPDU from wire format.
func (pdu *ConnectionConfirm) Deserialize(wire io.Reader) error {
	const fixedPartLen uint8 = 0x06

	err := binary.Read(wire, binary.BigEndian, &pdu.LI)
	if err != nil {
		return err
	}

	if pdu.LI < fixedPartLen || pdu.LI == 0xff {
		return ErrSmallConnectionConfirmLength
	}

	err = binary.Read(wire, binary.BigEndian, &pdu.CCCDT)
	if err != nil {
		return err
	}

	if pdu.CCCDT&0xf0 != 0xd0 { // connection confirm code
		return ErrWrongConnectionConfirmCode
	}

	err = binary.Read(wire, binary.BigEndian, &pdu.DSTREF)
	if err != nil {
		return err
	}

	err = binary.Read(wire, binary.BigEndian, &pdu.SRCREF)
	if err != nil {
		return err
	}

	err = binary.Read(wire, binary.BigEndian, &pdu.ClassOption)
	if err != nil {
		return err
	}

	return nil
}

// Connect sends an X.224 Connection Request with userData and validates the
// returned Connection Confirm TPDU.
func (p *Protocol) Connect(userData []byte) (io.Reader, error) {
	var (
		wire io.Reader
		err  error
	)

	if 6+len(userData) > 0xfe {
		return nil, fmt.Errorf("x224: connection request user data too large (%d bytes)", len(userData))
	}

	req := ConnectionRequest{
		CRCDT:        0xE0, // TPDU_CONNECTION_REQUEST
		DSTREF:       0,
		SRCREF:       0,
		ClassOption:  0,
		VariablePart: nil,
		UserData:     userData,
	}

	if err = p.tpktConn.Send(req.Serialize()); err != nil {
		return nil, fmt.Errorf("client connection request: %w", err)
	}

	wire, err = p.tpktConn.Receive()
	if err != nil {
		return nil, fmt.Errorf("receive connection response: %w", err)
	}

	var resp ConnectionConfirm
	if err = resp.Deserialize(wire); err != nil {
		return nil, fmt.Errorf("server connection confirm: %w", err)
	}

	return wire, nil
}
