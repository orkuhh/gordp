package rdp

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/orkuhh/gordp/logging"
)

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
	serverName := c.tlsServerName
	minTLSVersion := "1.2" // default

	// The app's own certificate check replaces chain validation (most RDP
	// servers use self-signed certs); keep TLS 1.2+ enabled and don't emit
	// a false MITM warning.
	customVerify := c.opts.verifyCert != nil
	if customVerify {
		insecureSkipVerify = false
	}

	if serverName == "" {
		serverName = c.getServerName()
	}

	// Enforce TLS >= 1.2 strictly even when custom TOFU verification or
	// skipTLSValidation is active (never fall back to TLS 1.0/1.1).
	if insecureSkipVerify {
		logging.Warn("TLS certificate validation disabled - connection vulnerable to MITM attacks")
	}

	// Create TLS configuration with improved error handling
	tlsConfig := &tls.Config{
		InsecureSkipVerify: insecureSkipVerify, // #nosec G402 -- RDP servers commonly use self-signed certificates
		MinVersion:         c.getMinTLSVersion(minTLSVersion),
		MaxVersion:         tls.VersionTLS13,
		ServerName:         serverName,
	}

	c.connMu.RLock()
	rawConn := c.conn
	closed := c.closed
	c.connMu.RUnlock()
	if closed || rawConn == nil {
		return net.ErrClosed
	}

	// When skipping validation or using custom verification, ensure we still set an SNI value
	if (tlsConfig.InsecureSkipVerify || customVerify) && tlsConfig.ServerName == "" {
		// Try to extract hostname from the connection address
		if remote := rawConn.RemoteAddr(); remote != nil {
			remoteAddr := remote.String()
			host, _, err := net.SplitHostPort(remoteAddr)
			if err == nil && host != "" {
				tlsConfig.ServerName = host
			}
		}
		// If still no ServerName, use a generic one to satisfy TLS requirements
		if tlsConfig.ServerName == "" {
			tlsConfig.ServerName = "rdp-server"
		}
	}

	// When skipping validation or using custom verification, allow Go's standard TLS 1.2+ cipher list for compatibility
	if insecureSkipVerify || customVerify {
		tlsConfig.InsecureSkipVerify = true
		tlsConfig.CipherSuites = nil
	} else {
		// Enforce secure cipher suites when standard CA verification is enabled
		tlsConfig.CipherSuites = []uint16{
			tls.TLS_AES_128_GCM_SHA256,
			tls.TLS_AES_256_GCM_SHA384,
			tls.TLS_CHACHA20_POLY1305_SHA256,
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

	if err := tlsConn.Handshake(); err != nil {
		_ = rawConn.SetDeadline(time.Time{})
		// Provide more specific error messages
		if insecureSkipVerify {
			return fmt.Errorf("TLS handshake failed even with validation skipped: %w", err)
		}

		// Suggest skipping validation for common certificate issues
		if strings.Contains(err.Error(), "certificate") || strings.Contains(err.Error(), "x509") {
			return fmt.Errorf("TLS certificate verification failed: %w. Consider using -tls-skip-verify for development environments", err)
		}

		// Handle the specific case where ServerName is missing
		if strings.Contains(err.Error(), "either ServerName or InsecureSkipVerify") {
			return fmt.Errorf("TLS configuration error: %w. When using IP addresses, either specify -tls-server-name or use -tls-skip-verify", err)
		}

		return fmt.Errorf("TLS handshake failed: %w", err)
	}

	// Clear any deadlines set for the handshake
	_ = rawConn.SetDeadline(time.Time{})

	// Log TLS connection details
	state := tlsConn.ConnectionState()
	logging.Info("TLS: version=%s cipher=%s serverName=%s verified=%v",
		tlsVersionString(state.Version),
		tls.CipherSuiteName(state.CipherSuite),
		state.ServerName,
		!insecureSkipVerify)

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
	c.connMu.RLock()
	conn := c.conn
	c.connMu.RUnlock()
	if conn == nil {
		return ""
	}

	remote := conn.RemoteAddr()
	if remote == nil {
		return ""
	}
	remoteAddr := remote.String()
	if remoteAddr == "" {
		return ""
	}

	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		// Fallback to extracting from hostname if available
		parts := strings.Split(remoteAddr, ":")
		if len(parts) > 0 {
			host = parts[0]
		} else {
			return ""
		}
	}

	// Clean up the hostname
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}

	// For IP addresses, we might not want to verify the hostname anyway
	// Return empty to let Go use the IP directly
	if net.ParseIP(host) != nil {
		return ""
	}

	// Validate hostname format
	if len(host) > 253 { // Maximum hostname length
		return ""
	}

	return host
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
