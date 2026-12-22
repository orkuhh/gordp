package gcc

import (
	"errors"
	"io"

	"github.com/orkuhh/gordp/protocol/encoding"
)

// ConferenceCreateResponse parses a T.124 GCC Conference Create Response header.
type ConferenceCreateResponse struct{}

// Deserialize validates and consumes the Conference Create Response header,
// leaving wire positioned at the server user data blocks.
func (r *ConferenceCreateResponse) Deserialize(wire io.Reader) error {
	_, err := encoding.PerReadChoice(wire)
	if err != nil {
		return err
	}

	var objectIdentifier bool

	objectIdentifier, err = encoding.PerReadObjectIdentifier(t124_02_98_oid, wire)
	if err != nil {
		return err
	}

	if !objectIdentifier {
		return errors.New("bad object identifier t124")
	}

	connectDataLen, err := encoding.PerReadLength(wire)
	if err != nil {
		return err
	}
	if l, ok := wire.(interface{ Len() int }); ok && connectDataLen > l.Len() {
		return errors.New("gcc: conference create response length exceeds remaining bytes")
	}

	_, err = encoding.PerReadChoice(wire)
	if err != nil {
		return err
	}

	_, err = encoding.PerReadInteger16(1001, wire)
	if err != nil {
		return err
	}

	_, err = encoding.PerReadInteger(wire)
	if err != nil {
		return err
	}

	_, err = encoding.PerReadEnumerates(wire)
	if err != nil {
		return err
	}

	_, err = encoding.PerReadNumberOfSet(wire)
	if err != nil {
		return err
	}

	_, err = encoding.PerReadChoice(wire)
	if err != nil {
		return err
	}

	var octetStream bool

	octetStream, err = encoding.PerReadOctetStream([]byte(h221SCKey), 4, wire)
	if err != nil {
		return err
	}

	if !octetStream {
		return errors.New("bad H221 SC_KEY")
	}

	userDataLen, err := encoding.PerReadLength(wire)
	if err != nil {
		return err
	}
	if l, ok := wire.(interface{ Len() int }); ok && userDataLen > l.Len() {
		return errors.New("gcc: user data length exceeds remaining bytes")
	}

	return nil
}
