package fastpath

import (
	"errors"
	"io"
)

// UpdatePDUAction identifies the action bits in a Fast-Path header byte.
type UpdatePDUAction uint8

const (
	// UpdatePDUActionFastPath indicates a Fast-Path output PDU.
	UpdatePDUActionFastPath UpdatePDUAction = 0x0
	// UpdatePDUActionX224 indicates an X.224 (TPKT) packet instead of Fast-Path.
	UpdatePDUActionX224 UpdatePDUAction = 0x3
)

// UpdatePDUFlag holds the security flags from a Fast-Path header byte.
type UpdatePDUFlag uint8

const (
	// UpdatePDUFlagSecureChecksum indicates a salted MAC checksum is present.
	UpdatePDUFlagSecureChecksum UpdatePDUFlag = 0x1
	// UpdatePDUFlagEncrypted indicates the Fast-Path payload is encrypted.
	UpdatePDUFlagEncrypted UpdatePDUFlag = 0x2
)

// UpdatePDU represents a decoded Fast-Path output PDU (MS-RDPBCGR 2.2.9.1.2).
type UpdatePDU struct {
	Action UpdatePDUAction
	Flags  UpdatePDUFlag
	Data   []byte
}

var (
	// ErrUnexpectedX224 is returned when an X.224/TPKT header is read on the Fast-Path stream.
	ErrUnexpectedX224       = errors.New("unexpected x224")
	errChecksumUnsupported  = errors.New("checksum not supported")
	errEncryptedUnsupported = errors.New("encryption not supported")
	errTooBigPacket         = errors.New("too big packet")
	errShortFastPathHeader  = errors.New("fast-path PDU shorter than its header")
)

func (pdu *UpdatePDU) deserializeWithHdr(wire io.Reader, hdr *[3]byte) error {
	br, isByteReader := wire.(io.ByteReader)
	var err error
	if isByteReader {
		hdr[0], err = br.ReadByte()
	} else {
		_, err = io.ReadFull(wire, hdr[:1])
	}
	if err != nil {
		return err
	}
	pdu.Action = UpdatePDUAction(hdr[0] & 0x3)
	pdu.Flags = UpdatePDUFlag((hdr[0] >> 6) & 0x3)

	if pdu.Action == UpdatePDUActionX224 {
		return ErrUnexpectedX224
	}
	if pdu.Flags&UpdatePDUFlagSecureChecksum == UpdatePDUFlagSecureChecksum {
		return errChecksumUnsupported
	}
	if pdu.Flags&UpdatePDUFlagEncrypted == UpdatePDUFlagEncrypted {
		return errEncryptedUnsupported
	}

	if isByteReader {
		hdr[1], err = br.ReadByte()
	} else {
		_, err = io.ReadFull(wire, hdr[1:2])
	}
	if err != nil {
		return err
	}
	length1 := hdr[1]
	length := uint16(length1)
	headerLen := uint16(2)

	if length1&0x80 != 0 {
		if isByteReader {
			hdr[2], err = br.ReadByte()
		} else {
			_, err = io.ReadFull(wire, hdr[2:3])
		}
		if err != nil {
			return err
		}
		length = uint16(length1&0x7f)<<8 | uint16(hdr[2])
		headerLen = 3
	}

	if length > 0x7FFF {
		return errTooBigPacket
	}
	if length < headerLen {
		return errShortFastPathHeader
	}
	length -= headerLen

	if cap(pdu.Data) >= int(length) {
		pdu.Data = pdu.Data[:length]
	} else {
		pdu.Data = make([]byte, length)
	}

	_, err = io.ReadFull(wire, pdu.Data)
	return err
}

// Deserialize reads a single Fast-Path Update PDU from wire.
func (pdu *UpdatePDU) Deserialize(wire io.Reader) error {
	var hdr [3]byte
	return pdu.deserializeWithHdr(wire, &hdr)
}

// Receive reads one Fast-Path Update PDU. The returned UpdatePDU and its Data
// slice alias internal storage and remain valid only until the next Receive call.
func (i *Protocol) Receive() (*UpdatePDU, error) {
	i.rxPDU = UpdatePDU{Data: i.updatePDUData}
	if err := i.rxPDU.deserializeWithHdr(i.conn, &i.rxHdr); err != nil {
		return nil, err
	}
	if cap(i.rxPDU.Data) > cap(i.updatePDUData) {
		i.updatePDUData = i.rxPDU.Data[:cap(i.rxPDU.Data)]
	}
	return &i.rxPDU, nil
}
