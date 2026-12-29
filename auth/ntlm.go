package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5" // #nosec G501 -- MD5 is required by NTLMv2 authentication protocol
	"crypto/rand"
	"crypto/rc4" // #nosec G503 -- RC4 is required by NTLMv2 authentication protocol
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
)

// NegotiateFlag represents an NTLM negotiate flag bit (MS-NLMP 2.2.2.5).
type NegotiateFlag uint32

// NTLM negotiate flags using idiomatic MixedCaps names.
const (
	FlagNegotiate56                      NegotiateFlag = 0x80000000
	FlagNegotiateKeyExch                 NegotiateFlag = 0x40000000
	FlagNegotiate128                     NegotiateFlag = 0x20000000
	FlagNegotiateVersion                 NegotiateFlag = 0x02000000
	FlagNegotiateTargetInfo              NegotiateFlag = 0x00800000
	FlagRequestNonNTSessionKey           NegotiateFlag = 0x00400000
	FlagNegotiateIdentify                NegotiateFlag = 0x00100000
	FlagNegotiateExtendedSessionSecurity NegotiateFlag = 0x00080000
	FlagTargetTypeServer                 NegotiateFlag = 0x00020000
	FlagTargetTypeDomain                 NegotiateFlag = 0x00010000
	FlagNegotiateAlwaysSign              NegotiateFlag = 0x00008000
	FlagNegotiateOEMWorkstationSupplied  NegotiateFlag = 0x00002000
	FlagNegotiateOEMDomainSupplied       NegotiateFlag = 0x00001000
	FlagNegotiateNTLM                    NegotiateFlag = 0x00000200
	FlagNegotiateLMKey                   NegotiateFlag = 0x00000080
	FlagNegotiateDatagram                NegotiateFlag = 0x00000040
	FlagNegotiateSeal                    NegotiateFlag = 0x00000020
	FlagNegotiateSign                    NegotiateFlag = 0x00000010
	FlagRequestTarget                    NegotiateFlag = 0x00000004
	FlagNegotiateOEM                     NegotiateFlag = 0x00000002
	FlagNegotiateUnicode                 NegotiateFlag = 0x00000001
)

// Deprecated: Use FlagNegotiate* constants of type NegotiateFlag instead.
const (
	NTLMSSP_NEGOTIATE_56                       = 0x80000000
	NTLMSSP_NEGOTIATE_KEY_EXCH                 = 0x40000000
	NTLMSSP_NEGOTIATE_128                      = 0x20000000
	NTLMSSP_NEGOTIATE_VERSION                  = 0x02000000
	NTLMSSP_NEGOTIATE_TARGET_INFO              = 0x00800000
	NTLMSSP_REQUEST_NON_NT_SESSION_KEY         = 0x00400000
	NTLMSSP_NEGOTIATE_IDENTIFY                 = 0x00100000
	NTLMSSP_NEGOTIATE_EXTENDED_SESSIONSECURITY = 0x00080000
	NTLMSSP_TARGET_TYPE_SERVER                 = 0x00020000
	NTLMSSP_TARGET_TYPE_DOMAIN                 = 0x00010000
	NTLMSSP_NEGOTIATE_ALWAYS_SIGN              = 0x00008000
	NTLMSSP_NEGOTIATE_OEM_WORKSTATION_SUPPLIED = 0x00002000
	NTLMSSP_NEGOTIATE_OEM_DOMAIN_SUPPLIED      = 0x00001000
	NTLMSSP_NEGOTIATE_NTLM                     = 0x00000200
	NTLMSSP_NEGOTIATE_LM_KEY                   = 0x00000080
	NTLMSSP_NEGOTIATE_DATAGRAM                 = 0x00000040
	NTLMSSP_NEGOTIATE_SEAL                     = 0x00000020
	NTLMSSP_NEGOTIATE_SIGN                     = 0x00000010
	NTLMSSP_REQUEST_TARGET                     = 0x00000004
	NTLM_NEGOTIATE_OEM                         = 0x00000002
	NTLMSSP_NEGOTIATE_UNICODE                  = 0x00000001
)

// AVPairID identifies an NTLM AV_PAIR attribute in TargetInfo (MS-NLMP 2.2.2.1).
type AVPairID uint16

// NTLM AV_PAIR attribute IDs using idiomatic MixedCaps names.
const (
	AVPairEOL             AVPairID = 0x0000
	AVPairNbComputerName  AVPairID = 0x0001
	AVPairNbDomainName    AVPairID = 0x0002
	AVPairDnsComputerName AVPairID = 0x0003
	AVPairDnsDomainName   AVPairID = 0x0004
	AVPairDnsTreeName     AVPairID = 0x0005
	AVPairFlags           AVPairID = 0x0006
	AVPairTimestamp       AVPairID = 0x0007
	AVPairChannelBindings AVPairID = 0x000A
)

// Deprecated: Use AVPair* constants of type AVPairID instead.
const (
	MsvAvEOL             = 0x0000
	MsvAvNbComputerName  = 0x0001
	MsvAvNbDomainName    = 0x0002
	MsvAvDnsComputerName = 0x0003
	MsvAvDnsDomainName   = 0x0004
	MsvAvDnsTreeName     = 0x0005
	MsvAvFlags           = 0x0006
	MsvAvTimestamp       = 0x0007
)

const (
	avFlagMICProvided uint32 = 0x00000002

	clientSignKeyMagic = "session key to client-to-server signing key magic constant\x00"
	serverSignKeyMagic = "session key to server-to-client signing key magic constant\x00"
	clientSealKeyMagic = "session key to client-to-server sealing key magic constant\x00"
	serverSealKeyMagic = "session key to server-to-client sealing key magic constant\x00"
)

var ntlmSignature = []byte{'N', 'T', 'L', 'M', 'S', 'S', 'P', 0x00}

// ComputeTLSServerEndPointCBT computes the 16-byte NTLM MsvAvChannelBindings
// token (MS-NLMP 3.1.5.1.2) from a DER-encoded TLS server certificate using
// the RFC 5929 section 4.1 tls-server-end-point channel binding type.
func ComputeTLSServerEndPointCBT(certDER []byte) ([]byte, error) {
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, fmt.Errorf("ntlm: parse server certificate: %w", err)
	}

	var certHash []byte
	switch cert.SignatureAlgorithm {
	case x509.MD2WithRSA, x509.MD5WithRSA, x509.SHA1WithRSA,
		x509.DSAWithSHA1, x509.ECDSAWithSHA1,
		x509.SHA256WithRSA, x509.DSAWithSHA256, x509.ECDSAWithSHA256, x509.SHA256WithRSAPSS:
		// Per RFC 5929 section 4.1, MD2/MD5/SHA-1 and SHA-256 use SHA-256.
		sum := sha256.Sum256(certDER)
		certHash = sum[:]
	case x509.SHA384WithRSA, x509.ECDSAWithSHA384, x509.SHA384WithRSAPSS:
		sum := sha512.Sum384(certDER)
		certHash = sum[:]
	case x509.SHA512WithRSA, x509.ECDSAWithSHA512, x509.SHA512WithRSAPSS:
		sum := sha512.Sum512(certDER)
		certHash = sum[:]
	default:
		return nil, fmt.Errorf("ntlm: unsupported certificate signature algorithm %s for tls-server-end-point", cert.SignatureAlgorithm)
	}

	const prefix = "tls-server-end-point:"
	appDataLen := len(prefix) + len(certHash)
	// gss_channel_bindings_struct (RFC 4121 section 4.1.1.2) with empty
	// initiator and acceptor addresses: five little-endian uint32 fields
	// followed by application_data.
	var header [20]byte
	binary.LittleEndian.PutUint32(header[16:20], uint32(appDataLen)) // #nosec G115 -- prefix + digest <= 85 bytes

	h := md5.New() // #nosec G401 -- MD5 is required by MS-NLMP MsvAvChannelBindings
	h.Write(header[:])
	_, _ = io.WriteString(h, prefix)
	h.Write(certHash)
	return h.Sum(nil), nil
}

// NTLMv2 handles NTLMv2 authentication.
type NTLMv2 struct {
	domain          string
	user            string
	password        string
	workstation     string
	channelBindings []byte
	respKeyNT       []byte
	respKeyLM       []byte
	enableUnicode   bool
	negotiateMsg    []byte
	challengeMsg    *ChallengeMessage
	authMsg         []byte
}

// NewNTLMv2 creates a new NTLMv2 authentication context.
func NewNTLMv2(domain, user, password string) *NTLMv2 {
	n := &NTLMv2{
		domain:   domain,
		user:     user,
		password: password,
	}
	// LMOWFv2 is identical to NTOWFv2 (MS-NLMP 3.3.2); derive once and
	// keep independent slices so neither key aliases the other.
	key := ntowfv2(password, user, domain)
	n.respKeyNT = key
	n.respKeyLM = slices.Clone(key)
	return n
}

// SetChannelBindings configures the 16-byte MsvAvChannelBindings digest
// included in the Authenticate message for Extended Protection for
// Authentication (EPA). Passing a nil or empty slice clears any configured
// channel bindings; slices of length other than 16 are ignored.
func (n *NTLMv2) SetChannelBindings(cbt []byte) {
	if len(cbt) == 16 {
		n.channelBindings = slices.Clone(cbt)
		return
	}
	if len(cbt) == 0 {
		n.channelBindings = nil
	}
}

// SetWorkstation sets the client workstation name included in the NTLM
// Authenticate message.
func (n *NTLMv2) SetWorkstation(name string) {
	n.workstation = name
}

// NegotiateMessage returns the NTLM Type 1 (Negotiate) message.
func (n *NTLMv2) NegotiateMessage() []byte {
	flags := uint32(
		FlagNegotiateKeyExch |
			FlagNegotiate128 |
			FlagNegotiateExtendedSessionSecurity |
			FlagNegotiateAlwaysSign |
			FlagNegotiateNTLM |
			FlagNegotiateSeal |
			FlagNegotiateSign |
			FlagRequestTarget |
			FlagNegotiateUnicode |
			FlagNegotiateVersion)

	msg := make([]byte, 0, 40)
	msg = append(msg, ntlmSignature...)
	msg = binary.LittleEndian.AppendUint32(msg, 1) // MessageType
	msg = binary.LittleEndian.AppendUint32(msg, flags)
	// DomainNameFields (8 bytes - all zeros)
	// WorkstationFields (8 bytes - all zeros)
	msg = append(msg, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	// Version (8 bytes)
	msg = append(msg, 0x06, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0F) // Windows Vista, NTLMSSP_REVISION_W2K3

	n.negotiateMsg = msg
	return n.negotiateMsg
}

// GetNegotiateMessage returns the NTLM Type 1 (Negotiate) message.
//
// Deprecated: Use NegotiateMessage instead.
func (n *NTLMv2) GetNegotiateMessage() []byte {
	return n.NegotiateMessage()
}

// ChallengeMessage represents an NTLM Type 2 (Challenge) message.
type ChallengeMessage struct {
	NegotiateFlags  uint32
	ServerChallenge [8]byte
	TargetInfo      []byte
	Timestamp       []byte
	RawData         []byte // Original raw data for MIC computation
}

// ParseChallengeMessage parses an NTLM Type 2 (Challenge) message.
func ParseChallengeMessage(data []byte) (*ChallengeMessage, error) {
	if len(data) < 56 {
		return nil, fmt.Errorf("ntlm: challenge message truncated (%d bytes): %w", len(data), io.ErrUnexpectedEOF)
	}
	if !bytes.Equal(data[0:8], ntlmSignature) {
		return nil, errors.New("ntlm: invalid challenge signature")
	}
	if msgType := binary.LittleEndian.Uint32(data[8:12]); msgType != 2 {
		return nil, fmt.Errorf("ntlm: unexpected message type %d, want 2", msgType)
	}

	// Store raw data for MIC computation.
	rawData := slices.Clone(data)

	// Skip signature (8) + messageType (4) + TargetNameFields (8).
	offset := 20

	// NegotiateFlags
	flags := binary.LittleEndian.Uint32(rawData[offset:])
	offset += 4

	// ServerChallenge
	var challenge [8]byte
	copy(challenge[:], rawData[offset:offset+8])
	offset += 8

	// Reserved (8 bytes)
	offset += 8

	// TargetInfoFields
	targetInfoLen := binary.LittleEndian.Uint16(rawData[offset:])
	offset += 2
	offset += 2 // MaxLen
	targetInfoOffset := binary.LittleEndian.Uint32(rawData[offset:])

	msg := &ChallengeMessage{
		NegotiateFlags:  flags,
		ServerChallenge: challenge,
		RawData:         rawData,
	}

	// Extract target info from rawData so caller mutations to data cannot alias it.
	if targetInfoLen > 0 {
		tiEnd := uint64(targetInfoOffset) + uint64(targetInfoLen)
		if tiEnd <= uint64(len(rawData)) {
			msg.TargetInfo = rawData[uint64(targetInfoOffset):tiEnd]
			msg.Timestamp = extractTimestamp(msg.TargetInfo)
		}
	}

	return msg, nil
}

func extractTimestamp(targetInfo []byte) []byte {
	offset := 0
	for offset+4 <= len(targetInfo) {
		avID := AVPairID(binary.LittleEndian.Uint16(targetInfo[offset:]))
		avLen := binary.LittleEndian.Uint16(targetInfo[offset+2:])
		offset += 4

		if avID == AVPairEOL {
			break
		}
		if offset+int(avLen) > len(targetInfo) {
			break
		}
		if avID == AVPairTimestamp && avLen == 8 {
			return targetInfo[offset : offset+8]
		}
		offset += int(avLen)
	}
	return nil
}

// modifyTargetInfoForMIC modifies TargetInfo to include MsvAvFlags with the
// MIC_PROVIDED flag (0x02) per MS-NLMP 3.1.5.1.2.
func modifyTargetInfoForMIC(targetInfo []byte) []byte {
	return modifyTargetInfo(targetInfo, true, nil)
}

func modifyTargetInfo(targetInfo []byte, setMIC bool, channelBindings []byte) []byte {
	hasCBT := len(channelBindings) == 16
	if !setMIC && !hasCBT {
		return targetInfo
	}

	if len(targetInfo) == 0 {
		if !hasCBT {
			return targetInfo
		}
		size := 4 // MsvAvEOL
		if setMIC {
			size += 8
		}
		if hasCBT {
			size += 20
		}
		out := make([]byte, 0, size)
		if setMIC {
			out = appendAVPairFlags(out, avFlagMICProvided)
		}
		if hasCBT {
			out = appendAVPairChannelBindings(out, channelBindings)
		}
		return appendAVPairEOL(out)
	}

	// Find MsvAvFlags, MsvAvChannelBindings, and MsvAvEOL positions.
	flagsOffset := -1
	cbOffset := -1
	eolOffset := -1
	offset := 0

	for offset+4 <= len(targetInfo) {
		avID := AVPairID(binary.LittleEndian.Uint16(targetInfo[offset:]))
		avLen := binary.LittleEndian.Uint16(targetInfo[offset+2:])
		if offset+4+int(avLen) > len(targetInfo) {
			break
		}

		switch {
		case avID == AVPairFlags && avLen >= 4:
			flagsOffset = offset
		case avID == AVPairChannelBindings && avLen == 16:
			cbOffset = offset
		case avID == AVPairEOL:
			eolOffset = offset
		}
		if avID == AVPairEOL {
			break
		}
		offset += 4 + int(avLen)
	}

	if eolOffset < 0 {
		extra := 4 // MsvAvEOL
		if setMIC && flagsOffset < 0 {
			extra += 8
		}
		if hasCBT && cbOffset < 0 {
			extra += 20
		}
		out := make([]byte, 0, offset+extra)
		out = append(out, targetInfo[:offset]...)
		if setMIC && flagsOffset >= 0 {
			existing := binary.LittleEndian.Uint32(out[flagsOffset+4:])
			binary.LittleEndian.PutUint32(out[flagsOffset+4:], existing|avFlagMICProvided)
		}
		if hasCBT && cbOffset >= 0 {
			copy(out[cbOffset+4:cbOffset+20], channelBindings)
		}
		if setMIC && flagsOffset < 0 {
			out = appendAVPairFlags(out, avFlagMICProvided)
		}
		if hasCBT && cbOffset < 0 {
			out = appendAVPairChannelBindings(out, channelBindings)
		}
		return appendAVPairEOL(out)
	}

	extra := 0
	if setMIC && flagsOffset < 0 {
		extra += 8
	}
	if hasCBT && cbOffset < 0 {
		extra += 20
	}
	out := make([]byte, 0, len(targetInfo)+extra)
	out = append(out, targetInfo[:eolOffset]...)
	if setMIC && flagsOffset >= 0 {
		existing := binary.LittleEndian.Uint32(out[flagsOffset+4:])
		binary.LittleEndian.PutUint32(out[flagsOffset+4:], existing|avFlagMICProvided)
	}
	if hasCBT && cbOffset >= 0 {
		copy(out[cbOffset+4:cbOffset+20], channelBindings)
	}
	if setMIC && flagsOffset < 0 {
		out = appendAVPairFlags(out, avFlagMICProvided)
	}
	if hasCBT && cbOffset < 0 {
		out = appendAVPairChannelBindings(out, channelBindings)
	}
	out = append(out, targetInfo[eolOffset:]...)
	return out
}

func appendAVPairFlags(dst []byte, flags uint32) []byte {
	var pair [8]byte
	binary.LittleEndian.PutUint16(pair[0:2], uint16(AVPairFlags))
	binary.LittleEndian.PutUint16(pair[2:4], 4)
	binary.LittleEndian.PutUint32(pair[4:8], flags)
	return append(dst, pair[:]...)
}

func appendAVPairChannelBindings(dst []byte, cbt []byte) []byte {
	var hdr [4]byte
	binary.LittleEndian.PutUint16(hdr[0:2], uint16(AVPairChannelBindings))
	binary.LittleEndian.PutUint16(hdr[2:4], 16)
	dst = append(dst, hdr[:]...)
	return append(dst, cbt...)
}

func appendAVPairEOL(dst []byte) []byte {
	return append(dst, 0x00, 0x00, 0x00, 0x00)
}

func writeAVPairFlags(buf *bytes.Buffer, flags uint32) {
	var pair [8]byte
	binary.LittleEndian.PutUint16(pair[0:2], uint16(AVPairFlags))
	binary.LittleEndian.PutUint16(pair[2:4], 4)
	binary.LittleEndian.PutUint32(pair[4:8], flags)
	buf.Write(pair[:])
}

func writeAVPairChannelBindings(buf *bytes.Buffer, cbt []byte) {
	var hdr [4]byte
	binary.LittleEndian.PutUint16(hdr[0:2], uint16(AVPairChannelBindings))
	binary.LittleEndian.PutUint16(hdr[2:4], 16)
	buf.Write(hdr[:])
	buf.Write(cbt)
}

func writeAVPairEOL(buf *bytes.Buffer) {
	buf.Write([]byte{0x00, 0x00, 0x00, 0x00})
}

// Security handles NTLM message sealing and unsealing.
type Security struct {
	encryptRC4 *rc4.Cipher
	decryptRC4 *rc4.Cipher
	signingKey []byte
	verifyKey  []byte
	seqNum     uint32
	recvSeqNum uint32
	recvFailed bool
}

// AuthenticateMessage processes an NTLM Type 2 (Challenge) message and returns
// the Type 3 (Authenticate) message and the derived message security context.
func (n *NTLMv2) AuthenticateMessage(challengeData []byte) ([]byte, *Security, error) {
	challenge, err := ParseChallengeMessage(challengeData)
	if err != nil {
		return nil, nil, err
	}
	n.challengeMsg = challenge

	n.enableUnicode = challenge.NegotiateFlags&uint32(FlagNegotiateUnicode) != 0

	// Use server timestamp when present, otherwise generate current FILETIME.
	var timestamp []byte
	if challenge.Timestamp != nil {
		timestamp = challenge.Timestamp
	} else {
		timestamp = makeTimestamp()
	}
	computeMIC := challenge.Timestamp != nil || len(n.channelBindings) == 16

	// Generate client challenge.
	clientChallenge := make([]byte, 8)
	if _, err := rand.Read(clientChallenge); err != nil {
		return nil, nil, fmt.Errorf("ntlm: generate client challenge: %w", err)
	}

	// Modify TargetInfo with MIC_PROVIDED and optional MsvAvChannelBindings.
	targetInfo := modifyTargetInfo(challenge.TargetInfo, computeMIC, n.channelBindings)

	// Compute responses.
	ntChallengeResponse, lmChallengeResponse, sessionBaseKey := n.computeResponseV2(
		challenge.ServerChallenge[:], clientChallenge, timestamp, targetInfo)

	// Key exchange.
	exportedSessionKey := make([]byte, 16)
	if _, err := rand.Read(exportedSessionKey); err != nil {
		return nil, nil, fmt.Errorf("ntlm: generate session key: %w", err)
	}

	encryptedRandomSessionKey := make([]byte, 16)
	rc, err := rc4.NewCipher(sessionBaseKey) // #nosec G405 -- RC4 is required by NTLMv2 authentication protocol
	if err != nil {
		return nil, nil, fmt.Errorf("ntlm: init key exchange cipher: %w", err)
	}
	rc.XORKeyStream(encryptedRandomSessionKey, exportedSessionKey)

	// Build authenticate message.
	var domain, user []byte
	if n.enableUnicode {
		domain = unicodeEncode(n.domain)
		user = unicodeEncode(n.user)
	} else {
		domain = []byte(n.domain)
		user = []byte(n.user)
	}
	var workstation []byte
	if n.workstation != "" {
		if n.enableUnicode {
			workstation = unicodeEncode(n.workstation)
		} else {
			workstation = []byte(n.workstation)
		}
	}

	authMsg, err := n.buildAuthenticateMessage(
		challenge.NegotiateFlags,
		domain, user, workstation,
		lmChallengeResponse, ntChallengeResponse,
		encryptedRandomSessionKey)
	if err != nil {
		return nil, nil, err
	}

	// Compute MIC if needed (offset 72..88 in the 88-byte fixed header).
	if computeMIC {
		mic := n.computeMIC(exportedSessionKey, authMsg)
		copy(authMsg[72:88], mic)
	}

	n.authMsg = authMsg

	// Per MS-NLMP with Extended Session Security, signing and sealing keys are
	// derived as MD5(ExportedSessionKey || MagicConstant).
	clientSigningKey := deriveKey(exportedSessionKey, clientSignKeyMagic)
	serverSigningKey := deriveKey(exportedSessionKey, serverSignKeyMagic)
	clientSealingKey := deriveKey(exportedSessionKey, clientSealKeyMagic)
	serverSealingKey := deriveKey(exportedSessionKey, serverSealKeyMagic)

	encryptRC4, err := rc4.NewCipher(clientSealingKey) // #nosec G405 -- RC4 is required by NTLMv2 authentication protocol
	if err != nil {
		return nil, nil, fmt.Errorf("ntlm: init client seal cipher: %w", err)
	}
	decryptRC4, err := rc4.NewCipher(serverSealingKey) // #nosec G405 -- RC4 is required by NTLMv2 authentication protocol
	if err != nil {
		return nil, nil, fmt.Errorf("ntlm: init server seal cipher: %w", err)
	}

	return authMsg, &Security{
		encryptRC4: encryptRC4,
		decryptRC4: decryptRC4,
		signingKey: clientSigningKey,
		verifyKey:  serverSigningKey,
		seqNum:     0,
		recvSeqNum: 0,
	}, nil
}

// GetAuthenticateMessage processes challengeData and returns the Type 3 message
// and security context, or (nil, nil) on error.
//
// Deprecated: Use AuthenticateMessage instead.
func (n *NTLMv2) GetAuthenticateMessage(challengeData []byte) ([]byte, *Security) {
	msg, sec, err := n.AuthenticateMessage(challengeData)
	if err != nil {
		return nil, nil
	}
	return msg, sec
}

func (n *NTLMv2) computeResponseV2(serverChallenge, clientChallenge, timestamp, targetInfo []byte) ([]byte, []byte, []byte) {
	// Build temp in one pre-sized allocation.
	tempLen := 2 + 6 + len(timestamp) + len(clientChallenge) + 4 + len(targetInfo) + 4
	tempBytes := make([]byte, 0, tempLen)
	tempBytes = append(tempBytes, 0x01, 0x01)                         // RespType, HiRespType
	tempBytes = append(tempBytes, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00) // Reserved
	tempBytes = append(tempBytes, timestamp...)                       // TimeStamp
	tempBytes = append(tempBytes, clientChallenge...)                 // ClientChallenge
	tempBytes = append(tempBytes, 0x00, 0x00, 0x00, 0x00)             // Reserved
	tempBytes = append(tempBytes, targetInfo...)                      // AvPairs
	tempBytes = append(tempBytes, 0x00, 0x00, 0x00, 0x00)             // Reserved

	// NTProofStr = HMAC_MD5(ResponseKeyNT, ServerChallenge || temp)
	ntH := hmac.New(md5.New, n.respKeyNT)
	ntH.Write(serverChallenge)
	ntH.Write(tempBytes)
	ntProofStr := ntH.Sum(nil)

	// NtChallengeResponse = NTProofStr || temp
	ntChallengeResponse := make([]byte, 0, len(ntProofStr)+len(tempBytes))
	ntChallengeResponse = append(ntChallengeResponse, ntProofStr...)
	ntChallengeResponse = append(ntChallengeResponse, tempBytes...)

	// LmChallengeResponse = HMAC_MD5(ResponseKeyLM, ServerChallenge || ClientChallenge) || ClientChallenge
	lmH := hmac.New(md5.New, n.respKeyLM)
	lmH.Write(serverChallenge)
	lmH.Write(clientChallenge)
	lmProof := lmH.Sum(nil)
	lmChallengeResponse := make([]byte, 0, len(lmProof)+len(clientChallenge))
	lmChallengeResponse = append(lmChallengeResponse, lmProof...)
	lmChallengeResponse = append(lmChallengeResponse, clientChallenge...)

	// SessionBaseKey = HMAC_MD5(ResponseKeyNT, NTProofStr)
	sessionBaseKey := hmacMD5(n.respKeyNT, ntProofStr)

	return ntChallengeResponse, lmChallengeResponse, sessionBaseKey
}

func (n *NTLMv2) buildAuthenticateMessage(flags uint32, domain, user, workstation, lmResponse, ntResponse, encryptedKey []byte) ([]byte, error) {
	fields := [][]byte{lmResponse, ntResponse, domain, user, workstation, encryptedKey}
	for _, f := range fields {
		if len(f) > math.MaxUint16 {
			return nil, fmt.Errorf("ntlm: authenticate field length %d exceeds uint16 max", len(f))
		}
	}

	// Fixed header size including 8-byte Version and 16-byte MIC.
	const headerSize = 88
	const payloadOffset = uint32(headerSize)

	totalLen := headerSize
	for _, f := range fields {
		totalLen += len(f)
	}
	buf := make([]byte, 0, totalLen)
	buf = append(buf, ntlmSignature...)
	buf = binary.LittleEndian.AppendUint32(buf, 3) // MessageType

	le := binary.LittleEndian
	currentOffset := payloadOffset
	for _, f := range fields {
		fieldLen := uint16(len(f)) // #nosec G115 -- checked <= math.MaxUint16 above
		buf = le.AppendUint16(buf, fieldLen)
		buf = le.AppendUint16(buf, fieldLen)
		buf = le.AppendUint32(buf, currentOffset)
		currentOffset += uint32(fieldLen)
	}

	// NegotiateFlags
	buf = le.AppendUint32(buf, flags)

	// Version (8 bytes): per MS-NLMP 2.2.1.3, zeroed unless NEGOTIATE_VERSION is set.
	if flags&uint32(FlagNegotiateVersion) != 0 {
		buf = append(buf, 0x06, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0F)
	} else {
		var zeroVersion [8]byte
		buf = append(buf, zeroVersion[:]...)
	}

	// MIC (16 bytes - zeroed for now, filled in later if needed)
	var zeroMIC [16]byte
	buf = append(buf, zeroMIC[:]...)

	// Payload
	for _, f := range fields {
		buf = append(buf, f...)
	}

	return buf, nil
}

func (n *NTLMv2) computeMIC(exportedSessionKey, authMsg []byte) []byte {
	h := hmac.New(md5.New, exportedSessionKey)
	h.Write(n.negotiateMsg)
	h.Write(n.challengeMsg.RawData)
	if len(authMsg) >= 88 {
		var zeroMIC [16]byte
		h.Write(authMsg[:72])
		h.Write(zeroMIC[:])
		h.Write(authMsg[88:])
	} else {
		micZeroed := slices.Clone(authMsg)
		for i := 72; i < len(micZeroed); i++ {
			micZeroed[i] = 0
		}
		h.Write(micZeroed)
	}
	return h.Sum(nil)[:16]
}

// EncodedCredentials returns domain, user, and password encoded according to
// the negotiated Unicode or OEM mode for NTLM.
func (n *NTLMv2) EncodedCredentials() (domain, user, password []byte) {
	if n.enableUnicode {
		return unicodeEncode(n.domain), unicodeEncode(n.user), unicodeEncode(n.password)
	}
	return []byte(n.domain), []byte(n.user), []byte(n.password)
}

// GetEncodedCredentials returns domain, user, and password encoded for NTLM.
//
// Deprecated: Use EncodedCredentials instead.
func (n *NTLMv2) GetEncodedCredentials() ([]byte, []byte, []byte) {
	return n.EncodedCredentials()
}

// CredSSPCredentials returns domain, user, and password encoded as UTF-16LE for
// CredSSP TSCredentials (MS-CSSP requires UTF-16LE for TSPasswordCreds).
func (n *NTLMv2) CredSSPCredentials() (domain, user, password []byte) {
	return unicodeEncode(n.domain), unicodeEncode(n.user), unicodeEncode(n.password)
}

// GetCredSSPCredentials returns domain, user, and password as UTF-16LE for
// CredSSP TSCredentials.
//
// Deprecated: Use CredSSPCredentials instead.
func (n *NTLMv2) GetCredSSPCredentials() ([]byte, []byte, []byte) {
	return n.CredSSPCredentials()
}

// GssEncrypt encrypts data using NTLM seal.
// Per MS-NLMP, data is encrypted first, then the signature checksum over the
// original plaintext is computed and encrypted with the continuing RC4 stream.
func (s *Security) GssEncrypt(data []byte) []byte {
	// Step 1: Encrypt the data first.
	encrypted := make([]byte, len(data))
	s.encryptRC4.XORKeyStream(encrypted, data)

	// Step 2: Compute signature over sequence number and original plaintext.
	var seqBuf [4]byte
	binary.LittleEndian.PutUint32(seqBuf[:], s.seqNum)

	mac := hmac.New(md5.New, s.signingKey)
	mac.Write(seqBuf[:])
	mac.Write(data)
	sig := mac.Sum(nil)[:8]

	// Step 3: Encrypt the signature checksum (RC4 state continues from data encryption).
	checksum := make([]byte, 8)
	s.encryptRC4.XORKeyStream(checksum, sig)

	// Build GSS token: Version(4) + Checksum(8) + SeqNum(4) + EncryptedData.
	result := make([]byte, 16+len(encrypted))
	binary.LittleEndian.PutUint32(result[0:4], 0x00000001)
	copy(result[4:12], checksum)
	binary.LittleEndian.PutUint32(result[12:16], s.seqNum)
	copy(result[16:], encrypted)

	s.seqNum++
	return result
}

// Unseal decrypts and verifies a GSS-wrapped NTLM token of the form
// Version(4) + Checksum(8) + SeqNum(4) + EncryptedData. It returns a non-nil
// empty slice for valid empty plaintexts and an error on malformed, replayed,
// or tampered input. Once a checksum mismatch advances the RC4 keystream, the
// receive context is permanently poisoned and subsequent Unseal calls fail.
func (s *Security) Unseal(data []byte) ([]byte, error) {
	if s.recvFailed {
		return nil, errors.New("ntlm: receive security context desynchronized after prior checksum failure")
	}
	if len(data) < 16 {
		return nil, fmt.Errorf("ntlm: sealed message truncated (%d bytes): %w", len(data), io.ErrUnexpectedEOF)
	}

	version := binary.LittleEndian.Uint32(data[0:4])
	if version != 1 {
		return nil, fmt.Errorf("ntlm: unsupported GSS seal version %d", version)
	}
	receivedChecksum := data[4:12]
	receivedSeqNum := binary.LittleEndian.Uint32(data[12:16])
	if receivedSeqNum != s.recvSeqNum {
		return nil, fmt.Errorf("ntlm: unexpected sequence number %d, want %d", receivedSeqNum, s.recvSeqNum)
	}
	encrypted := data[16:]

	// Decrypt the data.
	decrypted := make([]byte, len(encrypted))
	s.decryptRC4.XORKeyStream(decrypted, encrypted)

	// Verify checksum over sequence number and decrypted plaintext.
	var seqBuf [4]byte
	binary.LittleEndian.PutUint32(seqBuf[:], receivedSeqNum)

	mac := hmac.New(md5.New, s.verifyKey)
	mac.Write(seqBuf[:])
	mac.Write(decrypted)
	expectedSig := mac.Sum(nil)[:8]

	// Encrypt the expected signature (RC4 state continues from data decryption).
	expectedChecksum := make([]byte, 8)
	s.decryptRC4.XORKeyStream(expectedChecksum, expectedSig)

	// Compare checksums in constant time to prevent timing attacks.
	if !hmac.Equal(receivedChecksum, expectedChecksum) {
		s.recvFailed = true
		return nil, errors.New("ntlm: invalid GSS checksum")
	}

	s.recvSeqNum++
	return decrypted, nil
}

// GssDecrypt decrypts data using NTLM unseal, returning nil on failure.
//
// Deprecated: Use Unseal instead to distinguish errors from empty plaintext.
func (s *Security) GssDecrypt(data []byte) []byte {
	decrypted, err := s.Unseal(data)
	if err != nil {
		return nil
	}
	return decrypted
}

// Helper functions.

func unicodeEncode(s string) []byte {
	result := make([]byte, 0, len(s)*2)
	for _, r := range s {
		if r <= 0xFFFF {
			result = append(result, byte(r), byte(r>>8))
			continue
		}
		r1, r2 := utf16.EncodeRune(r)
		result = append(result, byte(r1), byte(r1>>8), byte(r2), byte(r2>>8))
	}
	return result
}

func ntowfv2(password, user, domain string) []byte {
	// NTOWFv2 = HMAC_MD5(MD4(UNICODE(Password)), UNICODE(ConcatenationOf(Uppercase(User), Domain)))
	passHash := md4(unicodeEncode(password))
	concat := unicodeEncode(strings.ToUpper(user) + domain)
	return hmacMD5(passHash, concat)
}

func lmowfv2(password, user, domain string) []byte {
	// LMOWFv2 = NTOWFv2 (same computation).
	return ntowfv2(password, user, domain)
}

func deriveKey(sessionKey []byte, magic string) []byte {
	if len(sessionKey)+len(magic) <= 128 {
		var buf [128]byte
		n := copy(buf[:], sessionKey)
		n += copy(buf[n:], magic)
		sum := md5.Sum(buf[:n]) // #nosec G401 -- MD5 is required by NTLMv2 authentication protocol
		out := make([]byte, md5.Size)
		copy(out, sum[:])
		return out
	}
	h := md5.New() // #nosec G401 -- MD5 is required by NTLMv2 authentication protocol
	h.Write(sessionKey)
	_, _ = io.WriteString(h, magic)
	return h.Sum(nil)
}

func hmacMD5(key, data []byte) []byte {
	h := hmac.New(md5.New, key)
	h.Write(data)
	return h.Sum(nil)
}

func md5Hash(data []byte) []byte {
	h := md5.Sum(data) // #nosec G401 -- MD5 is required by NTLMv2 authentication protocol
	return h[:]
}

func makeTimestamp() []byte {
	// Windows FILETIME: 100-nanosecond intervals since January 1, 1601.
	const windowsEpochOffsetSec = int64(11644473600)
	now := time.Now()
	var ft uint64
	if sec := now.Unix() + windowsEpochOffsetSec; sec >= 0 {
		ft = uint64(sec)*10000000 + uint64(now.Nanosecond())/100 // #nosec G115 -- sec >= 0 and Nanosecond is in [0, 999999999]
	}
	buf := make([]byte, 8)
	binary.LittleEndian.PutUint64(buf, ft)
	return buf
}
