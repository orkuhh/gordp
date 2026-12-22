// Package auth implements authentication for RDP NLA (NTLMv2 + CredSSP).
package auth

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
)

// TSRequest represents a decoded CredSSP request
type TSRequest struct {
	Version     int
	NegoTokens  []NegoToken
	AuthInfo    []byte
	PubKeyAuth  []byte
	ClientNonce []byte // For version 5+ (reserved for callers that keep a direction-specific copy)
	ErrorCode   uint32 // For version 3+
	ServerNonce []byte // Context tag [5]; serverNonce in a challenge, clientNonce in a client request
}

const (
	clientServerHashMagic = "CredSSP Client-To-Server Binding Hash\x00"
	serverClientHashMagic = "CredSSP Server-To-Client Binding Hash\x00"
)

// Magic strings for CredSSP version 5+ public key hashing (includes null terminator).
// Do not mutate these slices; ComputeClientPubKeyAuth and VerifyServerPubKeyAuth
// use immutable internal constants instead.
var (
	ClientServerHashMagic = []byte(clientServerHashMagic)
	ServerClientHashMagic = []byte(serverClientHashMagic)
)

// ComputeClientPubKeyAuth computes the client-to-server CredSSP pubKeyAuth value.
// For version 2-4: just encrypt the public key.
// For version 5+: compute SHA256(magic || nonce || pubKey) and encrypt.
// The nonce is the binding nonce selected for this handshake; for modern servers
// that send a serverNonce in the challenge, use that server nonce rather than
// the client's initial nonce.
func ComputeClientPubKeyAuth(version int, pubKey, nonce []byte) []byte {
	if version >= 5 && len(nonce) > 0 {
		// Version 5+: Hash-based binding.
		// SHA256(clientServerHashMagic || selectedNonce || SubjectPublicKey)
		h := sha256.New()
		_, _ = io.WriteString(h, clientServerHashMagic)
		h.Write(nonce)
		h.Write(pubKey)
		return h.Sum(nil)
	}
	// Version 2-4: Direct public key (will be encrypted by caller)
	return pubKey
}

// ValidateCredSSPVersion enforces INV-RDP-1 for CredSSP version negotiation:
// rejects Challenge version < 2 and Step-4 downgrades below negotiatedVersion.
func ValidateCredSSPVersion(negotiatedVersion, step4Version int) error {
	if negotiatedVersion < 2 {
		return fmt.Errorf("credssp: server version %d is below minimum supported version 2", negotiatedVersion)
	}
	if step4Version < negotiatedVersion {
		return fmt.Errorf("credssp: Step-4 version downgrade rejected (negotiated v%d, received v%d)", negotiatedVersion, step4Version)
	}
	return nil
}

// VerifyServerPubKeyAuth verifies the server's pubKeyAuth response.
// For version 2-4: server sends pubKey with first byte incremented by 1.
// For version 5+: server sends SHA256(ServerClientHashMagic || nonce || pubKey),
// using the same selected binding nonce as the client-to-server pubKeyAuth.
func VerifyServerPubKeyAuth(version int, serverPubKeyAuth, clientPubKey, nonce []byte) bool {
	if version < 2 || len(clientPubKey) == 0 || len(serverPubKeyAuth) == 0 {
		return false
	}
	if version >= 5 {
		if len(nonce) == 0 || len(serverPubKeyAuth) != sha256.Size {
			return false
		}
		// Version 5+: Hash-based verification
		h := sha256.New()
		_, _ = io.WriteString(h, serverClientHashMagic)
		h.Write(nonce)
		h.Write(clientPubKey)
		expected := h.Sum(nil)
		return subtle.ConstantTimeCompare(serverPubKeyAuth, expected) == 1
	}
	// Version 2-4: Server sends pubKey with first byte + 1
	if len(serverPubKeyAuth) != len(clientPubKey) {
		return false
	}
	expected := make([]byte, len(clientPubKey))
	copy(expected, clientPubKey)
	expected[0]++
	return subtle.ConstantTimeCompare(serverPubKeyAuth, expected) == 1
}

// CredSSPBindingNonce returns the nonce that should be used for CredSSP v5+
// public-key binding. If the server sent a serverNonce in its challenge, that
// nonce is authoritative; otherwise callers fall back to their locally generated
// client nonce for compatibility with older or incomplete peers.
func CredSSPBindingNonce(req *TSRequest, clientNonce []byte) []byte {
	if req != nil && len(req.ServerNonce) > 0 {
		return append([]byte(nil), req.ServerNonce...)
	}
	return append([]byte(nil), clientNonce...)
}

// NegoToken wraps an NTLM message
type NegoToken struct {
	Data []byte
}

// EncodeTSRequestWithNonce encodes a TSRequest with optional client nonce using
// the default modern CredSSP version (6). Use EncodeTSRequestWithVersion when
// matching a server-negotiated version explicitly.
//
// Per MS-CSSP, TSRequest is:
//
//	TSRequest ::= SEQUENCE {
//	   version     [0] INTEGER,
//	   negoTokens  [1] NegoData OPTIONAL,
//	   authInfo    [2] OCTET STRING OPTIONAL,
//	   pubKeyAuth  [3] OCTET STRING OPTIONAL,
//	   errorCode   [4] INTEGER OPTIONAL,       -- version 3+
//	   clientNonce [5] OCTET STRING OPTIONAL,  -- version 5+
//	}
//	NegoData ::= SEQUENCE OF NegoDataItem
//	NegoDataItem ::= SEQUENCE {
//	   negoToken [0] OCTET STRING
//	}
func EncodeTSRequestWithNonce(ntlmMessages [][]byte, authInfo []byte, pubKeyAuth []byte, clientNonce []byte) []byte {
	return EncodeTSRequestWithVersion(6, ntlmMessages, authInfo, pubKeyAuth, clientNonce)
}

// EncodeTSRequestWithVersion encodes a TSRequest with explicit version control
func EncodeTSRequestWithVersion(version int, ntlmMessages [][]byte, authInfo []byte, pubKeyAuth []byte, clientNonce []byte) []byte {
	buf := &bytes.Buffer{}

	// Build the inner content first
	inner := &bytes.Buffer{}

	// [0] version INTEGER
	versionBytes := encodeContextTag(0, encodeInteger(version))
	inner.Write(versionBytes)

	// [1] negoTokens NegoData OPTIONAL
	if len(ntlmMessages) > 0 {
		negoData := &bytes.Buffer{}
		for _, msg := range ntlmMessages {
			// NegoDataItem ::= SEQUENCE { negoToken [0] OCTET STRING }
			item := encodeSequence(encodeContextTag(0, encodeOctetString(msg)))
			negoData.Write(item)
		}
		// NegoData ::= SEQUENCE OF NegoDataItem
		negoTokens := encodeContextTag(1, encodeSequence(negoData.Bytes()))
		inner.Write(negoTokens)
	}

	// [2] authInfo OCTET STRING OPTIONAL
	if len(authInfo) > 0 {
		authInfoBytes := encodeContextTag(2, encodeOctetString(authInfo))
		inner.Write(authInfoBytes)
	}

	// [3] pubKeyAuth OCTET STRING OPTIONAL
	if len(pubKeyAuth) > 0 {
		pubKeyAuthBytes := encodeContextTag(3, encodeOctetString(pubKeyAuth))
		inner.Write(pubKeyAuthBytes)
	}

	// [5] clientNonce OCTET STRING OPTIONAL (version 5+)
	if len(clientNonce) > 0 {
		clientNonceBytes := encodeContextTag(5, encodeOctetString(clientNonce))
		inner.Write(clientNonceBytes)
	}

	// Wrap in SEQUENCE
	buf.Write(encodeSequence(inner.Bytes()))
	return buf.Bytes()
}

// DecodeTSRequest decodes a TSRequest from DER bytes, failing closed on malformed DER.
func DecodeTSRequest(data []byte) (*TSRequest, error) {
	req := &TSRequest{}

	// Parse outer SEQUENCE
	tag, content, step, err := parseTagExact(data)
	if err != nil {
		return nil, fmt.Errorf("credssp: malformed TSRequest: %w", err)
	}
	if tag != 0x30 {
		return nil, errors.New("credssp: TSRequest is not a DER SEQUENCE")
	}
	if step != len(data) {
		return nil, errors.New("credssp: trailing bytes after TSRequest SEQUENCE")
	}

	// Parse fields
	offset := 0
	var seen uint8
	for offset < len(content) {
		ftag, value, fstep, err := parseTagExact(content[offset:])
		if err != nil {
			return nil, fmt.Errorf("credssp: malformed TSRequest field: %w", err)
		}
		if ftag&0xE0 != 0xA0 {
			return nil, fmt.Errorf("credssp: unexpected TSRequest field tag 0x%02x", ftag)
		}
		ctxTag := ftag & 0x1F
		if ctxTag <= 5 {
			mask := uint8(1) << ctxTag
			if seen&mask != 0 {
				return nil, fmt.Errorf("credssp: duplicate TSRequest context tag [%d]", ctxTag)
			}
			seen |= mask
		}

		switch ctxTag {
		case 0: // version
			v, err := parseIntegerStrict(value)
			if err != nil {
				return nil, fmt.Errorf("credssp: invalid version: %w", err)
			}
			req.Version = v
		case 1: // negoTokens
			tokens, err := parseNegoTokensStrict(value)
			if err != nil {
				return nil, fmt.Errorf("credssp: invalid negoTokens: %w", err)
			}
			req.NegoTokens = tokens
		case 2: // authInfo
			inner, err := parseOctetStringStrict(value)
			if err != nil {
				return nil, fmt.Errorf("credssp: invalid authInfo: %w", err)
			}
			req.AuthInfo = inner
		case 3: // pubKeyAuth
			inner, err := parseOctetStringStrict(value)
			if err != nil {
				return nil, fmt.Errorf("credssp: invalid pubKeyAuth: %w", err)
			}
			req.PubKeyAuth = inner
		case 4: // errorCode (version 3+, signed NTSTATUS or unsigned uint32)
			code, err := parseNTStatusStrict(value)
			if err != nil {
				return nil, fmt.Errorf("credssp: invalid errorCode: %w", err)
			}
			req.ErrorCode = code
		case 5: // clientNonce/serverNonce (version 5+)
			inner, err := parseOctetStringStrict(value)
			if err != nil {
				return nil, fmt.Errorf("credssp: invalid nonce: %w", err)
			}
			req.ServerNonce = inner
		default:
			return nil, fmt.Errorf("credssp: unknown TSRequest context tag [%d]", ctxTag)
		}

		offset += fstep
	}

	return req, nil
}

// EncodeCredentials encodes TSCredentials with password authentication
//
//	TSCredentials ::= SEQUENCE {
//	   credType    [0] INTEGER,
//	   credentials [1] OCTET STRING
//	}
//	TSPasswordCreds ::= SEQUENCE {
//	   domainName [0] OCTET STRING,
//	   userName   [1] OCTET STRING,
//	   password   [2] OCTET STRING
//	}
func EncodeCredentials(domain, username, password []byte) []byte {
	// Encode TSPasswordCreds
	passCreds := &bytes.Buffer{}
	passCreds.Write(encodeContextTag(0, encodeOctetString(domain)))
	passCreds.Write(encodeContextTag(1, encodeOctetString(username)))
	passCreds.Write(encodeContextTag(2, encodeOctetString(password)))
	passCredsSeq := encodeSequence(passCreds.Bytes())

	// Encode TSCredentials
	creds := &bytes.Buffer{}
	creds.Write(encodeContextTag(0, encodeInteger(1))) // credType = 1 (password)
	creds.Write(encodeContextTag(1, encodeOctetString(passCredsSeq)))

	return encodeSequence(creds.Bytes())
}

// ASN.1 DER encoding helpers

func encodeLength(length int) []byte {
	if length < 128 {
		return []byte{byte(length)}
	}
	if length < 256 {
		return []byte{0x81, byte(length)}
	}
	if length < 65536 {
		return []byte{0x82, byte(length >> 8), byte(length)}
	}
	if length < 16777216 {
		return []byte{0x83, byte(length >> 16), byte(length >> 8), byte(length)}
	}
	return []byte{0x84, byte(length >> 24), byte(length >> 16), byte(length >> 8), byte(length)}
}

func encodeSequence(data []byte) []byte {
	buf := &bytes.Buffer{}
	buf.WriteByte(0x30) // SEQUENCE tag
	buf.Write(encodeLength(len(data)))
	buf.Write(data)
	return buf.Bytes()
}

func encodeContextTag(tag int, data []byte) []byte {
	buf := &bytes.Buffer{}
	buf.WriteByte(0xA0 | byte(tag)) // Context-specific constructed tag
	buf.Write(encodeLength(len(data)))
	buf.Write(data)
	return buf.Bytes()
}

func encodeOctetString(data []byte) []byte {
	buf := &bytes.Buffer{}
	buf.WriteByte(0x04) // OCTET STRING tag
	buf.Write(encodeLength(len(data)))
	buf.Write(data)
	return buf.Bytes()
}

func encodeInteger(val int) []byte {
	v := int64(val)
	var tmp [8]byte
	for i := 7; i >= 0; i-- {
		tmp[i] = byte(v)
		v >>= 8
	}
	start := 0
	for start < 7 {
		if tmp[start] == 0x00 && tmp[start+1]&0x80 == 0 {
			start++
			continue
		}
		if tmp[start] == 0xFF && tmp[start+1]&0x80 != 0 {
			start++
			continue
		}
		break
	}
	content := tmp[start:]
	out := make([]byte, 2+len(content))
	out[0] = 0x02 // INTEGER tag
	out[1] = byte(len(content))
	copy(out[2:], content)
	return out
}

// DER parsing helpers

func parseTagExact(data []byte) (byte, []byte, int, error) {
	if len(data) < 2 {
		return 0, nil, 0, fmt.Errorf("DER: truncated TLV header: %w", io.ErrUnexpectedEOF)
	}
	tag := data[0]
	lenByte := data[1]
	offset := 2
	var length uint64

	if lenByte < 128 {
		length = uint64(lenByte)
	} else {
		numBytes := int(lenByte & 0x7F)
		if numBytes == 0 || numBytes > 4 {
			return 0, nil, 0, errors.New("DER: invalid length-of-length")
		}
		if offset+numBytes > len(data) {
			return 0, nil, 0, fmt.Errorf("DER: truncated TLV length: %w", io.ErrUnexpectedEOF)
		}
		if data[offset] == 0 {
			return 0, nil, 0, errors.New("DER: non-canonical length")
		}
		for i := 0; i < numBytes; i++ {
			length = (length << 8) | uint64(data[offset])
			offset++
		}
		if length < 128 {
			return 0, nil, 0, errors.New("DER: non-canonical length")
		}
	}

	rem := uint64(len(data) - offset)
	if length > rem {
		return 0, nil, 0, fmt.Errorf("DER: truncated TLV value: %w", io.ErrUnexpectedEOF)
	}
	end := offset + int(length)
	return tag, data[offset:end], end, nil
}

func parseTag(data []byte) (byte, []byte, error) {
	tag, val, _, err := parseTagExact(data)
	return tag, val, err
}

func tagLen(data []byte) int {
	_, _, step, err := parseTagExact(data)
	if err != nil {
		return len(data)
	}
	return step
}

func validateCanonicalDERInteger(value []byte) error {
	if len(value) > 1 {
		if value[0] == 0x00 && value[1]&0x80 == 0 {
			return errors.New("DER: non-canonical INTEGER")
		}
		if value[0] == 0xFF && value[1]&0x80 != 0 {
			return errors.New("DER: non-canonical INTEGER")
		}
	}
	return nil
}

func parseIntegerStrict(data []byte) (int, error) {
	tag, value, step, err := parseTagExact(data)
	if err != nil {
		return 0, err
	}
	if step != len(data) || tag != 0x02 || len(value) == 0 || len(value) > 4 {
		return 0, errors.New("DER: invalid INTEGER")
	}
	if err := validateCanonicalDERInteger(value); err != nil {
		return 0, err
	}
	if value[0]&0x80 != 0 {
		return 0, errors.New("DER: negative INTEGER")
	}
	result := 0
	for _, b := range value {
		result = (result << 8) | int(b)
	}
	return result, nil
}

func parseUint32Strict(data []byte) (uint32, error) {
	tag, value, step, err := parseTagExact(data)
	if err != nil {
		return 0, err
	}
	if step != len(data) || tag != 0x02 || len(value) == 0 || len(value) > 5 {
		return 0, errors.New("DER: invalid INTEGER")
	}
	if err := validateCanonicalDERInteger(value); err != nil {
		return 0, err
	}
	if value[0]&0x80 != 0 {
		return 0, errors.New("DER: negative INTEGER")
	}
	if len(value) == 5 && value[0] != 0 {
		return 0, errors.New("DER: INTEGER overflows uint32")
	}
	var result uint64
	for _, b := range value {
		result = (result << 8) | uint64(b)
	}
	return uint32(result), nil // #nosec G115 -- checked <= 4 non-zero bytes above
}

// parseNTStatusStrict parses a CredSSP errorCode (NTSTATUS / LONG) from DER.
// Per [MS-CSSP] 2.2.1, servers may encode negative NTSTATUS values (high bit
// set) either as canonical 1..4-byte signed DER INTEGERs or as canonical
// 5-byte unsigned DER INTEGERs with a leading 0x00 byte.
func parseNTStatusStrict(data []byte) (uint32, error) {
	tag, value, step, err := parseTagExact(data)
	if err != nil {
		return 0, err
	}
	if step != len(data) || tag != 0x02 || len(value) == 0 || len(value) > 5 {
		return 0, errors.New("DER: invalid INTEGER")
	}
	if err := validateCanonicalDERInteger(value); err != nil {
		return 0, err
	}
	if len(value) <= 4 {
		var signed int32
		if value[0]&0x80 != 0 {
			signed = -1
		}
		for _, b := range value {
			signed = (signed << 8) | int32(b)
		}
		return uint32(signed), nil // #nosec G115 -- intentional NTSTATUS two's complement bit-cast
	}
	if value[0] != 0x00 || value[1]&0x80 == 0 {
		return 0, errors.New("DER: INTEGER overflows NTSTATUS")
	}
	return uint32(value[1])<<24 | uint32(value[2])<<16 | uint32(value[3])<<8 | uint32(value[4]), nil
}

func parseOctetStringStrict(data []byte) ([]byte, error) {
	tag, value, step, err := parseTagExact(data)
	if err != nil {
		return nil, err
	}
	if step != len(data) || tag != 0x04 {
		return nil, errors.New("DER: expected OCTET STRING")
	}
	return value, nil
}

func parseNegoTokensStrict(data []byte) ([]NegoToken, error) {
	tag, content, step, err := parseTagExact(data)
	if err != nil {
		return nil, err
	}
	if step != len(data) || tag != 0x30 {
		return nil, errors.New("DER: NegoData is not a SEQUENCE")
	}
	var tokens []NegoToken
	offset := 0
	for offset < len(content) {
		itemTag, item, itemStep, err := parseTagExact(content[offset:])
		if err != nil {
			return nil, err
		}
		if itemTag != 0x30 {
			return nil, errors.New("DER: NegoDataItem is not a SEQUENCE")
		}
		tokTag, tokenData, tokStep, err := parseTagExact(item)
		if err != nil {
			return nil, err
		}
		if tokStep != len(item) || tokTag != 0xA0 {
			return nil, errors.New("DER: NegoDataItem missing [0] negoToken")
		}
		octetStr, err := parseOctetStringStrict(tokenData)
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, NegoToken{Data: octetStr})
		offset += itemStep
	}
	return tokens, nil
}

func parseInteger(data []byte) int {
	v, err := parseIntegerStrict(data)
	if err != nil {
		return 0
	}
	return v
}

func parseNegoTokens(data []byte) []NegoToken {
	tokens, err := parseNegoTokensStrict(data)
	if err != nil {
		return nil
	}
	return tokens
}
