package rdp

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"  // #nosec G501 -- MS-RDPELE derives its keys with MD5
	"crypto/rand" //
	"crypto/rc4"  // #nosec G503 -- MS-RDPELE encrypts with RC4
	"crypto/rsa"
	"crypto/sha1" // #nosec G505 -- MS-RDPELE derives its keys with SHA-1
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"time"

	"github.com/orkuhh/gordp/logging"
	"github.com/orkuhh/gordp/protocol/mcs"
)

// Licensing (MS-RDPELE). After the Client Info PDU the server either
// accepts the client at once (an error alert with STATUS_VALID_CLIENT), as
// Windows does without Remote Desktop Services licensing, or starts the
// licensing exchange with a License Request, as RDS hosts and xrdp do:
//
//	server: License Request (server random, certificate)
//	client: New License Request (client random, premaster secret encrypted
//	        with the server's public key)
//	server: Platform Challenge (encrypted with the licensing key), or
//	        straight to the end
//	client: Platform Challenge Response
//	server: New License, Upgrade License, or STATUS_VALID_CLIENT
//
// The client keeps no license: each connection asks for a new one, as a
// client without a license store does.

const (
	secLicensePkt = 0x0080

	licenseRequest           = 0x01
	licensePlatformChallenge = 0x02
	licenseNewLicense        = 0x03
	licenseUpgradeLicense    = 0x04
	licenseNewLicenseRequest = 0x13
	licenseChallengeResponse = 0x15
	licenseErrorAlert        = 0xFF

	preambleVersion3 = 0x03

	statusValidClient = 0x00000007

	keyExchangeAlgRSA = 0x00000001
	// platformID is CLIENT_OS_ID_WINNT_POST_52 | CLIENT_IMAGE_ID_MICROSOFT,
	// as FreeRDP and mstsc send.
	platformID = 0x04000000 | 0x00010000

	bbRandomBlob            = 0x0002
	bbEncryptedDataBlob     = 0x0009
	bbClientUserNameBlob    = 0x000F
	bbClientMachineNameBlob = 0x0010

	certChainVersion1 = 0x00000001
	certChainVersion2 = 0x00000002
	rsaMagic          = 0x31415352 // "RSA1"

	minLicensingRSABits = 512
	maxLicensingRSABits = 16384
)

// maxLicensingPDUs bounds the exchange, which takes four messages at most.
const maxLicensingPDUs = 6

// licensingState is one licensing exchange.
type licensingState struct {
	clientRandom    [32]byte
	serverRandom    [32]byte
	premasterSecret [48]byte
	macSaltKey      []byte
	encryptionKey   []byte
}

func (c *Client) licensing() error {
	if conn, closed := c.currentConn(); !closed && conn != nil {
		_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
		defer func() { _ = conn.SetReadDeadline(time.Time{}) }()
	}
	var st licensingState
	for i := 0; i < maxLicensingPDUs; i++ {
		_, wire, err := c.mcsLayer.Receive()
		if err != nil {
			if errors.Is(err, mcs.ErrDisconnectUltimatum) {
				return errors.New("the server disconnected during licensing; the credentials may be wrong, the account locked, or the server out of sessions")
			}
			return fmt.Errorf("licensing receive: %w", err)
		}
		raw, err := io.ReadAll(wire)
		if err != nil {
			return fmt.Errorf("licensing receive: %w", err)
		}
		msgType, body, err := parseLicensingPDU(raw)
		if err != nil {
			return err
		}
		switch msgType {
		case licenseErrorAlert:
			return licensingErrorAlert(body)
		case licenseNewLicense, licenseUpgradeLicense:
			logging.Info("Licensing: server issued a license")
			return nil
		case licenseRequest:
			req, err := st.newLicenseRequest(body, c.username, clientMachineName())
			if err != nil {
				return fmt.Errorf("licensing: %w", err)
			}
			if err := c.sendLicensingPDU(licenseNewLicenseRequest, req); err != nil {
				return fmt.Errorf("licensing: send new license request: %w", err)
			}
		case licensePlatformChallenge:
			resp, err := st.platformChallengeResponse(body)
			if err != nil {
				return fmt.Errorf("licensing: %w", err)
			}
			if err := c.sendLicensingPDU(licenseChallengeResponse, resp); err != nil {
				return fmt.Errorf("licensing: send platform challenge response: %w", err)
			}
		default:
			return fmt.Errorf("licensing: unexpected message type 0x%02X", msgType)
		}
	}
	return errors.New("licensing: the server did not finish licensing")
}

// parseLicensingPDU splits a licensing PDU, after its security header,
// into its message type and the message after the preamble.
func parseLicensingPDU(raw []byte) (byte, []byte, error) {
	if len(raw) < 8 {
		return 0, nil, fmt.Errorf("licensing: PDU of %d bytes", len(raw))
	}
	// xrdp and Windows send the basic security header with licensing PDUs
	// even under TLS, as MS-RDPBCGR 2.2.1.12 has it.
	if binary.LittleEndian.Uint16(raw)&secLicensePkt == 0 {
		return 0, nil, errors.New("licensing: not a licensing PDU")
	}
	pre := raw[4:]
	size := int(binary.LittleEndian.Uint16(pre[2:]))
	if size < 4 || size > len(pre) {
		return 0, nil, fmt.Errorf("licensing: invalid preamble size %d (available %d)", size, len(pre))
	}
	return pre[0], pre[4:size], nil
}

func licensingErrorAlert(body []byte) error {
	if len(body) < 8 {
		return errors.New("licensing: short error alert")
	}
	code := binary.LittleEndian.Uint32(body)
	if code == statusValidClient {
		return nil
	}
	return fmt.Errorf("licensing: the server refused a license (error 0x%08X, state 0x%08X)", code, binary.LittleEndian.Uint32(body[4:]))
}

func (c *Client) sendLicensingPDU(msgType byte, msg []byte) error {
	if 4+len(msg) > math.MaxUint16 {
		return fmt.Errorf("licensing: outgoing PDU too large (%d bytes)", len(msg))
	}
	out := make([]byte, 0, 8+len(msg))
	out = binary.LittleEndian.AppendUint16(out, secLicensePkt)
	out = binary.LittleEndian.AppendUint16(out, 0)
	out = append(out, msgType, preambleVersion3)
	out = binary.LittleEndian.AppendUint16(out, uint16(4+len(msg))) // #nosec G115 -- checked above
	out = append(out, msg...)
	c.mu.RLock()
	userID := c.userID
	globalCh := c.channelIDMap["global"]
	c.mu.RUnlock()
	return c.mcsLayer.Send(userID, globalCh, out)
}

func clientMachineName() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "gordp"
	}
	return name
}

// newLicenseRequest reads a Server License Request (MS-RDPELE 2.2.2.1) and
// returns the Client New License Request (2.2.2.2) answering it.
func (st *licensingState) newLicenseRequest(body []byte, user, machine string) ([]byte, error) {
	r := bytes.NewReader(body)
	if _, err := io.ReadFull(r, st.serverRandom[:]); err != nil {
		return nil, errors.New("short license request")
	}
	// ProductInfo: dwVersion, then the company name and product ID.
	if err := skip(r, 4); err != nil {
		return nil, err
	}
	for range 2 {
		var n uint32
		if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
			return nil, err
		}
		if err := skip(r, int64(n)); err != nil {
			return nil, err
		}
	}
	if _, err := readBlob(r); err != nil { // KeyExchangeList
		return nil, err
	}
	cert, err := readBlob(r)
	if err != nil {
		return nil, err
	}
	pub, err := parseServerCertificate(cert)
	if err != nil {
		return nil, err
	}

	if _, err := rand.Read(st.clientRandom[:]); err != nil {
		return nil, err
	}
	if _, err := rand.Read(st.premasterSecret[:]); err != nil {
		return nil, err
	}
	st.deriveKeys()
	encrypted := rsaEncryptLE(pub, st.premasterSecret[:])

	var out []byte
	out = binary.LittleEndian.AppendUint32(out, keyExchangeAlgRSA)
	out = binary.LittleEndian.AppendUint32(out, platformID)
	out = append(out, st.clientRandom[:]...)
	if out, err = appendBlob(out, bbRandomBlob, encrypted); err != nil {
		return nil, err
	}
	if out, err = appendBlob(out, bbClientUserNameBlob, append([]byte(user), 0)); err != nil {
		return nil, err
	}
	if out, err = appendBlob(out, bbClientMachineNameBlob, append([]byte(machine), 0)); err != nil {
		return nil, err
	}
	return out, nil
}

// platformChallengeResponse reads a Server Platform Challenge (MS-RDPELE
// 2.2.2.4) and returns the Client Platform Challenge Response (2.2.2.5).
func (st *licensingState) platformChallengeResponse(body []byte) ([]byte, error) {
	if st.encryptionKey == nil {
		return nil, errors.New("platform challenge before the license request")
	}
	r := bytes.NewReader(body)
	if err := skip(r, 4); err != nil { // ConnectFlags
		return nil, err
	}
	encChallenge, err := readBlob(r)
	if err != nil {
		return nil, err
	}
	mac := make([]byte, 16)
	if _, err := io.ReadFull(r, mac); err != nil {
		return nil, errors.New("short platform challenge")
	}
	challenge, err := rc4Crypt(st.encryptionKey, encChallenge)
	if err != nil {
		return nil, fmt.Errorf("decrypt platform challenge: %w", err)
	}
	if !hmac.Equal(licensingMAC(st.macSaltKey, challenge), mac) {
		return nil, errors.New("the platform challenge's MAC does not match; the server's keys differ from the client's")
	}
	if len(challenge) > math.MaxUint16 {
		return nil, errors.New("platform challenge too large")
	}

	// PLATFORM_CHALLENGE_RESPONSE_DATA: version 1.0, a Win32 client,
	// LICENSE_DETAIL_DETAIL, and the challenge back.
	var data []byte
	data = binary.LittleEndian.AppendUint16(data, 0x0100)
	data = binary.LittleEndian.AppendUint16(data, 0x0100)
	data = binary.LittleEndian.AppendUint16(data, 0x0003)
	data = binary.LittleEndian.AppendUint16(data, uint16(len(challenge))) // #nosec G115 -- checked above
	data = append(data, challenge...)
	hwid := clientHardwareID()

	encData, err := rc4Crypt(st.encryptionKey, data)
	if err != nil {
		return nil, fmt.Errorf("encrypt platform challenge response: %w", err)
	}
	encHWID, err := rc4Crypt(st.encryptionKey, hwid)
	if err != nil {
		return nil, fmt.Errorf("encrypt hardware ID: %w", err)
	}

	var out []byte
	if out, err = appendBlob(out, bbEncryptedDataBlob, encData); err != nil {
		return nil, err
	}
	if out, err = appendBlob(out, bbEncryptedDataBlob, encHWID); err != nil {
		return nil, err
	}
	out = append(out, licensingMAC(st.macSaltKey, append(append([]byte(nil), data...), hwid...))...)
	return out, nil
}

// clientHardwareID is a CLIENT_HARDWARE_ID: the platform, and an ID of
// this computer, which servers use to keep its license.
func clientHardwareID() []byte {
	sum := md5.Sum([]byte(clientMachineName())) // #nosec G401 -- an identifier, not a secret
	out := binary.LittleEndian.AppendUint32(nil, platformID)
	return append(out, sum[:]...)
}

// deriveKeys makes the licensing keys from the randoms and the premaster
// secret (MS-RDPELE 5.1.3).
func (st *licensingState) deriveKeys() {
	cr, sr := st.clientRandom[:], st.serverRandom[:]
	master := tripleHash(st.premasterSecret[:], cr, sr)
	sessionKeyBlob := tripleHash(master, sr, cr)
	st.macSaltKey = sessionKeyBlob[:16]
	h := md5.New() // #nosec G401
	h.Write(sessionKeyBlob[16:32])
	h.Write(cr)
	h.Write(sr)
	st.encryptionKey = h.Sum(nil)
}

// tripleHash is SaltedHash(secret, "A") + SaltedHash(secret, "BB") +
// SaltedHash(secret, "CCC"), each MD5(secret + SHA1(salt + secret + r1 +
// r2)): the MasterSecret from the premaster secret and the randoms in the
// client's order, and the SessionKeyBlob from the master secret in the
// server's.
func tripleHash(secret, r1, r2 []byte) []byte {
	var out []byte
	for _, salt := range []string{"A", "BB", "CCC"} {
		s := sha1.New() // #nosec G401
		s.Write([]byte(salt))
		s.Write(secret)
		s.Write(r1)
		s.Write(r2)
		m := md5.New() // #nosec G401
		m.Write(secret)
		m.Write(s.Sum(nil))
		out = m.Sum(out)
	}
	return out
}

// licensingMAC is the MAC of data with the MAC salt key (MS-RDPBCGR
// 5.3.6.1, as MS-RDPELE uses it).
func licensingMAC(key, data []byte) []byte {
	pad1 := bytes.Repeat([]byte{0x36}, 40)
	pad2 := bytes.Repeat([]byte{0x5c}, 48)
	s := sha1.New() // #nosec G401
	s.Write(key)
	s.Write(pad1)
	_ = binary.Write(s, binary.LittleEndian, uint32(len(data))) // #nosec G115
	s.Write(data)
	m := md5.New() // #nosec G401
	m.Write(key)
	m.Write(pad2)
	m.Write(s.Sum(nil))
	return m.Sum(nil)
}

func rc4Crypt(key, data []byte) ([]byte, error) {
	c, err := rc4.NewCipher(key) // #nosec G401
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out, nil
}

// parseServerCertificate returns the RSA key of a server certificate
// (MS-RDPBCGR 2.2.1.4.3.1): a proprietary certificate, or an X.509 chain
// whose last certificate is the server's.
func parseServerCertificate(cert []byte) (*rsa.PublicKey, error) {
	if len(cert) < 4 {
		return nil, errors.New("the server sent no licensing certificate")
	}
	r := bytes.NewReader(cert)
	var version uint32
	if err := binary.Read(r, binary.LittleEndian, &version); err != nil {
		return nil, err
	}
	switch version & 0x7FFFFFFF {
	case certChainVersion1:
		// dwSigAlgId, dwKeyAlgId, then the public key blob.
		if err := skip(r, 8); err != nil {
			return nil, err
		}
		var blobType, blobLen uint16
		if err := binary.Read(r, binary.LittleEndian, &blobType); err != nil {
			return nil, err
		}
		if err := binary.Read(r, binary.LittleEndian, &blobLen); err != nil {
			return nil, err
		}
		blob := make([]byte, blobLen)
		if _, err := io.ReadFull(r, blob); err != nil {
			return nil, errors.New("short certificate key")
		}
		return parseRSAPublicKeyBlob(blob)
	case certChainVersion2:
		var n uint32
		if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
			return nil, err
		}
		if n == 0 || n > 16 {
			return nil, fmt.Errorf("certificate chain of %d certificates", n)
		}
		var leaf []byte
		for range n {
			var size uint32
			if err := binary.Read(r, binary.LittleEndian, &size); err != nil {
				return nil, err
			}
			if uint64(size) > uint64(r.Len()) {
				return nil, errors.New("short certificate chain")
			}
			leaf = make([]byte, size)
			if _, err := io.ReadFull(r, leaf); err != nil {
				return nil, errors.New("short certificate chain")
			}
		}
		x, err := x509.ParseCertificate(leaf)
		if err != nil {
			return nil, fmt.Errorf("server certificate: %w", err)
		}
		pub, ok := x.PublicKey.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("the server's licensing certificate has no RSA key")
		}
		if err := validateLicensingRSAKey(pub); err != nil {
			return nil, err
		}
		return pub, nil
	default:
		return nil, fmt.Errorf("unknown certificate version 0x%08X", version)
	}
}

func validateLicensingRSAKey(pub *rsa.PublicKey) error {
	if pub == nil || pub.N == nil || pub.N.Sign() <= 0 {
		return errors.New("bad RSA modulus")
	}
	bits := pub.N.BitLen()
	if bits < minLicensingRSABits || bits > maxLicensingRSABits {
		return fmt.Errorf("bad RSA modulus length: %d bits", bits)
	}
	if pub.E < 3 || pub.E%2 == 0 {
		return errors.New("bad RSA public exponent")
	}
	return nil
}

// parseRSAPublicKeyBlob reads an RSA_PUBLIC_KEY (MS-RDPBCGR 2.2.1.4.3.1.1.1),
// whose modulus is little-endian.
func parseRSAPublicKeyBlob(b []byte) (*rsa.PublicKey, error) {
	if len(b) < 20 || binary.LittleEndian.Uint32(b) != rsaMagic {
		return nil, errors.New("bad RSA public key blob")
	}
	keyLen := binary.LittleEndian.Uint32(b[4:])
	bitLen := binary.LittleEndian.Uint32(b[8:])
	exp := binary.LittleEndian.Uint32(b[16:])
	if bitLen == 0 || bitLen > maxLicensingRSABits || bitLen%8 != 0 {
		return nil, errors.New("bad RSA public key length")
	}
	modLen := uint64(bitLen / 8)
	if uint64(keyLen) < modLen || uint64(len(b)-20) < modLen {
		return nil, errors.New("bad RSA public key length")
	}
	if uint64(exp) > math.MaxInt {
		return nil, errors.New("bad RSA public exponent")
	}
	n := new(big.Int).SetBytes(reverse(b[20 : 20+int(modLen)]))
	pub := &rsa.PublicKey{N: n, E: int(exp)}
	if err := validateLicensingRSAKey(pub); err != nil {
		return nil, err
	}
	return pub, nil
}

// rsaEncryptLE encrypts data, little-endian, with raw RSA, as RDP encrypts
// its randoms, and returns it little-endian with 8 bytes of zero padding.
func rsaEncryptLE(pub *rsa.PublicKey, data []byte) []byte {
	m := new(big.Int).SetBytes(reverse(data))
	c := new(big.Int).Exp(m, big.NewInt(int64(pub.E)), pub.N)
	size := (pub.N.BitLen() + 7) / 8
	out := make([]byte, size+8)
	be := c.FillBytes(make([]byte, size))
	copy(out, reverse(be))
	return out
}

func reverse(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[len(b)-1-i] = b[i]
	}
	return out
}

func readBlob(r *bytes.Reader) ([]byte, error) {
	var typ, size uint16
	if err := binary.Read(r, binary.LittleEndian, &typ); err != nil {
		return nil, errors.New("short licensing blob")
	}
	if err := binary.Read(r, binary.LittleEndian, &size); err != nil {
		return nil, errors.New("short licensing blob")
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, errors.New("short licensing blob")
	}
	return data, nil
}

func appendBlob(out []byte, typ uint16, data []byte) ([]byte, error) {
	if len(data) > math.MaxUint16 {
		return nil, fmt.Errorf("licensing: blob type 0x%04X too large (%d bytes)", typ, len(data))
	}
	out = binary.LittleEndian.AppendUint16(out, typ)
	out = binary.LittleEndian.AppendUint16(out, uint16(len(data))) // #nosec G115 -- checked above
	return append(out, data...), nil
}

func skip(r *bytes.Reader, n int64) error {
	if n < 0 || n > int64(r.Len()) {
		return errors.New("short licensing message")
	}
	_, err := r.Seek(n, io.SeekCurrent)
	return err
}
