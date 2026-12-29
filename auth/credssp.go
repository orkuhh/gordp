// Package auth implements authentication for RDP NLA (NTLMv2 + CredSSP).
package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"slices"
)

// TSRequest represents a decoded CredSSP TSRequest message.
type TSRequest struct {
	Version     int
	NegoTokens  []NegoToken
	AuthInfo    []byte
	PubKeyAuth  []byte
	ClientNonce []byte // Optional client nonce (version 5+); reserved for callers tracking direction separately.
	ErrorCode   uint32 // Error code returned by the server (version 3+).
	ServerNonce []byte // Context tag [5]; carries serverNonce in server challenges and clientNonce in client requests.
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
// For versions 2-4, it returns a clone of pubKey so callers cannot alias the input slice.
// For version 5+, it returns SHA256(magic || nonce || pubKey).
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
	// Version 2-4: Direct public key (cloned to avoid aliasing caller's slice).
	return slices.Clone(pubKey)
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

// NegoToken wraps an NTLM message inside a CredSSP TSRequest.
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

// EncodeTSRequestWithVersion encodes a TSRequest with explicit version control.
func EncodeTSRequestWithVersion(version int, ntlmMessages [][]byte, authInfo []byte, pubKeyAuth []byte, clientNonce []byte) []byte {
	// Compute exact DER sizes up front so the whole TSRequest is encoded
	// directly into one right-sized buffer without nested copies.
	innerLen := contextIntegerLen(version)

	var negoDataContentLen, negoDataSeqLen int
	if len(ntlmMessages) > 0 {
		for _, msg := range ntlmMessages {
			octetLen := 1 + derLengthSize(len(msg)) + len(msg)
			ctxLen := 1 + derLengthSize(octetLen) + octetLen
			negoDataContentLen += 1 + derLengthSize(ctxLen) + ctxLen
		}
		negoDataSeqLen = 1 + derLengthSize(negoDataContentLen) + negoDataContentLen
		innerLen += 1 + derLengthSize(negoDataSeqLen) + negoDataSeqLen
	}
	if len(authInfo) > 0 {
		innerLen += contextOctetStringLen(len(authInfo))
	}
	if len(pubKeyAuth) > 0 {
		innerLen += contextOctetStringLen(len(pubKeyAuth))
	}
	if len(clientNonce) > 0 {
		innerLen += contextOctetStringLen(len(clientNonce))
	}

	out := make([]byte, 0, 1+derLengthSize(innerLen)+innerLen)
	out = append(out, 0x30) // SEQUENCE
	out = appendDERLength(out, innerLen)

	// [0] version INTEGER
	out = appendContextInteger(out, 0, version)

	// [1] negoTokens NegoData OPTIONAL
	if len(ntlmMessages) > 0 {
		out = append(out, 0xA1)
		out = appendDERLength(out, negoDataSeqLen)
		out = append(out, 0x30) // NegoData ::= SEQUENCE OF NegoDataItem
		out = appendDERLength(out, negoDataContentLen)
		for _, msg := range ntlmMessages {
			// NegoDataItem ::= SEQUENCE { negoToken [0] OCTET STRING }
			octetLen := 1 + derLengthSize(len(msg)) + len(msg)
			ctxLen := 1 + derLengthSize(octetLen) + octetLen
			out = append(out, 0x30)
			out = appendDERLength(out, ctxLen)
			out = appendContextOctetString(out, 0, msg)
		}
	}

	// [2] authInfo OCTET STRING OPTIONAL
	if len(authInfo) > 0 {
		out = appendContextOctetString(out, 2, authInfo)
	}

	// [3] pubKeyAuth OCTET STRING OPTIONAL
	if len(pubKeyAuth) > 0 {
		out = appendContextOctetString(out, 3, pubKeyAuth)
	}

	// [5] clientNonce OCTET STRING OPTIONAL (version 5+)
	if len(clientNonce) > 0 {
		out = appendContextOctetString(out, 5, clientNonce)
	}

	return out
}

// DecodeTSRequest decodes a TSRequest from DER bytes, failing closed on malformed DER.
// Any context tag [5] nonce is populated in ServerNonce; callers tracking client and
// server nonces separately may copy it into ClientNonce when decoding a client request.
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

// EncodeCredentials encodes TSCredentials with password authentication.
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
	passCredsContentLen := contextOctetStringLen(len(domain)) +
		contextOctetStringLen(len(username)) +
		contextOctetStringLen(len(password))
	passCredsSeqLen := 1 + derLengthSize(passCredsContentLen) + passCredsContentLen
	credsContentLen := contextIntegerLen(1) + contextOctetStringLen(passCredsSeqLen)

	out := make([]byte, 0, 1+derLengthSize(credsContentLen)+credsContentLen)
	out = append(out, 0x30) // TSCredentials SEQUENCE
	out = appendDERLength(out, credsContentLen)

	// credType [0] INTEGER 1 (password)
	out = appendContextInteger(out, 0, 1)

	// credentials [1] OCTET STRING wrapping TSPasswordCreds SEQUENCE.
	out = append(out, 0xA1)
	octetLen := 1 + derLengthSize(passCredsSeqLen) + passCredsSeqLen
	out = appendDERLength(out, octetLen)
	out = append(out, 0x04)
	out = appendDERLength(out, passCredsSeqLen)
	out = append(out, 0x30) // TSPasswordCreds SEQUENCE
	out = appendDERLength(out, passCredsContentLen)
	out = appendContextOctetString(out, 0, domain)
	out = appendContextOctetString(out, 1, username)
	out = appendContextOctetString(out, 2, password)
	return out
}

// ASN.1 DER encoding helpers.

func derLengthSize(length int) int {
	switch {
	case length < 128:
		return 1
	case length < 256:
		return 2
	case length < 65536:
		return 3
	case length < 16777216:
		return 4
	default:
		return 5
	}
}

func appendDERLength(dst []byte, length int) []byte {
	switch {
	case length < 128:
		return append(dst, byte(length))
	case length < 256:
		return append(dst, 0x81, byte(length))
	case length < 65536:
		return append(dst, 0x82, byte(length>>8), byte(length))
	case length < 16777216:
		return append(dst, 0x83, byte(length>>16), byte(length>>8), byte(length))
	default:
		return append(dst, 0x84, byte(length>>24), byte(length>>16), byte(length>>8), byte(length))
	}
}

func minimalIntegerBytes(val int) (tmp [8]byte, start int) {
	v := int64(val)
	for i := 7; i >= 0; i-- {
		tmp[i] = byte(v)
		v >>= 8
	}
	for start < 7 {
		if (tmp[start] == 0x00 && tmp[start+1]&0x80 == 0) ||
			(tmp[start] == 0xFF && tmp[start+1]&0x80 != 0) {
			start++
			continue
		}
		break
	}
	return tmp, start
}

func derIntegerLen(val int) int {
	_, start := minimalIntegerBytes(val)
	return 8 - start
}

func appendDERInteger(dst []byte, val int) []byte {
	tmp, start := minimalIntegerBytes(val)
	content := tmp[start:]
	dst = append(dst, 0x02, byte(len(content))) // INTEGER tag
	return append(dst, content...)
}

func contextIntegerLen(val int) int {
	intLen := 2 + derIntegerLen(val)
	return 1 + derLengthSize(intLen) + intLen
}

func appendContextInteger(dst []byte, tag int, val int) []byte {
	intLen := 2 + derIntegerLen(val)
	dst = append(dst, 0xA0|byte(tag))
	dst = appendDERLength(dst, intLen)
	return appendDERInteger(dst, val)
}

func contextOctetStringLen(dataLen int) int {
	octetLen := 1 + derLengthSize(dataLen) + dataLen
	return 1 + derLengthSize(octetLen) + octetLen
}

func appendContextOctetString(dst []byte, tag int, data []byte) []byte {
	octetLen := 1 + derLengthSize(len(data)) + len(data)
	dst = append(dst, 0xA0|byte(tag))
	dst = appendDERLength(dst, octetLen)
	dst = append(dst, 0x04) // OCTET STRING tag
	dst = appendDERLength(dst, len(data))
	return append(dst, data...)
}

func encodeLength(length int) []byte {
	return appendDERLength(nil, length)
}

func encodeSequence(data []byte) []byte {
	out := make([]byte, 0, 1+derLengthSize(len(data))+len(data))
	out = append(out, 0x30) // SEQUENCE tag
	out = appendDERLength(out, len(data))
	return append(out, data...)
}

func encodeContextTag(tag int, data []byte) []byte {
	out := make([]byte, 0, 1+derLengthSize(len(data))+len(data))
	out = append(out, 0xA0|byte(tag)) // Context-specific constructed tag
	out = appendDERLength(out, len(data))
	return append(out, data...)
}

func encodeOctetString(data []byte) []byte {
	out := make([]byte, 0, 1+derLengthSize(len(data))+len(data))
	out = append(out, 0x04) // OCTET STRING tag
	out = appendDERLength(out, len(data))
	return append(out, data...)
}

func encodeInteger(val int) []byte {
	return appendDERInteger(nil, val)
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
