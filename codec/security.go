package codec

import (
	"encoding/binary"
	"io"
)

// WrapSecurityFlag wraps data with an RDP security header containing the specified flag.
func WrapSecurityFlag(flag uint16, data []byte) []byte {
	out := make([]byte, 4+len(data))
	binary.LittleEndian.PutUint16(out[0:2], flag)
	copy(out[4:], data)
	return out
}

// UnwrapSecurityFlag reads and returns the security flag from an RDP security header.
func UnwrapSecurityFlag(wire io.Reader) (uint16, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(wire, hdr[:]); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(hdr[0:2]), nil
}
