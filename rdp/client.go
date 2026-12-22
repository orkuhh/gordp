// Package rdp implements a Remote Desktop Protocol client supporting RDP 5+
// with NLA authentication, bitmap updates, and virtual channels.
package rdp

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orkuhh/gordp/logging"
	"github.com/orkuhh/gordp/protocol/fastpath"
	"github.com/orkuhh/gordp/protocol/mcs"
	"github.com/orkuhh/gordp/protocol/mppc"
	"github.com/orkuhh/gordp/protocol/pdu"
	"github.com/orkuhh/gordp/protocol/tpkt"
	"github.com/orkuhh/gordp/protocol/x224"
)

// Client represents an RDP client connection to a remote desktop server.
type Client struct {
	mu          sync.RWMutex
	connMu      sync.RWMutex
	writeMu     sync.Mutex
	chanWriteMu sync.Mutex
	closed      bool

	conn       net.Conn
	buffReader *bufio.Reader
	tpktLayer  *tpkt.Protocol
	x224Layer  *x224.Protocol
	mcsLayer   mcs.MCSLayer
	fastPath   *fastpath.Protocol

	domain   string
	username string
	password string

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
	bytesIn atomic.Int64
	ad      autodetect
	rtt     time.Duration // the connection request's round trip
	// bulk decompresses the updates, fast-path and slow-path, which share
	// a history; channelBulk the virtual channels', which have their own.
	bulk, channelBulk mppc.Decompressor

	// NLA configuration
	useNLA bool

	// Audio handler
	audioHandler *AudioHandler

	// Display control handler for dynamic resize
	displayControl *DisplayControlHandler
	// graphics is the graphics pipeline, when the client takes it.
	graphics *graphics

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
		dialHost:          host,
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
	c.buffReader = c.newReader()
	c.tpktLayer = tpkt.New(c)
	c.x224Layer = x224.New(c.tpktLayer)
	c.mcsLayer = mcs.New(c.x224Layer)
	c.fastPath = fastpath.New(c)
	return c, nil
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
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, ch := range c.channels {
		if ch == "drdynvc" {
			return
		}
	}
	dc := NewDisplayControlHandler(c)
	c.displayControl = dc
	c.addChannelLocked("drdynvc", func(data []byte) {
		if err := dc.HandleDRDYNVC(data); err != nil {
			logging.Debug("DRDYNVC: %v", err)
		}
	})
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
