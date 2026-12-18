package pdu

import (
	"encoding/binary"
	"fmt"
	"io"
)

// ErrorInfoPDUData represents the TS_SET_ERROR_INFO_PDU structure (MS-RDPBCGR 2.2.5.1.1).
type ErrorInfoPDUData struct {
	ErrorInfo uint32
}

// Deserialize decodes the PDU data from wire format.
func (pdu *ErrorInfoPDUData) Deserialize(wire io.Reader) error {
	return binary.Read(wire, binary.LittleEndian, &pdu.ErrorInfo)
}

// String returns the string representation of the error info code.
func (pdu *ErrorInfoPDUData) String() string {
	return fmt.Sprintf("0x%08x", pdu.ErrorInfo)
}
