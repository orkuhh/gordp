package rdp

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/orkuhh/gordp/logging"
)

func isTLSCertError(err error) bool {
	var (
		certVerifyErr *tls.CertificateVerificationError
		unknownAuth   x509.UnknownAuthorityError
		certInvalid   x509.CertificateInvalidError
		hostnameErr   x509.HostnameError
	)
	return errors.As(err, &certVerifyErr) ||
		errors.As(err, &unknownAuth) ||
		errors.As(err, &certInvalid) ||
		errors.As(err, &hostnameErr)
}

const tlsCiphertextReadBufSize = 64 * 1024

// readBufferedConn coalesces ciphertext TCP reads under tls.Conn so bursty
// 1080p/4K EGFX frames require 4-8x fewer WSARecv syscalls while keeping
// writes, deadlines, and Close completely unbuffered and pass-through.
type readBufferedConn struct {
	net.Conn
	br *bufio.Reader
}

func (c *readBufferedConn) Read(p []byte) (int, error) {
	return c.br.Read(p)
}

func wrapReadBuffer(conn net.Conn) net.Conn {
	if _, ok := conn.(*readBufferedConn); ok {
		return conn
	}
	return &readBufferedConn{
		Conn: conn,
		br:   bufio.NewReaderSize(conn, tlsCiphertextReadBufSize),
	}
}

// StartTLS upgrades the connection to TLS for RDP security.
func (c *Client) StartTLS() error {
	insecureSkipVerify := c.skipTLSValidation
	minTLSVersion := "1.2" // default

	// The app's own certificate check replaces chain validation (most RDP
	// servers use self-signed certs); keep TLS 1.2+ enabled and don't emit
	// a false MITM warning.
	customVerify := c.opts.verifyCert != nil
	if customVerify {
		insecureSkipVerify = false
	}

	// Enforce TLS >= 1.2 strictly even when custom TOFU verification or
	// skipTLSValidation is active (never fall back to TLS 1.0/1.1).
	if insecureSkipVerify {
		logging.Warn("TLS certificate validation disabled - connection vulnerable to MITM attacks")
	}

	rawConn, closed := c.currentConn()
	if closed || rawConn == nil {
		return net.ErrClosed
	}

	// Create TLS configuration with improved error handling
	tlsConfig := &tls.Config{
		InsecureSkipVerify: insecureSkipVerify, // #nosec G402 -- RDP servers commonly use self-signed certificates
		MinVersion:         c.getMinTLSVersion(minTLSVersion),
		MaxVersion:         tls.VersionTLS13,
		ServerName:         c.resolveTLSServerName(rawConn, insecureSkipVerify || customVerify),
	}

	// When skipping validation or using custom verification, allow Go's standard TLS 1.2+ cipher list for compatibility
	if insecureSkipVerify || customVerify {
		tlsConfig.InsecureSkipVerify = true
		tlsConfig.CipherSuites = nil
	} else {
		// Enforce secure TLS 1.2 cipher suites when standard CA verification is enabled
		// (TLS 1.3 cipher suites are managed by crypto/tls and not configurable here).
		tlsConfig.CipherSuites = []uint16{
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
		}
	}

	if customVerify {
		tlsConfig.InsecureSkipVerify = true // #nosec G402 -- verified by VerifyPeerCertificate
		tlsConfig.VerifyPeerCertificate = c.opts.verifyPeer
	}

	tlsConn := tls.Client(wrapReadBuffer(rawConn), tlsConfig)

	// Set handshake timeout to prevent hanging on any net.Conn (including tunneled connections).
	_ = rawConn.SetDeadline(time.Now().Add(30 * time.Second))
	defer func() { _ = rawConn.SetDeadline(time.Time{}) }()

	if err := tlsConn.Handshake(); err != nil {
		if insecureSkipVerify {
			return fmt.Errorf("TLS handshake failed even with validation skipped: %w", err)
		}

		if isTLSCertError(err) {
			return fmt.Errorf("TLS certificate verification failed: %w", err)
		}

		if strings.Contains(err.Error(), "either ServerName or InsecureSkipVerify") {
			return fmt.Errorf("TLS configuration error: %w", err)
		}

		return fmt.Errorf("TLS handshake failed: %w", err)
	}

	// Log TLS connection details
	state := tlsConn.ConnectionState()
	verifyMode := "ca"
	switch {
	case customVerify:
		verifyMode = "custom"
	case insecureSkipVerify:
		verifyMode = "skipped"
	}
	logging.Info("TLS: version=%s cipher=%s serverName=%s verify=%s",
		tlsVersionString(state.Version),
		tls.CipherSuiteName(state.CipherSuite),
		state.ServerName,
		verifyMode)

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

func (c *Client) getServerName() string {
	host := strings.TrimSpace(c.dialHost)
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	if host == "" {
		return ""
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return ""
	}
	if len(host) > 253 { // Maximum hostname length
		return ""
	}
	return host
}

// resolveTLSServerName returns the effective tls.Config.ServerName shared by
// StartTLS and startTLSForNLA. Strict CA mode passes IP literals (without zone)
// for IP SAN verification and never fabricates a synthetic "rdp-server" name.
func (c *Client) resolveTLSServerName(rawConn net.Conn, allowSynthetic bool) string {
	if c.tlsServerName != "" {
		return c.tlsServerName
	}
	if serverName := c.getServerName(); serverName != "" {
		return serverName
	}
	if host := strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(c.dialHost), "]"), "["); host != "" {
		if addr, err := netip.ParseAddr(host); err == nil {
			return addr.WithZone("").String()
		}
		if allowSynthetic {
			return host
		}
	}
	if rawConn != nil {
		if remote := rawConn.RemoteAddr(); remote != nil {
			if host, _, err := net.SplitHostPort(remote.String()); err == nil && host != "" {
				if addr, err := netip.ParseAddr(host); err == nil {
					return addr.WithZone("").String()
				}
				if allowSynthetic {
					return host
				}
			}
		}
	}
	if allowSynthetic {
		return "rdp-server"
	}
	return ""
}

func (c *Client) getMinTLSVersion(version string) uint16 {
	switch version {
	case "1.3":
		return tls.VersionTLS13
	default:
		return tls.VersionTLS12
	}
}

func tlsVersionString(version uint16) string {
	switch version {
	case tls.VersionTLS10:
		return "TLS1.0"
	case tls.VersionTLS11:
		return "TLS1.1"
	case tls.VersionTLS12:
		return "TLS1.2"
	case tls.VersionTLS13:
		return "TLS1.3"
	default:
		return fmt.Sprintf("0x%04x", version)
	}
}
