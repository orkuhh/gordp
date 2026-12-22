package rdp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"time"

	"github.com/orkuhh/gordp/protocol/pdu"
)

// Connect performs the RDP connection sequence including negotiation,
// TLS/NLA setup, licensing, and capabilities exchange.
func (c *Client) Connect() error {
	return c.ConnectContext(context.Background())
}

// ConnectContext dials the transport (when created with New and not yet dialed)
// and performs the RDP connection sequence under ctx's deadline and
// cancellation signal.
func (c *Client) ConnectContext(ctx context.Context) (retErr error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c.initErr != nil {
		return c.initErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	c.connMu.Lock()
	if c.closed {
		c.connMu.Unlock()
		return net.ErrClosed
	}
	if c.connectStarted {
		c.connMu.Unlock()
		return errors.New("rdp: Connect already called")
	}
	c.connectStarted = true
	c.connMu.Unlock()

	if err := c.ensureDialed(ctx); err != nil {
		return err
	}

	unbind := c.bindHandshakeContext(ctx)
	defer func() { unbind(retErr == nil) }()

	var err error
	connectStart := time.Now()

	if err = ctx.Err(); err != nil {
		return err
	}
	phaseStart := time.Now()
	if err = c.connectionInitiation(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("connection initiation: %w", ctx.Err())
		}
		return fmt.Errorf("connection initiation: %w", err)
	}
	negotiationDur := time.Since(phaseStart)

	if err = ctx.Err(); err != nil {
		return err
	}
	phaseStart = time.Now()
	if err = c.basicSettingsExchange(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("basic settings exchange: %w", ctx.Err())
		}
		return fmt.Errorf("basic settings exchange: %w", err)
	}
	settingsDur := time.Since(phaseStart)

	if err = ctx.Err(); err != nil {
		return err
	}
	phaseStart = time.Now()
	if err = c.channelConnection(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("channel connection: %w", ctx.Err())
		}
		return fmt.Errorf("channel connection: %w", err)
	}
	channelsDur := time.Since(phaseStart)

	if err = ctx.Err(); err != nil {
		return err
	}
	phaseStart = time.Now()
	if err = c.secureSettingsExchange(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("secure settings exchange: %w", ctx.Err())
		}
		return fmt.Errorf("secure settings exchange: %w", err)
	}
	secureDur := time.Since(phaseStart)

	if err = ctx.Err(); err != nil {
		return err
	}
	phaseStart = time.Now()
	if err = c.licensing(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("licensing: %w", ctx.Err())
		}
		return fmt.Errorf("licensing: %w", err)
	}
	licensingDur := time.Since(phaseStart)

	if err = ctx.Err(); err != nil {
		return err
	}
	phaseStart = time.Now()
	if err = c.capabilitiesExchange(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("capabilities exchange: %w", ctx.Err())
		}
		return fmt.Errorf("capabilities exchange: %w", err)
	}
	capabilitiesDur := time.Since(phaseStart)

	if err = ctx.Err(); err != nil {
		return err
	}
	phaseStart = time.Now()
	if err = c.connectionFinalization(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("connection finalization: %w", ctx.Err())
		}
		return fmt.Errorf("connection finalization: %w", err)
	}
	finalizationDur := time.Since(phaseStart)

	if err = ctx.Err(); err != nil {
		return err
	}

	// Initialize display control if enabled
	c.mu.RLock()
	dc := c.displayControl
	channelID, hasDRDYNVC := c.channelIDMap["drdynvc"]
	c.mu.RUnlock()
	if dc != nil && hasDRDYNVC {
		// The server opens dynamic channels over DRDYNVC.
		dc.Initialize(channelID)
	}

	// Request a full screen refresh from the server
	if err = c.sendRefreshRect(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("refresh rect: %w", ctx.Err())
		}
		c.logWarn("RDP: Failed to send refresh rect: %v", err)
		// Don't fail the connection if refresh rect fails
	}

	totalTime := time.Since(connectStart)
	c.logInfo("Connection timing: total=%v negotiation=%v settings=%v channels=%v secure=%v licensing=%v capabilities=%v finalization=%v",
		totalTime, negotiationDur, settingsDur, channelsDur,
		secureDur, licensingDur, capabilitiesDur, finalizationDur)

	return nil
}

func (c *Client) ensureDialed(ctx context.Context) error {
	c.connMu.RLock()
	conn := c.conn
	closed := c.closed
	c.connMu.RUnlock()
	if closed {
		return net.ErrClosed
	}
	if conn != nil {
		return nil
	}
	addr := c.dialAddr
	if addr == "" {
		return errors.New("rdp: missing server address")
	}
	dial := c.dialContext
	if dial == nil {
		d := net.Dialer{Timeout: 10 * time.Second}
		dial = d.DialContext
	}
	dialed, err := dial(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("tcp connect: %w", err)
	}
	if tc, ok := dialed.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	c.connMu.Lock()
	if c.closed {
		c.connMu.Unlock()
		_ = dialed.Close()
		return net.ErrClosed
	}
	if c.conn != nil {
		c.connMu.Unlock()
		_ = dialed.Close()
		return errors.New("rdp: connection already established")
	}
	c.conn = dialed
	c.initProtocolLayers()
	c.connMu.Unlock()
	return nil
}

func (c *Client) bindHandshakeContext(ctx context.Context) func(succeeded bool) {
	c.connMu.Lock()
	c.handshakeActive = true
	c.handshakeCanceled = false
	c.connMu.Unlock()

	if ctx.Done() == nil {
		return func(bool) {
			c.connMu.Lock()
			c.handshakeActive = false
			c.handshakeCanceled = false
			conn := c.conn
			closed := c.closed
			if !closed && conn != nil {
				_ = conn.SetDeadline(time.Time{})
			}
			c.connMu.Unlock()
		}
	}

	// Rely solely on context.AfterFunc (never conn.SetDeadline(ctxDeadline))
	// so ctx.Err() is guaranteed non-nil before blocked I/O unblocks.
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		c.connMu.Lock()
		c.handshakeCanceled = true
		conn := c.conn
		closed := c.closed
		if !closed && conn != nil {
			_ = conn.SetDeadline(time.Unix(1, 0))
		}
		c.connMu.Unlock()
	})
	return func(succeeded bool) {
		if !stop() {
			<-done
		}
		c.connMu.Lock()
		canceled := c.handshakeCanceled
		c.handshakeActive = false
		c.handshakeCanceled = false
		conn := c.conn
		closed := c.closed
		if (succeeded || !canceled) && !closed && conn != nil {
			_ = conn.SetDeadline(time.Time{})
		}
		c.connMu.Unlock()
	}
}

// ValidateSelectedProtocol enforces INV-RDP-1: server X.224 SelectedProtocol
// must be a subset of the protocols requested by the client, must never
// downgrade to unencrypted standard RDP (NegotiationProtocolRDP == 0), and
// must select a known TLS/NLA security protocol.
func ValidateSelectedProtocol(requested, selected pdu.NegotiationProtocol) error {
	if requested == pdu.NegotiationProtocolRDP {
		return fmt.Errorf("protocol downgrade rejected: unencrypted standard RDP security is disabled")
	}
	if uint32(selected)&^uint32(requested) != 0 {
		return fmt.Errorf("protocol downgrade rejected: server selected unrequested protocol 0x%x (requested 0x%x)", uint32(selected), uint32(requested))
	}
	if selected == pdu.NegotiationProtocolRDP {
		return fmt.Errorf("protocol downgrade rejected: server attempted downgrade to unencrypted standard RDP")
	}
	switch selected {
	case pdu.NegotiationProtocolSSL, pdu.NegotiationProtocolHybrid:
		return nil
	case pdu.NegotiationProtocolHybridEx, pdu.NegotiationProtocolHybrid | pdu.NegotiationProtocolHybridEx:
		return fmt.Errorf("unsupported security protocol 0x%x: HYBRID_EX (Early User Authorization Result PDU) is not implemented", uint32(selected))
	default:
		return fmt.Errorf("protocol downgrade rejected: unsupported security protocol 0x%x", uint32(selected))
	}
}

func (c *Client) connectionInitiation() error {
	var err error

	// Per MS-RDPBCGR 2.2.1.1.1, when requesting PROTOCOL_HYBRID, PROTOCOL_SSL
	// should also be set because TLS is a prerequisite of CredSSP.
	// When useNLA is set, any server response that does not select Hybrid (NLA)
	// is strictly rejected below so a server or MITM cannot downgrade to TLS.
	// Standard unencrypted RDP (NegotiationProtocolRDP == 0) is strictly forbidden.
	requestedProtocol := c.selectedProtocol
	if c.useNLA {
		requestedProtocol = pdu.NegotiationProtocolSSL | pdu.NegotiationProtocolHybrid
	}
	if requestedProtocol == pdu.NegotiationProtocolRDP {
		return fmt.Errorf("protocol downgrade rejected: unencrypted standard RDP security is disabled")
	}

	req := pdu.ClientConnectionRequest{
		NegotiationRequest: pdu.NegotiationRequest{
			RequestedProtocols: requestedProtocol,
		},
	}

	var (
		resp pdu.ServerConnectionConfirm
		wire io.Reader
	)

	sent := time.Now()
	if wire, err = c.x224Layer.Connect(req.Serialize()); err != nil {
		return err
	}
	c.rtt = time.Since(sent)

	if err = resp.Deserialize(wire); err != nil {
		return err
	}

	if resp.Type.IsFailure() {
		failureCode := resp.FailureCode()

		// Provide helpful error messages
		switch failureCode {
		case pdu.NegotiationFailureCodeHybridRequired:
			return errors.New("server requires Network Level Authentication (NLA/CredSSP)")
		case pdu.NegotiationFailureCodeSSLRequired:
			return fmt.Errorf("server requires SSL/TLS but negotiation failed")
		case pdu.NegotiationFailureCodeSSLWithUserAuthRequired:
			return fmt.Errorf("server requires SSL with user authentication")
		default:
			return fmt.Errorf("negotiation failure: %s (code=%d)", failureCode.String(), uint32(failureCode))
		}
	}

	c.serverNegotiationFlags = resp.Flags

	selectedProto := resp.SelectedProtocol()
	if err := ValidateSelectedProtocol(requestedProtocol, selectedProto); err != nil {
		return err
	}
	if c.useNLA && !selectedProto.IsHybrid() {
		return fmt.Errorf("protocol downgrade rejected: NLA requested but server selected 0x%x", uint32(selectedProto))
	}

	// Update selectedProtocol to what the server actually chose
	c.selectedProtocol = selectedProto

	// Log the selected security protocol
	var protoName string
	switch {
	case selectedProto.IsHybrid():
		protoName = "NLA/CredSSP"
	case selectedProto.IsSSL():
		protoName = "TLS"
	default:
		protoName = fmt.Sprintf("unknown(0x%x)", uint32(selectedProto))
	}
	c.logInfo("Security: protocol=%s", protoName)

	// Handle Hybrid (NLA) protocol
	if selectedProto.IsHybrid() {
		return c.StartNLA()
	}

	// Handle SSL protocol
	if selectedProto.IsSSL() {
		return c.StartTLS()
	}

	return ErrUnsupportedRequestedProtocol
}

func (c *Client) basicSettingsExchange() error {
	clientUserDataSet := pdu.NewClientUserDataSet(uint32(c.selectedProtocol), c.desktopWidth, c.desktopHeight, c.colorDepth, c.channels)
	core := clientUserDataSet.ClientCoreData
	core.KeyboardLayout = c.opts.layout()
	core.DesktopScaleFactor, core.DeviceScaleFactor = c.opts.scale()
	// The connection's type picks what the session carries (MS-RDPBCGR
	// 2.2.1.3.2). A server a round trip of a few milliseconds away is on
	// the local network, and gets all it can send; one farther is for the
	// server to measure (2.2.14), and it sends what the link can take.
	core.EarlyCapabilityFlags |= pdu.ECFValidConnectionType | pdu.ECFSupportSkipChannelJoin | c.earlyGraphicsFlag()
	if c.rtt < lanRTT {
		core.ConnectionType = connectionTypeLAN
	} else {
		core.ConnectionType = connectionTypeAutodetect
		core.EarlyCapabilityFlags |= pdu.ECFSupportNetCharAutodetect
	}
	c.logInfo("Connection: round trip %v, type %d", c.rtt, core.ConnectionType)
	if c.opts.console {
		// REDIRECTION_SUPPORTED, REDIRECTED_SESSIONID_FIELD_VALID and
		// redirection version 4, with session 0 (MS-RDPBCGR 2.2.1.3.5).
		clientUserDataSet.ClientClusterData = &pdu.ClientClusterData{Flags: 0x01 | 0x02 | 0x03<<2}
	}

	type splitConnect interface {
		SendConnectInitial(userData []byte) error
		ReceiveConnectResponse() (io.Reader, error)
	}
	if mcsConn, ok := c.mcsLayer.(splitConnect); ok && c.selectedProtocol.IsHybrid() {
		// A server refusing the NLA credentials answers the MCS Connect
		// Initial with a TSRequest (a DER SEQUENCE) instead of TPKT.
		if err := mcsConn.SendConnectInitial(clientUserDataSet.Serialize()); err != nil {
			return err
		}
		c.connMu.RLock()
		br := c.buffReader
		c.connMu.RUnlock()
		if br != nil {
			if b, err := br.Peek(1); err == nil && b[0] == 0x30 {
				return readTSRequestError(br)
			}
		}
		wire, err := mcsConn.ReceiveConnectResponse()
		if err != nil {
			return err
		}
		return c.readServerUserData(wire)
	}

	wire, err := c.mcsLayer.Connect(clientUserDataSet.Serialize())
	if err != nil {
		return err
	}
	return c.readServerUserData(wire)
}

func (c *Client) readServerUserData(wire io.Reader) error {
	var serverUserData pdu.ServerUserData
	if err := serverUserData.Deserialize(wire); err != nil {
		return err
	}

	if serverUserData.ServerNetworkData == nil {
		return errors.New("server user data missing ServerNetworkData")
	}
	c.initChannels(serverUserData.ServerNetworkData)

	// RNS_UD_SC_SKIP_CHANNELJOIN_SUPPORTED = 0x00000008 (MS-RDPBCGR 2.2.1.4.2):
	// both client (0x0800) and server (0x0008) must advertise it to skip MCS ChannelJoin RTT.
	c.skipChannelJoin = serverUserData.ServerCoreData != nil &&
		serverUserData.ServerCoreData.EarlyCapabilityFlags&0x00000008 != 0

	return nil
}

func (c *Client) initChannels(serverNetworkData *pdu.ServerNetworkData) {
	c.mu.Lock()
	if c.channelIDMap == nil {
		c.channelIDMap = make(map[string]uint16)
	}

	for i, channelName := range c.channels {
		if i < len(serverNetworkData.ChannelIdArray) {
			c.channelIDMap[channelName] = serverNetworkData.ChannelIdArray[i]
		}
	}

	c.channelIDMap["global"] = serverNetworkData.MCSChannelId
	c.rebuildStaticByID()
	c.mu.Unlock()
}

func (c *Client) channelConnection() error {
	err := c.mcsLayer.ErectDomain()
	if err != nil {
		return err
	}

	userID, err := c.mcsLayer.AttachUser()
	if err != nil {
		return err
	}

	c.mu.Lock()
	c.userID = userID
	if c.channelIDMap == nil {
		c.channelIDMap = make(map[string]uint16)
	}
	c.channelIDMap["user"] = userID
	skipJoin := c.skipChannelJoin
	chMap := maps.Clone(c.channelIDMap)
	c.mu.Unlock()

	if skipJoin {
		return nil
	}

	err = c.mcsLayer.JoinChannels(userID, chMap)
	if err != nil {
		return err
	}

	return nil
}

func (c *Client) secureSettingsExchange() error {
	domain, user := c.parseDomainUser()
	clientInfoPDU := pdu.NewClientInfo(domain, user, c.password)
	clientInfoPDU.InfoPacket.ExtraInfo.PerformanceFlags = c.opts.performance
	// Bulk compression, MPPC with a 64 KB history (MS-RDPBCGR 3.1.8): the
	// server compresses what it sends, the screen's updates most.
	clientInfoPDU.InfoPacket.Flags |= pdu.InfoFlagCompression | pdu.InfoFlag(pdu.CompressionType64K<<9)

	// Per MS-RDPBCGR 2.2.1.11.1.1: security header MUST NOT be present when Enhanced RDP Security (TLS) is in effect
	useEnhancedSecurity := c.selectedProtocol.IsSSL() || c.selectedProtocol.IsHybrid()
	data := clientInfoPDU.Serialize(useEnhancedSecurity)

	c.mu.RLock()
	userID := c.userID
	globalCh := c.channelIDMap["global"]
	c.mu.RUnlock()
	if err := c.mcsLayer.Send(userID, globalCh, data); err != nil {
		return fmt.Errorf("client info: %w", err)
	}

	return nil
}
