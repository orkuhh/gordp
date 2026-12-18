package rdp

import (
	"crypto/x509"
	"errors"
)

// LastErrorInfo is the last reason the server gave for ending the
// session (MS-RDPBCGR 2.2.5.1.1, ERRINFO_*), 0 for none. A server ending
// it sends one before closing the connection.
func (c *Client) LastErrorInfo() uint32 { return c.lastErrorInfo.Load() }

// sessionOptions are settings of the client's session that Connect sends:
// the keyboard layout, the display's scale and the check of the server's
// certificate. They're set before Connect.
type sessionOptions struct {
	keyboardLayout uint32
	desktopScale   uint32
	deviceScale    uint32
	verifyCert     func(*x509.Certificate) error
	performance    uint32
	console        bool
}

// SetPerformanceFlags sets the extended client info's performanceFlags
// (MS-RDPBCGR 2.2.1.11.1.1.1, PERF_*): what the session leaves out to
// save bandwidth, and font smoothing and composition.
func (c *Client) SetPerformanceFlags(flags uint32) { c.opts.performance = flags }

// SetConsoleSession signs in to the console session, as mstsc /admin
// does: the client's cluster data names session 0.
func (c *Client) SetConsoleSession(console bool) { c.opts.console = console }

// SetKeyboardLayout sets the keyboard layout the session takes, a Windows
// input locale identifier such as 0x0415 for Polish (MS-RDPBCGR
// 2.2.1.3.2): the server turns the scan codes the client sends into
// characters by it. 0 is US English.
func (c *Client) SetKeyboardLayout(layout uint32) { c.opts.keyboardLayout = layout }

// SetScale sets the display's scale: desktop is the scale in percent
// (100 to 500) and device the matching device scale (100, 140 or 180),
// as MS-RDPEDISP's monitor layout takes them. Zero leaves 100%.
func (c *Client) SetScale(desktop, device uint32) {
	c.opts.desktopScale, c.opts.deviceScale = desktop, device
}

// SetCertificateCheck has the TLS handshake accept the server's
// certificate only when check returns nil, in place of the chain
// validation that self-signed RDP servers fail. It runs before any
// credential is sent.
func (c *Client) SetCertificateCheck(check func(*x509.Certificate) error) {
	c.opts.verifyCert = check
}

func (o sessionOptions) layout() uint32 {
	if o.keyboardLayout == 0 {
		return 0x0409
	}
	return o.keyboardLayout
}

func (o sessionOptions) scale() (desktop, device uint32) {
	if o.desktopScale < 100 || o.desktopScale > 500 {
		return 100, 100
	}
	device = o.deviceScale
	if device != 100 && device != 140 && device != 180 {
		device = 100
	}
	return o.desktopScale, device
}

// verifyPeer is the TLS config's VerifyPeerCertificate for the check.
func (o sessionOptions) verifyPeer(raw [][]byte, _ [][]*x509.Certificate) error {
	if len(raw) == 0 {
		return errors.New("the server sent no certificate")
	}
	cert, err := x509.ParseCertificate(raw[0])
	if err != nil {
		return err
	}
	return o.verifyCert(cert)
}
