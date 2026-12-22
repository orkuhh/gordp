package rdp

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"

	"github.com/orkuhh/gordp/logging"
)

// DialContextFunc dials a network connection for Client.ConnectContext.
type DialContextFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Option configures a Client created with New before ConnectContext is called.
type Option func(*Client)

// WithDialContext sets a custom transport dialer used by ConnectContext.
func WithDialContext(fn DialContextFunc) Option {
	return func(c *Client) { c.dialContext = fn }
}

// WithUseNLA enables or disables Network Level Authentication (CredSSP/NLA).
func WithUseNLA(enable bool) Option {
	return func(c *Client) { c.SetUseNLA(enable) }
}

// WithChannelBinding enables or disables NTLM Extended Protection for
// Authentication (EPA) tls-server-end-point channel bindings during NLA.
func WithChannelBinding(enable bool) Option {
	return func(c *Client) { c.SetChannelBinding(enable) }
}

// WithTLSConfig sets TLS certificate validation behavior and optional SNI name.
func WithTLSConfig(skipValidation bool, serverName string) Option {
	return func(c *Client) { c.SetTLSConfig(skipValidation, serverName) }
}

// WithCertificateCheck installs a custom server certificate verifier replacing
// default CA chain validation during TLS handshakes.
func WithCertificateCheck(fn func(*x509.Certificate) error) Option {
	return func(c *Client) { c.SetCertificateCheck(fn) }
}

// WithDomain sets the authentication domain used when the username does not
// already specify DOMAIN\user or user@domain.
func WithDomain(domain string) Option {
	return func(c *Client) { c.SetDomain(domain) }
}

// WithWorkstation sets the workstation name advertised in NTLMv2 messages.
func WithWorkstation(name string) Option {
	return func(c *Client) { c.SetWorkstation(name) }
}

// WithScale sets the desktop and device scale factors (see SetScale).
func WithScale(desktopScale, deviceScale uint32) Option {
	return func(c *Client) { c.SetScale(desktopScale, deviceScale) }
}

// WithKeyboardLayout sets the Windows input locale identifier (see
// SetKeyboardLayout).
func WithKeyboardLayout(layout uint32) Option {
	return func(c *Client) { c.SetKeyboardLayout(layout) }
}

// WithPerformanceFlags sets the extended client info performanceFlags (see
// SetPerformanceFlags).
func WithPerformanceFlags(flags uint32) Option {
	return func(c *Client) { c.SetPerformanceFlags(flags) }
}

// WithConsoleSession controls whether the client connects to the console/admin
// session (session 0).
func WithConsoleSession(enable bool) Option {
	return func(c *Client) { c.SetConsoleSession(enable) }
}

// WithEnableRFX enables or disables RemoteFX-Image codec negotiation.
func WithEnableRFX(enable bool) Option {
	return func(c *Client) { c.SetEnableRFX(enable) }
}

// WithLogger installs a per-client structured *slog.Logger.
func WithLogger(l *slog.Logger) Option {
	return func(c *Client) { c.SetLogger(l) }
}

// WithDisplayControl enables the DRDYNVC-backed MS-RDPEDISP display control
// channel.
func WithDisplayControl() Option {
	return func(c *Client) { c.EnableDisplayControl() }
}

// WithAudio enables RDPSND audio redirection.
func WithAudio() Option {
	return func(c *Client) { c.EnableAudio() }
}

// WithGraphics enables the MS-RDPEGFX graphics pipeline and automatically
// ensures DRDYNVC is initialized.
func WithGraphics(h GraphicsHandler) Option {
	return func(c *Client) { c.EnableGraphics(h) }
}

// WithChannel registers a custom static virtual channel before connecting.
func WithChannel(name string, handle func([]byte)) Option {
	return func(c *Client) { c.AddChannel(name, handle) }
}

// WithDynamicChannel registers a custom DRDYNVC dynamic virtual channel before
// connecting. Any validation error is surfaced by ConnectContext.
func WithDynamicChannel(name string, h DynamicChannelHandler) Option {
	return func(c *Client) {
		if err := c.AddDynamicChannel(name, h); err != nil && c.initErr == nil {
			c.initErr = err
		}
	}
}

// WithNetMetricsCallback installs a callback invoked (without holding internal
// locks) whenever the server reports updated auto-detect network metrics.
func WithNetMetricsCallback(fn func(NetMetrics)) Option {
	return func(c *Client) {
		c.mu.Lock()
		c.onNetMetrics = fn
		c.mu.Unlock()
	}
}

// SetDomain sets the authentication domain used when the username does not
// already include DOMAIN\user or user@domain.
func (c *Client) SetDomain(domain string) {
	c.mu.Lock()
	c.domain = domain
	c.mu.Unlock()
}

// SetWorkstation sets the workstation name advertised in NTLMv2 messages.
func (c *Client) SetWorkstation(name string) {
	c.mu.Lock()
	c.workstation = name
	c.mu.Unlock()
}

// SetChannelBinding enables or disables NTLM EPA tls-server-end-point channel
// bindings during StartNLA.
func (c *Client) SetChannelBinding(enable bool) {
	c.mu.Lock()
	c.useChannelBinding = enable
	c.mu.Unlock()
}

// SetLogger installs a per-client structured logger. Passing nil falls back to
// the package-level logger in github.com/orkuhh/gordp/logging.
func (c *Client) SetLogger(l *slog.Logger) {
	c.logger.Store(l)
}

func (c *Client) debugEnabled() bool {
	if c != nil {
		if l := c.logger.Load(); l != nil {
			return l.Enabled(context.Background(), slog.LevelDebug)
		}
	}
	return logging.DebugEnabled()
}

func (c *Client) logDebug(format string, args ...any) {
	if c != nil {
		if l := c.logger.Load(); l != nil {
			if !l.Enabled(context.Background(), slog.LevelDebug) {
				return
			}
			l.Debug(fmt.Sprintf(format, args...))
			return
		}
	}
	logging.Debug(format, args...)
}

func (c *Client) logInfo(format string, args ...any) {
	if c != nil {
		if l := c.logger.Load(); l != nil {
			if !l.Enabled(context.Background(), slog.LevelInfo) {
				return
			}
			l.Info(fmt.Sprintf(format, args...))
			return
		}
	}
	logging.Info(format, args...)
}

func (c *Client) logWarn(format string, args ...any) {
	if c != nil {
		if l := c.logger.Load(); l != nil {
			if !l.Enabled(context.Background(), slog.LevelWarn) {
				return
			}
			l.Warn(fmt.Sprintf(format, args...))
			return
		}
	}
	logging.Warn(format, args...)
}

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
