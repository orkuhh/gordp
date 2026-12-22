package rdp

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/orkuhh/gordp/auth"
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
	restoreDeadline := c.applyPhaseDeadline(conn, 30*time.Second)
	defer restoreDeadline()

	// Parse domain from username if present (DOMAIN\user or user@domain)
	domain, user := c.parseDomainUser()
	c.mu.RLock()
	workstation := c.workstation
	useCBT := c.useChannelBinding
	c.mu.RUnlock()
	c.logDebug("NLA: Authenticating user")

	// Create NTLMv2 context
	ntlmCtx := auth.NewNTLMv2(domain, user, c.password)
	if workstation != "" {
		ntlmCtx.SetWorkstation(workstation)
	}
	if useCBT {
		tlsConn, ok := conn.(*tls.Conn)
		if !ok {
			return errors.New("NLA: channel binding requires a TLS connection")
		}
		state := tlsConn.ConnectionState()
		if len(state.PeerCertificates) == 0 {
			return errors.New("NLA: channel binding requires a peer certificate")
		}
		cbt, err := auth.ComputeTLSServerEndPointCBT(state.PeerCertificates[0].Raw)
		if err != nil {
			return fmt.Errorf("NLA: compute channel binding token: %w", err)
		}
		ntlmCtx.SetChannelBindings(cbt)
	}

	// Generate client nonce (32 bytes) - required for version 5+
	clientNonce := make([]byte, 32)
	if _, err := rand.Read(clientNonce); err != nil {
		return fmt.Errorf("NLA: failed to generate nonce: %w", err)
	}

	// Step 1: Send NTLM Negotiate message with client nonce
	negoMsg := ntlmCtx.NegotiateMessage()
	tsReq := auth.EncodeTSRequestWithNonce([][]byte{negoMsg}, nil, nil, clientNonce)

	if _, err := conn.Write(tsReq); err != nil {
		return fmt.Errorf("NLA: failed to send negotiate message: %w", err)
	}
	c.logDebug("NLA: Sent negotiate message (%d bytes)", len(tsReq))

	// Step 2: Receive server challenge (with size limit)
	resp, err := readNLAMessage(conn, maxNLAMessageSize)
	if err != nil {
		return fmt.Errorf("NLA: failed to read challenge: %w", err)
	}
	c.logDebug("NLA: Received challenge (%d bytes)", len(resp))

	tsResp, err := auth.DecodeTSRequest(resp)
	if err != nil {
		return fmt.Errorf("NLA: failed to decode challenge: %w", err)
	}
	c.logDebug("NLA: Server version=%d, errorCode=%d", tsResp.Version, tsResp.ErrorCode)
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
	c.logDebug("NLA: Using CredSSP binding nonce len=%d (serverNonce=%t)", len(bindingNonce), len(tsResp.ServerNonce) > 0)

	if len(tsResp.NegoTokens) == 0 {
		return errors.New("NLA: no challenge token received from server")
	}

	// Step 3: Process challenge and get authenticate message
	authMsg, ntlmSec, err := ntlmCtx.AuthenticateMessage(tsResp.NegoTokens[0].Data)
	if err != nil {
		return fmt.Errorf("NLA: failed to generate authenticate message: %w", err)
	}
	if authMsg == nil || ntlmSec == nil {
		return errors.New("NLA: failed to generate authenticate message")
	}

	// Get the server's public key from the TLS connection
	pubKey, err := c.getTLSPublicKey()
	if err != nil {
		return fmt.Errorf("NLA: failed to get TLS public key: %w", err)
	}
	c.logDebug("NLA: Got TLS SubjectPublicKey (%d bytes)", len(pubKey))

	// For version 5+, compute hash-based pubKeyAuth using negotiatedVersion.
	var pubKeyData []byte
	if negotiatedVersion >= 5 {
		pubKeyData = auth.ComputeClientPubKeyAuth(negotiatedVersion, pubKey, bindingNonce)
		c.logDebug("NLA: Using version %d hash-based pubKeyAuth", negotiatedVersion)
	} else {
		pubKeyData = pubKey
		c.logDebug("NLA: Using version %d raw pubKey", negotiatedVersion)
	}

	encryptedPubKey := ntlmSec.GssEncrypt(pubKeyData)
	c.logDebug("NLA: Encrypted pubKeyAuth len=%d", len(encryptedPubKey))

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
	c.logDebug("NLA: Sent authenticate message (%d bytes)", len(tsReq))

	// Step 4: Receive public key verification from server (with size limit)
	resp, err = readNLAMessage(conn, maxNLAMessageSize)
	if err != nil {
		return fmt.Errorf("NLA: failed to read public key response: %w", err)
	}
	c.logDebug("NLA: Received public key response (%d bytes)", len(resp))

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
	decryptedPubKeyAuth, err := ntlmSec.Unseal(tsResp.PubKeyAuth)
	if err != nil {
		return fmt.Errorf("NLA: failed to decrypt server pubKeyAuth: %w", err)
	}
	// Verify using the negotiated CredSSP version (so Step 4 cannot downgrade v5+ hash binding).
	if !auth.VerifyServerPubKeyAuth(negotiatedVersion, decryptedPubKeyAuth, pubKey, bindingNonce) {
		return errors.New("NLA: server pubKeyAuth verification failed")
	}
	c.logDebug("NLA: Server pubKeyAuth verified successfully")

	// Step 5: Send credentials
	// Per MS-CSSP, TSPasswordCreds MUST be UTF-16LE encoded
	domainBytes, userBytes, passBytes := ntlmCtx.CredSSPCredentials()
	credentials := auth.EncodeCredentials(domainBytes, userBytes, passBytes)
	encryptedCreds := ntlmSec.GssEncrypt(credentials)
	c.logDebug("NLA: Sending encrypted credentials")

	tsReq = auth.EncodeTSRequestWithVersion(negotiatedVersion, nil, encryptedCreds, nil, nil)
	if _, err := conn.Write(tsReq); err != nil {
		return fmt.Errorf("NLA: failed to send credentials: %w", err)
	}
	// A server accepting the credentials says nothing, and waits for the
	// MCS Connect Initial; one refusing them answers with a TSRequest's
	// errorCode, which basicSettingsExchange reads in place of the MCS
	// Connect Response.
	c.logInfo("NLA: credentials sent")
	return nil
}

// nlaError explains a CredSSP errorCode, an NTSTATUS or an HRESULT.
func nlaError(code uint32) error {
	var msg string
	switch code {
	case 0xC000006D, 0x8009030C, 0xC000006A, 0xC0000064:
		msg = "the user name or password is incorrect"
	case 0xC000006E:
		msg = "the account may not sign in now (account restrictions)"
	case 0xC000006F:
		msg = "the account may not sign in at this time of day"
	case 0xC0000070:
		msg = "the account may not sign in from this computer"
	case 0xC0000071:
		msg = "the password has expired"
	case 0xC0000224:
		msg = "the password must be changed before signing in"
	case 0xC0000072:
		msg = "the account is disabled"
	case 0xC0000193:
		msg = "the account has expired"
	case 0xC0000234:
		msg = "the account is locked out"
	case 0xC000015B:
		msg = "the account is not allowed to sign in through Remote Desktop"
	case 0xC0000413:
		msg = "the account is not allowed to sign in to this computer (authentication firewall)"
	default:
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
		ServerName:         c.resolveTLSServerName(rawConn, insecureSkipVerify || customVerify),
	}

	if customVerify {
		tlsConfig.InsecureSkipVerify = true // #nosec G402 -- verified by VerifyPeerCertificate
		tlsConfig.VerifyPeerCertificate = c.opts.verifyPeer
	}

	tlsConn := tls.Client(wrapReadBuffer(rawConn), tlsConfig)

	restoreDeadline := c.applyPhaseDeadline(rawConn, 30*time.Second)
	defer restoreDeadline()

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

	return extractPublicKey(state.PeerCertificates[0].RawSubjectPublicKeyInfo)
}

// extractPublicKey parses a DER-encoded X.509 SubjectPublicKeyInfo and returns
// the raw subjectPublicKey BIT STRING payload (without the unused-bits prefix)
// as expected by MS-CSSP pubKeyAuth.
func extractPublicKey(spkiDER []byte) ([]byte, error) {
	var spki struct {
		Algorithm pkix.AlgorithmIdentifier
		PublicKey asn1.BitString
	}
	rest, err := asn1.Unmarshal(spkiDER, &spki)
	if err != nil {
		return nil, fmt.Errorf("parse SubjectPublicKeyInfo: %w", err)
	}
	if len(rest) != 0 {
		return nil, errors.New("SubjectPublicKeyInfo has trailing bytes")
	}
	if spki.PublicKey.BitLength%8 != 0 || len(spki.PublicKey.Bytes) == 0 {
		return nil, errors.New("SubjectPublicKey BIT STRING invalid or empty")
	}
	return spki.PublicKey.Bytes, nil
}

// parseDomainUser parses DOMAIN\user or user@domain format
func (c *Client) parseDomainUser() (domain, user string) {
	username := c.username

	// Check for DOMAIN\user format
	if d, u, ok := strings.Cut(username, "\\"); ok {
		return d, u
	}

	// A user principal name, user@domain, goes whole as the user name
	// with no domain, as NTLM takes it and Microsoft accounts need it.
	if strings.Contains(username, "@") {
		return "", username
	}

	// No domain specified
	c.mu.RLock()
	domain = c.domain
	c.mu.RUnlock()
	return domain, username
}
