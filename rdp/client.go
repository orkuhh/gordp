// Package rdp implements a Remote Desktop Protocol client supporting RDP 5+
// with NLA authentication, bitmap updates, and virtual channels.
package rdp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orkuhh/gordp/protocol/fastpath"
	"github.com/orkuhh/gordp/protocol/mcs"
	"github.com/orkuhh/gordp/protocol/mppc"
	"github.com/orkuhh/gordp/protocol/pdu"
	"github.com/orkuhh/gordp/protocol/tpkt"
	"github.com/orkuhh/gordp/protocol/x224"
)

// Client represents an RDP client connection to a remote desktop server.
type Client struct {
	mu                sync.RWMutex
	connMu            sync.RWMutex
	writeMu           sync.Mutex
	chanWriteMu       sync.Mutex
	closed            bool
	connectStarted    bool
	handshakeActive   bool
	handshakeCanceled bool
	readCtxActive     bool
	// readCtxDepth counts active cancellable ReadUpdate calls. It mirrors
	// readCtxActive for production callers without a connMu write on the hot
	// path; readCtxActive remains honored for direct/test use.
	readCtxDepth atomic.Int32
	// readDeadlineGen scopes past-deadline clears to the latest cancellation
	// callback that installed one; guarded by connMu.
	readDeadlineGen uint64
	// readWatch caches the context.AfterFunc registration for ReadUpdate's
	// current cancellation context after a 2-hit promotion; readWatchMu
	// serializes only swaps/clears. One-shot contexts run on a reusable
	// uncached watcher instead of lingering in the cache.
	readWatchMu    sync.Mutex
	readWatch      atomic.Pointer[readCtxWatcher]
	lastReadDoneCh <-chan struct{} // guarded by readWatchMu
	uncachedBusy   atomic.Bool
	uncachedWatch  readCtxWatcher

	conn       net.Conn
	buffReader *bufio.Reader
	tpktLayer  *tpkt.Protocol
	x224Layer  *x224.Protocol
	mcsLayer   mcs.MCSLayer
	fastPath   *fastpath.Protocol

	domain      string
	workstation string
	username    string
	password    string

	dialContext DialContextFunc
	dialAddr    string
	initErr     error
	logger      atomic.Pointer[slog.Logger]

	desktopWidth, desktopHeight uint16
	colorDepth                  int

	serverCapabilitySets []pdu.CapabilitySet

	selectedProtocol       pdu.NegotiationProtocol
	serverNegotiationFlags pdu.NegotiationResponseFlag
	channels               []string
	channelIDMap           map[string]uint16
	skipChannelJoin        bool
	shareID                uint32
	userID                 uint16

	// TLS configuration
	dialHost          string
	skipTLSValidation bool
	tlsServerName     string
	opts              sessionOptions
	lastErrorInfo     atomic.Uint32
	// bytesIn counts what the client read, and ad is the bandwidth
	// measurement under way (auto-detection).
	bytesIn      atomic.Int64
	ad           autodetect
	netMetrics   NetMetrics
	onNetMetrics func(NetMetrics)
	rtt          time.Duration // the connection request's round trip
	// bulk decompresses the updates, fast-path and slow-path, which share
	// a history; channelBulk the virtual channels', which have their own.
	bulk, channelBulk mppc.Decompressor

	// NLA configuration
	useNLA            bool
	useChannelBinding bool

	// Audio handler
	audioHandler *AudioHandler

	// Display control handler for dynamic resize
	displayControl *DisplayControlHandler
	// graphics is the graphics pipeline, when the client takes it.
	graphics *graphics
	// dynChannels maps custom DRDYNVC dynamic channel names to handlers.
	dynChannels map[string]DynamicChannelHandler

	// RemoteFX-Image support
	enableRFX bool

	// Static virtual channels the client opened, by name and MCS channel ID
	staticChannels    map[string]*staticChannel
	staticByID        map[uint16]*staticChannel
	rdpsndCh          atomic.Uint32 // cached MCS channel ID for rdpsnd (0 when unset)
	serverVCChunkSize int           // negotiated client->server static VC chunk size (default 1600)

	// Reusable write-path scratch buffers (guarded by writeMu / chanWriteMu)
	inputTxBuf   [256]byte
	channelTxBuf []byte

	// Reusable read-path scratch buffers (reader goroutine only; capped at 256 KiB)
	fpOutBuf   []byte
	slowOutBuf []byte
	slowFPBuf  []byte

	rxUpdate Update
}

const (
	readBufferSize = 64 * 1024

	// MaxFramebufferWidth and MaxFramebufferHeight cap primary RDP framebuffer dimensions.
	MaxFramebufferWidth  = 8192
	MaxFramebufferHeight = 8192
	// MaxFramebufferBytes caps primary RDP RGBA32 framebuffer allocations at 256 MiB.
	MaxFramebufferBytes = 256 << 20
)

// ValidateFramebufferDimensions validates desktop dimensions against non-zero,
// 8192x8192 side caps, and the 256 MiB RGBA32 budget without integer overflow.
func ValidateFramebufferDimensions(width, height int) (int, error) {
	if width <= 0 || height <= 0 || width > MaxFramebufferWidth || height > MaxFramebufferHeight {
		return 0, fmt.Errorf("framebuffer dimensions %dx%d out of bounds (1..=%d x 1..=%d)",
			width, height, MaxFramebufferWidth, MaxFramebufferHeight)
	}
	n := int64(width) * int64(height) * 4
	if n <= 0 || n > MaxFramebufferBytes {
		return 0, fmt.Errorf("framebuffer byte size %d exceeds %d byte budget", n, MaxFramebufferBytes)
	}
	return int(n), nil
}

func (c *Client) currentConn() (net.Conn, bool) {
	c.connMu.RLock()
	conn := c.conn
	closed := c.closed
	c.connMu.RUnlock()
	return conn, closed
}

// normalizeRDPAddr ensures hostname has a port, handling bare IPv4, hostnames,
// bare IPv6 literals ("::1"), and bracketed host:port ("[::1]:3389").
// It returns the dial address and the bare host without port or brackets.
func normalizeRDPAddr(hostname string) (addr, host string) {
	if h, p, err := net.SplitHostPort(hostname); err == nil {
		if p == "" {
			return net.JoinHostPort(h, "3389"), h
		}
		return net.JoinHostPort(h, p), h
	}
	host = strings.TrimPrefix(strings.TrimSuffix(hostname, "]"), "[")
	return net.JoinHostPort(host, "3389"), host
}

// New creates an RDP client configured with opts without dialing yet.
// Call ConnectContext (or Connect) to dial and perform the RDP handshake.
// Validation errors from addr, desktop dimensions, or options are surfaced by
// ConnectContext.
func New(addr, user, password string, width, height, colorDepth int, opts ...Option) *Client {
	c := &Client{
		username:         user,
		password:         password,
		colorDepth:       colorDepth,
		selectedProtocol: pdu.NegotiationProtocolSSL,
	}
	if strings.TrimSpace(addr) == "" {
		c.initErr = errors.New("rdp: empty server address")
	} else {
		c.dialAddr, c.dialHost = normalizeRDPAddr(addr)
	}
	if _, err := ValidateFramebufferDimensions(width, height); err != nil {
		if c.initErr == nil {
			c.initErr = err
		}
	} else {
		c.desktopWidth = uint16(width)   // #nosec G115 -- validated 1..=8192
		c.desktopHeight = uint16(height) // #nosec G115 -- validated 1..=8192
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// NewClientWithDialContext creates a new RDP client using a caller-supplied TCP dialer.
func NewClientWithDialContext(
	ctx context.Context,
	dialContext func(ctx context.Context, network, address string) (net.Conn, error),
	hostname, username, password string,
	desktopWidth, desktopHeight int,
	colorDepth int,
) (*Client, error) {
	if _, err := ValidateFramebufferDimensions(desktopWidth, desktopHeight); err != nil {
		return nil, err
	}
	addr, host := normalizeRDPAddr(hostname)
	if dialContext == nil {
		return nil, fmt.Errorf("tcp connect: missing dialer")
	}
	c := &Client{
		domain:            "",
		username:          username,
		password:          password,
		desktopWidth:      uint16(desktopWidth),  // #nosec G115 -- validated 1..=8192
		desktopHeight:     uint16(desktopHeight), // #nosec G115 -- validated 1..=8192
		colorDepth:        colorDepth,
		selectedProtocol:  pdu.NegotiationProtocolSSL,
		dialAddr:          addr,
		dialHost:          host,
		dialContext:       dialContext,
		skipTLSValidation: false,
		tlsServerName:     "",
	}
	var err error
	c.conn, err = dialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("tcp connect: %w", err)
	}
	if tc, ok := c.conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	c.initProtocolLayers()
	return c, nil
}

func (c *Client) initProtocolLayers() {
	c.buffReader = c.newReaderFor(c.conn)
	c.tpktLayer = tpkt.New(c)
	c.x224Layer = x224.New(c.tpktLayer)
	c.mcsLayer = mcs.New(c.x224Layer)
	c.fastPath = fastpath.New(c)
}

func (c *Client) applyPhaseDeadline(conn net.Conn, timeout time.Duration) func() {
	c.connMu.Lock()
	if c.closed || conn == nil {
		c.connMu.Unlock()
		return func() {}
	}
	if c.handshakeCanceled {
		_ = conn.SetDeadline(time.Unix(1, 0))
		c.connMu.Unlock()
		return func() {
			c.connMu.Lock()
			if !c.closed && c.handshakeCanceled {
				_ = conn.SetDeadline(time.Unix(1, 0))
			}
			c.connMu.Unlock()
		}
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	c.connMu.Unlock()
	return func() {
		c.connMu.Lock()
		if !c.closed {
			if c.handshakeCanceled {
				_ = conn.SetDeadline(time.Unix(1, 0))
			} else {
				_ = conn.SetDeadline(time.Time{})
			}
		}
		c.connMu.Unlock()
	}
}

func (c *Client) applyFinalizationDeadline(conn net.Conn, timeout time.Duration) func() {
	c.connMu.Lock()
	if c.closed || conn == nil {
		c.connMu.Unlock()
		return func() {}
	}
	if c.handshakeActive {
		c.connMu.Unlock()
		return c.applyPhaseDeadline(conn, timeout)
	}
	if c.readCtxActive || c.readCtxDepth.Load() > 0 {
		c.connMu.Unlock()
		return func() {}
	}
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	c.connMu.Unlock()
	return func() {
		c.connMu.Lock()
		if !c.closed && !c.readCtxActive && c.readCtxDepth.Load() == 0 {
			_ = conn.SetReadDeadline(time.Time{})
		}
		c.connMu.Unlock()
	}
}

// SetTLSConfig allows setting TLS configuration for the RDP client
func (c *Client) SetTLSConfig(skipValidation bool, serverName string) {
	c.skipTLSValidation = skipValidation
	c.tlsServerName = serverName
}

// SetUseNLA enables or disables Network Level Authentication
func (c *Client) SetUseNLA(useNLA bool) {
	c.useNLA = useNLA
	if useNLA {
		c.selectedProtocol = pdu.NegotiationProtocolHybrid
	} else {
		c.selectedProtocol = pdu.NegotiationProtocolSSL
	}
}

// SetEnableRFX enables or disables RemoteFX-Image codec negotiation
func (c *Client) SetEnableRFX(enable bool) {
	c.enableRFX = enable
}

// Update represents an RDP screen update that can be sent to a client.
// This provides a public interface without exposing internal protocol details.
type Update struct {
	Data []byte
	// Reactivated is set, with no data, when the server reactivated the
	// session, as after a resize; DesktopSize has its new size.
	Reactivated bool
}

// DesktopSize is the size of the remote desktop, as the server last set it.
func (c *Client) DesktopSize() (int, int) {
	c.mu.RLock()
	w, h := int(c.desktopWidth), int(c.desktopHeight)
	c.mu.RUnlock()
	return w, h
}

// EnableDisplayControl enables dynamic display resize support.
// This adds the DRDYNVC channel which is required for display control.
func (c *Client) EnableDisplayControl() {
	c.ensureDisplayControl()
}

func (c *Client) ensureDisplayControl() *DisplayControlHandler {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.displayControl != nil {
		return c.displayControl
	}
	dc := NewDisplayControlHandler(c)
	c.displayControl = dc
	c.addChannelLocked("drdynvc", func(data []byte) {
		if err := dc.HandleDRDYNVC(data); err != nil {
			c.logDebug("DRDYNVC: %v", err)
		}
	})
	return dc
}

func (c *Client) getDynamicChannel(name string) (DynamicChannelHandler, bool) {
	c.mu.RLock()
	h, ok := c.dynChannels[name]
	c.mu.RUnlock()
	return h, ok
}

// RequestResize requests a display resize via the display control channel.
// Returns an error if display control is not available or dimensions are invalid.
func (c *Client) RequestResize(width, height int) error {
	if width <= 0 || height <= 0 || int64(width) > math.MaxUint32 || int64(height) > math.MaxUint32 {
		return fmt.Errorf("invalid resize dimensions %dx%d: width and height must be positive", width, height)
	}
	c.mu.RLock()
	dc := c.displayControl
	c.mu.RUnlock()
	if dc == nil {
		return fmt.Errorf("display control not enabled")
	}
	return dc.RequestResize(uint32(width), uint32(height)) // #nosec G115 -- validated 1..=MaxUint32
}
