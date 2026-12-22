package rdp

import (
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/orkuhh/gordp/auth"
	"github.com/orkuhh/gordp/logging"
)

// maxNLAMessageSize is the maximum size for NLA/CredSSP messages (64KB)
const maxNLAMessageSize = 64 * 1024

// readNLAMessage reads one TSRequest, a DER SEQUENCE, by its length: it
// may span several TLS records, and the next may follow at once.
func readNLAMessage(r io.Reader, maxSize int) ([]byte, error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, err
	}
	if head[0] != 0x30 {
		return nil, fmt.Errorf("NLA: expected a TSRequest, got 0x%02X", head[0])
	}
	size := int(head[1])
	lenBytes := []byte(nil)
	if head[1]&0x80 != 0 {
		n := int(head[1] & 0x7F)
		if n == 0 || n > 3 {
			return nil, errors.New("NLA: bad TSRequest length")
		}
		lenBytes = make([]byte, n)
		if _, err := io.ReadFull(r, lenBytes); err != nil {
			return nil, err
		}
		size = 0
		for _, b := range lenBytes {
			size = size<<8 | int(b)
		}
	}
	if size > maxSize {
		return nil, fmt.Errorf("NLA message exceeds max size (%d bytes)", maxSize)
	}
	msg := make([]byte, 0, 2+len(lenBytes)+size)
	msg = append(msg, head...)
	msg = append(msg, lenBytes...)
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return append(msg, body...), nil
}

// StartNLA performs Network Level Authentication using CredSSP/NTLMv2
func (c *Client) StartNLA() error {
	// First, establish TLS connection
	if err := c.startTLSForNLA(); err != nil {
		return fmt.Errorf("NLA TLS setup failed: %w", err)
	}

	conn, closed := c.currentConn()
	if closed || conn == nil {
		return net.ErrClosed
	}
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	defer func() { _ = conn.SetDeadline(time.Time{}) }()

	// Parse domain from username if present (DOMAIN\user or user@domain)
	domain, user := c.parseDomainUser()
	logging.Debug("NLA: Authenticating user")

	// Create NTLMv2 context
	ntlmCtx := auth.NewNTLMv2(domain, user, c.password)

	// Generate client nonce (32 bytes) - required for version 5+
	clientNonce := make([]byte, 32)
	if _, err := rand.Read(clientNonce); err != nil {
		return fmt.Errorf("NLA: failed to generate nonce: %w", err)
	}

	// Step 1: Send NTLM Negotiate message with client nonce
	negoMsg := ntlmCtx.GetNegotiateMessage()
	tsReq := auth.EncodeTSRequestWithNonce([][]byte{negoMsg}, nil, nil, clientNonce)

	if _, err := conn.Write(tsReq); err != nil {
		return fmt.Errorf("NLA: failed to send negotiate message: %w", err)
	}
	logging.Debug("NLA: Sent negotiate message (%d bytes)", len(tsReq))

	// Step 2: Receive server challenge (with size limit)
	resp, err := readNLAMessage(conn, maxNLAMessageSize)
	if err != nil {
		return fmt.Errorf("NLA: failed to read challenge: %w", err)
	}
	logging.Debug("NLA: Received challenge (%d bytes)", len(resp))

	tsResp, err := auth.DecodeTSRequest(resp)
	if err != nil {
		return fmt.Errorf("NLA: failed to decode challenge: %w", err)
	}
	logging.Debug("NLA: Server version=%d, errorCode=%d", tsResp.Version, tsResp.ErrorCode)
	if tsResp.ErrorCode != 0 {
		return nlaError(tsResp.ErrorCode)
	}
	if tsResp.Version == 0 {
		return errors.New("NLA: server returned invalid CredSSP version 0")
	}
	negotiatedVersion := tsResp.Version
	if negotiatedVersion < 2 {
		return fmt.Errorf("NLA: unsupported CredSSP version %d", negotiatedVersion)
	}
	bindingNonce := auth.CredSSPBindingNonce(tsResp, clientNonce)
	logging.Debug("NLA: Using CredSSP binding nonce len=%d (serverNonce=%t)", len(bindingNonce), len(tsResp.ServerNonce) > 0)

	if len(tsResp.NegoTokens) == 0 {
		return errors.New("NLA: no challenge token received from server")
	}

	// Step 3: Process challenge and get authenticate message
	authMsg, ntlmSec := ntlmCtx.GetAuthenticateMessage(tsResp.NegoTokens[0].Data)
	if authMsg == nil || ntlmSec == nil {
		return errors.New("NLA: failed to generate authenticate message")
	}

	// Get the server's public key from the TLS connection
	pubKey, err := c.getTLSPublicKey()
	if err != nil {
		return fmt.Errorf("NLA: failed to get TLS public key: %w", err)
	}
	logging.Debug("NLA: Got TLS SubjectPublicKey (%d bytes)", len(pubKey))

	// For version 5+, compute hash-based pubKeyAuth using negotiatedVersion.
	var pubKeyData []byte
	if negotiatedVersion >= 5 {
		pubKeyData = auth.ComputeClientPubKeyAuth(negotiatedVersion, pubKey, bindingNonce)
		logging.Debug("NLA: Using version %d hash-based pubKeyAuth", negotiatedVersion)
	} else {
		pubKeyData = pubKey
		logging.Debug("NLA: Using version %d raw pubKey", negotiatedVersion)
	}

	encryptedPubKey := ntlmSec.GssEncrypt(pubKeyData)
	logging.Debug("NLA: Encrypted pubKeyAuth len=%d", len(encryptedPubKey))

	// Send authenticate message with encrypted public key and optional client nonce.
	// clientNonce is a version 5+ field and should only be sent when negotiated.
	authClientNonce := []byte(nil)
	if negotiatedVersion >= 5 {
		authClientNonce = clientNonce
	}
	tsReq = auth.EncodeTSRequestWithVersion(negotiatedVersion, [][]byte{authMsg}, nil, encryptedPubKey, authClientNonce)
	if _, err := conn.Write(tsReq); err != nil {
		return fmt.Errorf("NLA: failed to send authenticate message: %w", err)
	}
	logging.Debug("NLA: Sent authenticate message (%d bytes)", len(tsReq))

	// Step 4: Receive public key verification from server (with size limit)
	resp, err = readNLAMessage(conn, maxNLAMessageSize)
	if err != nil {
		return fmt.Errorf("NLA: failed to read public key response: %w", err)
	}
	logging.Debug("NLA: Received public key response (%d bytes)", len(resp))

	tsResp, err = auth.DecodeTSRequest(resp)
	if err != nil {
		return fmt.Errorf("NLA: failed to decode public key response: %w", err)
	}
	if err := auth.ValidateCredSSPVersion(negotiatedVersion, tsResp.Version); err != nil {
		return fmt.Errorf("NLA: %w", err)
	}
	if tsResp.ErrorCode != 0 {
		return nlaError(tsResp.ErrorCode)
	}

	// The server proves it holds the TLS certificate's key, and so that no
	// one sits between, before the credentials go to it: a server that
	// does not is refused, whatever it sent.
	if len(tsResp.PubKeyAuth) == 0 {
		return errors.New("NLA: the server did not prove its identity (no pubKeyAuth)")
	}
	decryptedPubKeyAuth := ntlmSec.GssDecrypt(tsResp.PubKeyAuth)
	if decryptedPubKeyAuth == nil {
		return errors.New("NLA: failed to decrypt server pubKeyAuth")
	}
	// Verify using the negotiated CredSSP version (so Step 4 cannot downgrade v5+ hash binding).
	if !auth.VerifyServerPubKeyAuth(negotiatedVersion, decryptedPubKeyAuth, pubKey, bindingNonce) {
		return errors.New("NLA: server pubKeyAuth verification failed")
	}
	logging.Debug("NLA: Server pubKeyAuth verified successfully")

	// Step 5: Send credentials
	// Per MS-CSSP, TSPasswordCreds MUST be UTF-16LE encoded
	domainBytes, userBytes, passBytes := ntlmCtx.GetCredSSPCredentials()
	credentials := auth.EncodeCredentials(domainBytes, userBytes, passBytes)
	encryptedCreds := ntlmSec.GssEncrypt(credentials)
	logging.Debug("NLA: Sending encrypted credentials")

	tsReq = auth.EncodeTSRequestWithVersion(negotiatedVersion, nil, encryptedCreds, nil, nil)
	if _, err := conn.Write(tsReq); err != nil {
		return fmt.Errorf("NLA: failed to send credentials: %w", err)
	}
	// A server accepting the credentials says nothing, and waits for the
	// MCS Connect Initial; one refusing them answers with a TSRequest's
	// errorCode, which basicSettingsExchange reads in place of the MCS
	// Connect Response.
	logging.Info("NLA: credentials sent")
	return nil
}

// nlaError explains a CredSSP errorCode, an NTSTATUS or an HRESULT.
func nlaError(code uint32) error {
	msg := map[uint32]string{
		0xC000006D: "the user name or password is incorrect",
		0x8009030C: "the user name or password is incorrect",
		0xC000006A: "the user name or password is incorrect",
		0xC0000064: "the user name or password is incorrect",
		0xC000006E: "the account may not sign in now (account restrictions)",
		0xC000006F: "the account may not sign in at this time of day",
		0xC0000070: "the account may not sign in from this computer",
		0xC0000071: "the password has expired",
		0xC0000224: "the password must be changed before signing in",
		0xC0000072: "the account is disabled",
		0xC0000193: "the account has expired",
		0xC0000234: "the account is locked out",
		0xC000015B: "the account is not allowed to sign in through Remote Desktop",
		0xC0000413: "the account is not allowed to sign in to this computer (authentication firewall)",
	}[code]
	if msg == "" {
		return fmt.Errorf("NLA: the server refused the sign-in (error 0x%08X)", code)
	}
	return fmt.Errorf("NLA: %s", msg)
}

// readTSRequestError reads the TSRequest a server sends after the
// credentials when it refuses them.
func readTSRequestError(r io.Reader) error {
	msg, err := readNLAMessage(r, maxNLAMessageSize)
	if err != nil {
		return fmt.Errorf("NLA: the server refused the credentials: %w", err)
	}
	ts, err := auth.DecodeTSRequest(msg)
	if err != nil || ts.ErrorCode == 0 {
		return errors.New("NLA: the server refused the credentials")
	}
	return nlaError(ts.ErrorCode)
}

// startTLSForNLA establishes TLS connection for NLA
func (c *Client) startTLSForNLA() error {
	insecureSkipVerify := c.skipTLSValidation
	serverName := c.tlsServerName

	if serverName == "" {
		serverName = c.getServerName()
	}

	customVerify := c.opts.verifyCert != nil
	if customVerify {
		insecureSkipVerify = false
	}
	// Enforce strict TLS 1.2 for NLA/CredSSP: never fall back to TLS 1.0/1.1,
	// and cap at TLS 1.2 because Windows 11 Schannel CredSSP (PROTOCOL_HYBRID)
	// rejects TLS 1.3 with "remote error: tls: internal error" on the first TSRequest.
	minVersion := uint16(tls.VersionTLS12)

	rawConn, closed := c.currentConn()
	if closed || rawConn == nil {
		return net.ErrClosed
	}

	tlsConfig := &tls.Config{
		InsecureSkipVerify: insecureSkipVerify, // #nosec G402 -- RDP servers commonly use self-signed certificates
		MinVersion:         minVersion,
		MaxVersion:         tls.VersionTLS12,
		ServerName:         serverName,
	}

	if tlsConfig.ServerName == "" {
		if host := strings.TrimSpace(c.dialHost); host != "" {
			tlsConfig.ServerName = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
		}
		if tlsConfig.ServerName == "" {
			if remote := rawConn.RemoteAddr(); remote != nil {
				if host, _, err := net.SplitHostPort(remote.String()); err == nil && host != "" {
					tlsConfig.ServerName = host
				}
			}
		}
		if tlsConfig.ServerName == "" {
			tlsConfig.ServerName = "rdp-server"
		}
	}

	if customVerify {
		tlsConfig.InsecureSkipVerify = true // #nosec G402 -- verified by VerifyPeerCertificate
		tlsConfig.VerifyPeerCertificate = c.opts.verifyPeer
	}

	tlsConn := tls.Client(wrapReadBuffer(rawConn), tlsConfig)

	_ = rawConn.SetDeadline(time.Now().Add(30 * time.Second))
	defer func() { _ = rawConn.SetDeadline(time.Time{}) }()

	if err := tlsConn.Handshake(); err != nil {
		if isTLSCertError(err) {
			return fmt.Errorf("TLS certificate verification failed: %w", err)
		}
		return fmt.Errorf("TLS handshake failed: %w", err)
	}

	c.connMu.Lock()
	if c.closed {
		c.connMu.Unlock()
		_ = tlsConn.Close()
		return net.ErrClosed
	}
	c.conn = tlsConn
	c.buffReader = c.newReaderFor(tlsConn)
	c.connMu.Unlock()

	return nil
}

// getTLSPublicKey extracts the server's public key from the TLS connection
// Per MS-CSSP, this must be the SubjectPublicKey (NOT SubjectPublicKeyInfo)
// SubjectPublicKeyInfo = SEQUENCE { algorithm, subjectPublicKey }
// We need just the subjectPublicKey BIT STRING content
func (c *Client) getTLSPublicKey() ([]byte, error) {
	conn, closed := c.currentConn()
	if closed || conn == nil {
		return nil, net.ErrClosed
	}
	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		return nil, errors.New("connection is not TLS")
	}

	state := tlsConn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return nil, errors.New("no peer certificates")
	}

	cert := state.PeerCertificates[0]

	// Parse SubjectPublicKeyInfo to extract just SubjectPublicKey
	// SubjectPublicKeyInfo ::= SEQUENCE {
	//   algorithm AlgorithmIdentifier,
	//   subjectPublicKey BIT STRING
	// }
	// We need the raw bytes of the BIT STRING (including its unused bits prefix)
	spki := cert.RawSubjectPublicKeyInfo
	if len(spki) < 4 {
		return nil, errors.New("SubjectPublicKeyInfo too short")
	}

	// Parse outer SEQUENCE
	if spki[0] != 0x30 {
		return nil, errors.New("expected SEQUENCE tag for SubjectPublicKeyInfo")
	}

	// Parse length
	offset := 1
	seqLen, lenBytes, ok := parseASN1Length(spki[offset:])
	if !ok {
		return nil, errors.New("invalid SubjectPublicKeyInfo length")
	}
	offset += lenBytes
	if seqLen == 0 || offset+seqLen > len(spki) {
		return nil, errors.New("invalid SubjectPublicKeyInfo length")
	}

	// Skip AlgorithmIdentifier SEQUENCE
	if offset >= len(spki) || spki[offset] != 0x30 {
		return nil, errors.New("expected SEQUENCE tag for AlgorithmIdentifier")
	}
	if offset+1 >= len(spki) {
		return nil, errors.New("AlgorithmIdentifier truncated")
	}
	algIdLen, algIdLenBytes, ok := parseASN1Length(spki[offset+1:])
	if !ok || offset+1+algIdLenBytes+algIdLen > len(spki) {
		return nil, errors.New("invalid AlgorithmIdentifier length")
	}
	offset += 1 + algIdLenBytes + algIdLen

	// Now at SubjectPublicKey BIT STRING
	if offset >= len(spki) || spki[offset] != 0x03 {
		return nil, errors.New("expected BIT STRING tag for SubjectPublicKey")
	}
	offset++ // skip tag

	bitStrLen, bitStrLenBytes, ok := parseASN1Length(spki[offset:])
	if !ok {
		return nil, errors.New("invalid SubjectPublicKey BIT STRING length")
	}
	offset += bitStrLenBytes

	if offset+bitStrLen > len(spki) {
		return nil, errors.New("SubjectPublicKey extends past end of SubjectPublicKeyInfo")
	}

	// Skip the "unused bits" byte (first byte of BIT STRING content)
	// FreeRDP's i2d_PublicKey returns just the raw key structure without this byte
	if bitStrLen < 2 || spki[offset] != 0 {
		return nil, errors.New("SubjectPublicKey BIT STRING invalid or too short")
	}
	offset++ // skip unused bits byte
	bitStrLen--

	// Return just the raw public key DER (SEQUENCE { modulus, exponent } for RSA)
	return spki[offset : offset+bitStrLen], nil
}

// parseASN1Length parses ASN.1 DER length encoding
// Returns the length value, the number of bytes consumed, and whether parsing succeeded.
func parseASN1Length(data []byte) (int, int, bool) {
	if len(data) == 0 {
		return 0, 0, false
	}
	if data[0] < 128 {
		return int(data[0]), 1, true
	}
	numBytes := int(data[0] & 0x7F)
	if numBytes == 0 || numBytes > 4 || 1+numBytes > len(data) {
		return 0, 0, false
	}
	var length uint64
	for i := 0; i < numBytes; i++ {
		length = (length << 8) | uint64(data[1+i])
	}
	if length > uint64(len(data)-(1+numBytes)) {
		return 0, 0, false
	}
	return int(length), 1 + numBytes, true
}

// parseDomainUser parses DOMAIN\user or user@domain format
func (c *Client) parseDomainUser() (domain, user string) {
	username := c.username

	// Check for DOMAIN\user format
	if idx := strings.Index(username, "\\"); idx != -1 {
		return username[:idx], username[idx+1:]
	}

	// A user principal name, user@domain, goes whole as the user name
	// with no domain, as NTLM takes it and Microsoft accounts need it.
	if strings.Contains(username, "@") {
		return "", username
	}

	// No domain specified
	return c.domain, username
}
