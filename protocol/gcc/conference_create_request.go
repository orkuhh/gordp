// Package gcc implements Generic Conference Control (T.124) structures
// used in RDP connection sequence as specified in MS-RDPBCGR.
package gcc

var t124_02_98_oid = [6]byte{0, 0, 20, 124, 0, 1}

const (
	h221CSKey = "Duca"
	h221SCKey = "McDn"
)

// ConferenceCreateRequest represents a T.124 GCC Conference Create Request PDU.
type ConferenceCreateRequest struct {
	UserData []byte
}

// NewConferenceCreateRequest creates a ConferenceCreateRequest wrapping userData.
func NewConferenceCreateRequest(userData []byte) *ConferenceCreateRequest {
	return &ConferenceCreateRequest{
		UserData: userData,
	}
}

func appendPERLength(dst []byte, value uint16) []byte {
	if value > 0x7f {
		return append(dst, byte(value>>8)|0x80, byte(value))
	}
	return append(dst, byte(value))
}

// Serialize encodes the Conference Create Request to PER wire format.
func (r *ConferenceCreateRequest) Serialize() []byte {
	if 14+len(r.UserData) > 0x3fff {
		return nil
	}

	// Pre-size for the fixed header (including both 2-byte length determinants)
	// plus the user data so the whole PDU is built in a single allocation.
	buf := make([]byte, 0, 23+len(r.UserData))

	buf = append(buf, 0) // choice
	buf = append(buf, 5) // OID length determinant
	buf = append(buf,
		(t124_02_98_oid[0]<<4)|(t124_02_98_oid[1]&0x0f),
		t124_02_98_oid[2],
		t124_02_98_oid[3],
		t124_02_98_oid[4],
		t124_02_98_oid[5],
	)
	buf = appendPERLength(buf, uint16(14+len(r.UserData))) // #nosec G115

	buf = append(buf, 0)    // choice
	buf = append(buf, 0x08) // selection
	// PerWriteNumericString("1", 1)
	buf = append(buf, 0x00, 0x10)
	buf = append(buf, 0x00) // padding
	buf = append(buf, 0x01) // numberOfSet
	buf = append(buf, 0xc0) // choice
	// PerWriteOctetStream(h221CSKey, 4)
	buf = append(buf, 0x00)
	buf = append(buf, h221CSKey...)
	// PerWriteOctetStream(string(r.UserData), 0)
	buf = appendPERLength(buf, uint16(len(r.UserData))) // #nosec G115
	buf = append(buf, r.UserData...)

	return buf
}
