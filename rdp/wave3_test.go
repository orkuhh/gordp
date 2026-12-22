package rdp

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orkuhh/gordp/protocol/audio"
	"github.com/orkuhh/gordp/protocol/drdynvc"
	"github.com/orkuhh/gordp/protocol/rdpedisp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewOptionsAndValidation(t *testing.T) {
	var dialed int
	var gotMetrics NetMetrics
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	c := New("rdp.example.com:3390", "alice", "secret", 1280, 720, 32,
		WithDialContext(func(_ context.Context, _, _ string) (net.Conn, error) {
			dialed++
			return nil, errors.New("should not dial in New")
		}),
		WithUseNLA(true),
		WithChannelBinding(true),
		WithTLSConfig(true, "override.example.com"),
		WithCertificateCheck(func(*x509.Certificate) error { return nil }),
		WithDomain("CORP"),
		WithWorkstation("WORKSTATION1"),
		WithScale(150, 140),
		WithKeyboardLayout(0x0415),
		WithPerformanceFlags(0x1f),
		WithConsoleSession(true),
		WithEnableRFX(true),
		WithLogger(logger),
		WithDisplayControl(),
		WithAudio(),
		WithGraphics(GraphicsHandler{}),
		WithChannel("cliprdr", func([]byte) {}),
		WithDynamicChannel("custom::echo", DynamicChannelHandler{}),
		WithNetMetricsCallback(func(m NetMetrics) { gotMetrics = m }),
	)
	require.NotNil(t, c)
	assert.Equal(t, 0, dialed, "New must not dial")
	assert.Equal(t, "rdp.example.com:3390", c.dialAddr)
	assert.Equal(t, "rdp.example.com", c.dialHost)
	assert.True(t, c.useNLA)
	assert.True(t, c.useChannelBinding)
	assert.True(t, c.skipTLSValidation)
	assert.Equal(t, "override.example.com", c.tlsServerName)
	assert.NotNil(t, c.opts.verifyCert)
	assert.Equal(t, "CORP", c.domain)
	assert.Equal(t, "WORKSTATION1", c.workstation)
	assert.Equal(t, uint32(150), c.opts.desktopScale)
	assert.Equal(t, uint32(140), c.opts.deviceScale)
	assert.Equal(t, uint32(0x0415), c.opts.keyboardLayout)
	assert.Equal(t, uint32(0x1f), c.opts.performance)
	assert.True(t, c.opts.console)
	assert.True(t, c.enableRFX)
	assert.NotNil(t, c.displayControl)
	assert.NotNil(t, c.AudioHandler())
	assert.NotNil(t, c.graphics)
	assert.Contains(t, c.channels, "drdynvc")
	assert.Contains(t, c.channels, audio.ChannelRDPSND)
	assert.Contains(t, c.channels, "cliprdr")
	assert.NotNil(t, c.onNetMetrics)
	assert.Equal(t, gotMetrics, c.NetMetrics())

	c.logDebug("debug %d", 1)
	c.logInfo("info %s", "ok")
	c.logWarn("warn %t", true)
	out := logBuf.String()
	assert.Contains(t, out, `msg="debug 1"`)
	assert.Contains(t, out, `msg="info ok"`)
	assert.Contains(t, out, `msg="warn true"`)

	// Validation errors are surfaced by ConnectContext without dialing.
	emptyAddr := New("", "u", "p", 800, 600, 32, WithDialContext(func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("must not dial with empty address")
		return nil, nil
	}))
	require.Error(t, emptyAddr.ConnectContext(context.Background()))

	badSize := New("example.com", "u", "p", 0, 600, 32)
	require.Error(t, badSize.ConnectContext(context.Background()))

	badDyn := New("example.com", "u", "p", 800, 600, 32, WithDynamicChannel("", DynamicChannelHandler{}))
	require.Error(t, badDyn.ConnectContext(context.Background()))
}

func TestConnectContextCancellation(t *testing.T) {
	// Pre-cancelled context fails before dialing.
	var dialed bool
	c := New("example.com", "u", "p", 800, 600, 32, WithDialContext(func(context.Context, string, string) (net.Conn, error) {
		dialed = true
		return nil, errors.New("unexpected dial")
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := c.ConnectContext(ctx)
	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, dialed)

	// Mid-handshake cancellation unblocks reads promptly.
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()
	go func() {
		_, _ = io.Copy(io.Discard, srvConn)
	}()

	c2 := New("example.com", "u", "p", 800, 600, 32, WithDialContext(func(context.Context, string, string) (net.Conn, error) {
		return cliConn, nil
	}))
	defer c2.Close()

	ctx2, cancel2 := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel2()
	start := time.Now()
	err = c2.ConnectContext(ctx2)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), time.Second)
}

func TestReadUpdateContextCancellationAndDelivery(t *testing.T) {
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()

	c := &Client{conn: cliConn}
	c.initProtocolLayers()
	defer c.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	u, err := c.ReadUpdate(ctx)
	assert.Nil(t, u)
	require.ErrorIs(t, err, context.Canceled)
	assert.Less(t, time.Since(start), time.Second)

	// Clean between-PDU cancellation clears the read deadline so a subsequent
	// read succeeds. (Mid-PDU cancellation after partial bytes desynchronizes
	// stream framing and requires closing the client.)
	payload := []byte{0x01, 0x02, 0x00, 0x01, 0x00} // bitmap update header
	fpFrame := append([]byte{0x00, byte(2 + len(payload))}, payload...)
	go func() {
		_, _ = srvConn.Write(fpFrame)
	}()
	u, err = c.ReadUpdate(context.Background())
	require.NoError(t, err)
	require.NotNil(t, u)
	assert.Equal(t, payload, u.Data)
}

func TestReadUpdateContextDeadline(t *testing.T) {
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()

	c := &Client{conn: cliConn}
	c.initProtocolLayers()
	defer c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	u, err := c.ReadUpdate(ctx)
	assert.Nil(t, u)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), time.Second)
}

func TestConnectContextRepeatAndConcurrent(t *testing.T) {
	var dials atomic.Int32
	var closedConns atomic.Int32
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()
	go func() {
		_, _ = io.Copy(io.Discard, srvConn)
	}()

	gate := make(chan struct{})
	c := New("example.com", "u", "p", 800, 600, 32, WithDialContext(func(_ context.Context, _, _ string) (net.Conn, error) {
		n := dials.Add(1)
		if n == 1 {
			<-gate
			return &onCloseConn{Conn: cliConn, onClose: func() { closedConns.Add(1) }}, nil
		}
		p1, p2 := net.Pipe()
		_ = p2.Close()
		return &onCloseConn{Conn: p1, onClose: func() { closedConns.Add(1) }}, nil
	}))

	const callers = 6
	errs := make(chan error, callers)
	for range callers {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
			defer cancel()
			errs <- c.ConnectContext(ctx)
		}()
	}
	close(gate)

	var alreadyCalled, deadlineErr int
	for range callers {
		err := <-errs
		require.Error(t, err)
		switch {
		case strings.Contains(err.Error(), "already called"):
			alreadyCalled++
		case errors.Is(err, context.DeadlineExceeded):
			deadlineErr++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	assert.Equal(t, int32(1), dials.Load())
	assert.Equal(t, 1, deadlineErr)
	assert.Equal(t, callers-1, alreadyCalled)

	// Repeat sequential call is also rejected without dialing again.
	err := c.ConnectContext(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already called")
	assert.Equal(t, int32(1), dials.Load())

	require.NoError(t, c.Close())
	assert.Equal(t, int32(1), closedConns.Load())

	// Defensive ensureDialed path closes newly dialed conn if c.conn was set concurrently.
	var extraClosed atomic.Bool
	existingCli, existingSrv := net.Pipe()
	defer existingSrv.Close()
	c2 := New("example.com", "u", "p", 800, 600, 32)
	c2.dialContext = func(_ context.Context, _, _ string) (net.Conn, error) {
		c2.connMu.Lock()
		c2.conn = existingCli
		c2.connMu.Unlock()
		p1, p2 := net.Pipe()
		_ = p2.Close()
		return &onCloseConn{Conn: p1, onClose: func() { extraClosed.Store(true) }}, nil
	}
	err = c2.ensureDialed(context.Background())
	require.Error(t, err)
	assert.True(t, extraClosed.Load())
	require.NoError(t, c2.Close())
}

type onCloseConn struct {
	net.Conn
	onClose func()
}

func (c *onCloseConn) Close() error {
	if c.onClose != nil {
		c.onClose()
	}
	return c.Conn.Close()
}

type recordingDeadlineConn struct {
	net.Conn
	mu             sync.Mutex
	deadlines      []time.Time
	readDeadlines  []time.Time
	writeDeadlines []time.Time
}

func (r *recordingDeadlineConn) SetDeadline(t time.Time) error {
	r.mu.Lock()
	r.deadlines = append(r.deadlines, t)
	r.mu.Unlock()
	return r.Conn.SetDeadline(t)
}

func (r *recordingDeadlineConn) SetReadDeadline(t time.Time) error {
	r.mu.Lock()
	r.readDeadlines = append(r.readDeadlines, t)
	r.mu.Unlock()
	return r.Conn.SetReadDeadline(t)
}

func (r *recordingDeadlineConn) SetWriteDeadline(t time.Time) error {
	r.mu.Lock()
	r.writeDeadlines = append(r.writeDeadlines, t)
	r.mu.Unlock()
	return r.Conn.SetWriteDeadline(t)
}

func TestPhaseAndFinalizationDeadlineSafety(t *testing.T) {
	cli, srv := net.Pipe()
	defer srv.Close()
	rc := &recordingDeadlineConn{Conn: cli}
	c := &Client{conn: rc}
	defer c.Close()

	// Post-connect reactivation with no ReadUpdate(ctx) sets SetReadDeadline only.
	restore := c.applyFinalizationDeadline(rc, 5*time.Second)
	restore()
	rc.mu.Lock()
	assert.Empty(t, rc.deadlines)
	assert.Empty(t, rc.writeDeadlines)
	require.Len(t, rc.readDeadlines, 2)
	assert.False(t, rc.readDeadlines[0].IsZero())
	assert.True(t, rc.readDeadlines[1].IsZero())
	rc.mu.Unlock()

	// Post-connect reactivation while ReadUpdate(ctx) is active touches no deadlines.
	rc.mu.Lock()
	rc.deadlines, rc.readDeadlines, rc.writeDeadlines = nil, nil, nil
	rc.mu.Unlock()
	c.connMu.Lock()
	c.readCtxActive = true
	c.connMu.Unlock()
	restore = c.applyFinalizationDeadline(rc, 5*time.Second)
	restore()
	c.connMu.Lock()
	c.readCtxActive = false
	c.connMu.Unlock()
	rc.mu.Lock()
	assert.Empty(t, rc.deadlines)
	assert.Empty(t, rc.readDeadlines)
	assert.Empty(t, rc.writeDeadlines)
	rc.mu.Unlock()

	// Canceled handshake never extends or clears the expired deadline.
	rc.mu.Lock()
	rc.deadlines, rc.readDeadlines, rc.writeDeadlines = nil, nil, nil
	rc.mu.Unlock()
	c.connMu.Lock()
	c.handshakeActive = true
	c.handshakeCanceled = true
	c.connMu.Unlock()
	restore = c.applyPhaseDeadline(rc, 30*time.Second)
	restore()
	rc.mu.Lock()
	require.Len(t, rc.deadlines, 2)
	assert.Equal(t, time.Unix(1, 0), rc.deadlines[0])
	assert.Equal(t, time.Unix(1, 0), rc.deadlines[1])
	rc.mu.Unlock()
}

type countingCloseConn struct {
	net.Conn
	closes atomic.Int32
}

func (c *countingCloseConn) Close() error {
	c.closes.Add(1)
	return c.Conn.Close()
}

func TestCloseIdempotentAndDisconnect(t *testing.T) {
	rawCli, rawSrv := net.Pipe()
	defer rawSrv.Close()
	cc := &countingCloseConn{Conn: rawCli}
	c := &Client{conn: cc}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, c.Close())
		}()
	}
	wg.Wait()
	assert.Equal(t, int32(1), cc.closes.Load())

	// Disconnect sends PDUTYPE2_SHUTDOWN_REQUEST (0x24) when session is active.
	dCli, dSrv := net.Pipe()
	defer dSrv.Close()
	var sent []byte
	c2 := &Client{
		conn:         dCli,
		userID:       1001,
		shareID:      0x12345,
		channelIDMap: map[string]uint16{"global": 1003},
		mcsLayer: &MockMCSLayer{
			SendFunc: func(userID, chID uint16, data []byte) error {
				assert.Equal(t, uint16(1001), userID)
				assert.Equal(t, uint16(1003), chID)
				sent = slices.Clone(data)
				return nil
			},
		},
	}
	require.NoError(t, c2.Disconnect(context.Background()))
	require.Len(t, sent, 18)
	assert.Equal(t, pduType2ShutdownRequest, sent[14])
	assert.True(t, c2.closed)
	assert.NoError(t, c2.Close())
}

func TestDisconnectContextDeadlineAndCancel(t *testing.T) {
	t.Run("deadline", func(t *testing.T) {
		dCli, dSrv := net.Pipe()
		defer dSrv.Close()
		c := &Client{
			conn:         dCli,
			userID:       1001,
			shareID:      0x12345,
			channelIDMap: map[string]uint16{"global": 1003},
			mcsLayer: &MockMCSLayer{
				SendFunc: func(_, _ uint16, data []byte) error {
					_, err := dCli.Write(data)
					return err
				},
			},
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		start := time.Now()
		err := c.Disconnect(ctx)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(start), time.Second)
		assert.True(t, c.closed)
	})

	t.Run("cancel", func(t *testing.T) {
		dCli, dSrv := net.Pipe()
		defer dSrv.Close()
		c := &Client{
			conn:         dCli,
			userID:       1001,
			shareID:      0x12345,
			channelIDMap: map[string]uint16{"global": 1003},
			mcsLayer: &MockMCSLayer{
				SendFunc: func(_, _ uint16, data []byte) error {
					_, err := dCli.Write(data)
					return err
				},
			},
		}
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(30 * time.Millisecond)
			cancel()
		}()
		start := time.Now()
		err := c.Disconnect(ctx)
		require.ErrorIs(t, err, context.Canceled)
		assert.Less(t, time.Since(start), time.Second)
		assert.True(t, c.closed)
	})
}

func TestDynamicChannelLifecycleAndAutoEnable(t *testing.T) {
	c := &Client{
		userID:       1001,
		channelIDMap: map[string]uint16{"drdynvc": 1005},
	}
	var sent [][]byte
	c.mcsLayer = &MockMCSLayer{
		SendFunc: func(_, ch uint16, data []byte) error {
			assert.Equal(t, uint16(1005), ch)
			sent = append(sent, slices.Clone(data))
			return nil
		},
	}

	require.Error(t, c.AddDynamicChannel("", DynamicChannelHandler{}))
	require.Error(t, c.AddDynamicChannel(GraphicsChannelName, DynamicChannelHandler{}))
	require.Error(t, c.SendDynamicChannel("missing", []byte{1}))

	var openedID uint32
	var received [][]byte
	var closed bool
	require.NoError(t, c.AddDynamicChannel("custom::demo", DynamicChannelHandler{
		Opened: func(id uint32) { openedID = id },
		Data:   func(d []byte) { received = append(received, slices.Clone(d)) },
		Closed: func() { closed = true },
	}))
	require.NotNil(t, c.displayControl)
	assert.Contains(t, c.channels, "drdynvc")
	c.displayControl.Initialize(1005)
	c.rebuildStaticByID()

	// Not open yet.
	require.Error(t, c.SendDynamicChannel("custom::demo", []byte{1, 2}))

	// Open channel ID 9.
	createHdr := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdCreate}
	createReq := append([]byte{createHdr.Serialize(), 9}, []byte("custom::demo")...)
	createReq = append(createReq, 0)
	require.NoError(t, c.displayControl.HandleDRDYNVC(createReq))
	assert.Equal(t, uint32(9), openedID)
	require.Len(t, sent, 1)
	assert.Equal(t, uint32(drdynvc.CreateResultOK), binary.LittleEndian.Uint32(sent[0][10:14]))

	// Single-chunk DYNVC_DATA.
	dataHdrVal := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdData}
	dataHdr := dataHdrVal.Serialize()
	require.NoError(t, c.displayControl.HandleDRDYNVC(append([]byte{dataHdr, 9}, []byte("hello")...)))

	// Multi-chunk DYNVC_DATA_FIRST + DYNVC_DATA reassembly.
	msg := bytes.Repeat([]byte("abcd"), 10)
	firstHdrVal := drdynvc.Header{CbChID: 0, Sp: 1, Cmd: drdynvc.CmdDataFirst}
	firstHdr := firstHdrVal.Serialize()
	require.NoError(t, c.displayControl.HandleDRDYNVC(append([]byte{firstHdr, 9, byte(len(msg)), 0}, msg[:15]...)))
	assert.Len(t, received, 1)
	require.NoError(t, c.displayControl.HandleDRDYNVC(append([]byte{dataHdr, 9}, msg[15:]...)))
	require.Len(t, received, 2)
	assert.Equal(t, []byte("hello"), received[0])
	assert.Equal(t, msg, received[1])

	// SendDynamicChannel fragments payloads larger than channelChunkLength.
	sent = nil
	big := bytes.Repeat([]byte{0x5A}, channelChunkLength*2+10)
	require.NoError(t, c.SendDynamicChannel("custom::demo", big))
	assert.GreaterOrEqual(t, len(sent), 3)
	var firstPktHdr drdynvc.Header
	firstPktHdr.Deserialize(sent[0][8])
	assert.Equal(t, drdynvc.CmdDataFirst, firstPktHdr.Cmd)

	// Close channel and verify subsequent SendDynamicChannel fails.
	closeHdrVal := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdClose}
	closeHdr := closeHdrVal.Serialize()
	require.NoError(t, c.displayControl.HandleDRDYNVC([]byte{closeHdr, 9}))
	assert.True(t, closed)
	require.Error(t, c.SendDynamicChannel("custom::demo", []byte{1}))
}

func TestEnableGraphicsAutoEnablesDRDYNVC(t *testing.T) {
	c := &Client{
		userID:       1001,
		channelIDMap: map[string]uint16{"drdynvc": 1005},
		mcsLayer: &MockMCSLayer{
			SendFunc: func(_, _ uint16, _ []byte) error { return nil },
		},
	}
	var opened bool
	c.EnableGraphics(GraphicsHandler{Opened: func() { opened = true }})
	require.NotNil(t, c.displayControl)
	assert.Contains(t, c.channels, "drdynvc")

	c.displayControl.Initialize(1005)
	createHdrVal := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdCreate}
	createHdr := createHdrVal.Serialize()
	req := append([]byte{createHdr, 3}, []byte(GraphicsChannelName)...)
	req = append(req, 0)
	require.NoError(t, c.displayControl.HandleDRDYNVC(req))
	assert.True(t, opened)
}

func TestDynamicChannelZeroIDAndCollision(t *testing.T) {
	c := &Client{
		userID:       1001,
		channelIDMap: map[string]uint16{"drdynvc": 1005},
	}
	var sent [][]byte
	c.mcsLayer = &MockMCSLayer{
		SendFunc: func(_, ch uint16, data []byte) error {
			assert.Equal(t, uint16(1005), ch)
			sent = append(sent, slices.Clone(data))
			return nil
		},
	}
	var gfxOpened int
	var gfxData [][]byte
	c.EnableGraphics(GraphicsHandler{
		Opened: func() { gfxOpened++ },
		Data:   func(d []byte) { gfxData = append(gfxData, slices.Clone(d)) },
	})
	var customAOpened, customBOpened, customCOpened int
	var customAData, customBData, customCData [][]byte
	require.NoError(t, c.AddDynamicChannel("custom::a", DynamicChannelHandler{
		Opened: func(uint32) { customAOpened++ },
		Data:   func(d []byte) { customAData = append(customAData, slices.Clone(d)) },
	}))
	require.NoError(t, c.AddDynamicChannel("custom::b", DynamicChannelHandler{
		Opened: func(uint32) { customBOpened++ },
		Data:   func(d []byte) { customBData = append(customBData, slices.Clone(d)) },
	}))
	require.NoError(t, c.AddDynamicChannel("custom::c", DynamicChannelHandler{
		Opened: func(uint32) { customCOpened++ },
		Data:   func(d []byte) { customCData = append(customCData, slices.Clone(d)) },
	}))
	dc := c.displayControl
	dc.Initialize(1005)
	c.rebuildStaticByID()

	createHdrVal := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdCreate}
	createHdr := createHdrVal.Serialize()
	dataHdrVal := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdData}
	dataHdr := dataHdrVal.Serialize()
	firstHdrVal := drdynvc.Header{CbChID: 0, Sp: 1, Cmd: drdynvc.CmdDataFirst}
	firstHdr := firstHdrVal.Serialize()

	makeCreate := func(id byte, name string) []byte {
		p := append([]byte{createHdr, id}, []byte(name)...)
		return append(p, 0)
	}
	lastCreateCode := func() uint32 {
		require.NotEmpty(t, sent)
		return binary.LittleEndian.Uint32(sent[len(sent)-1][10:14])
	}

	// channelID == 0 must be rejected across all three branches without invoking Opened.
	for _, name := range []string{rdpedisp.ChannelName, GraphicsChannelName, "custom::a"} {
		require.NoError(t, dc.HandleDRDYNVC(makeCreate(0, name)))
		assert.Equal(t, uint32(drdynvc.CreateResultNoListener), lastCreateCode(), name)
	}
	assert.Equal(t, 0, gfxOpened)
	assert.Equal(t, 0, customAOpened)
	assert.Equal(t, uint32(0), dc.dispChannelID)
	assert.Equal(t, uint32(0), dc.gfxChannelID)

	// custom::a on ID 5 -> rdpedisp reuses ID 5 (evicts custom::a).
	require.NoError(t, dc.HandleDRDYNVC(makeCreate(5, "custom::a")))
	assert.Equal(t, uint32(drdynvc.CreateResultOK), lastCreateCode())
	assert.Equal(t, 1, customAOpened)
	require.NoError(t, dc.HandleDRDYNVC(makeCreate(5, rdpedisp.ChannelName)))
	assert.Equal(t, uint32(drdynvc.CreateResultOK), lastCreateCode())
	assert.Equal(t, uint32(5), dc.dispChannelID)
	assert.Error(t, c.SendDynamicChannel("custom::a", []byte{1}))
	var capsPayload [20]byte
	binary.LittleEndian.PutUint32(capsPayload[0:4], rdpedisp.PDUTypeCaps)
	binary.LittleEndian.PutUint32(capsPayload[4:8], 20)
	binary.LittleEndian.PutUint32(capsPayload[8:12], 1)
	binary.LittleEndian.PutUint32(capsPayload[12:16], 8192)
	binary.LittleEndian.PutUint32(capsPayload[16:20], 8192)
	require.NoError(t, dc.HandleDRDYNVC(append([]byte{dataHdr, 5}, capsPayload[:]...)))
	assert.Empty(t, customAData)
	assert.True(t, dc.ready)

	// rdpedisp on ID 5 -> Graphics reuses ID 5 (evicts rdpedisp).
	require.NoError(t, dc.HandleDRDYNVC(makeCreate(5, GraphicsChannelName)))
	assert.Equal(t, uint32(drdynvc.CreateResultOK), lastCreateCode())
	assert.Equal(t, 1, gfxOpened)
	assert.Equal(t, uint32(0), dc.dispChannelID)
	assert.False(t, dc.ready)
	assert.Equal(t, uint32(5), dc.gfxChannelID)

	// Start a partial gfx message on ID 5, then custom::b reuses ID 5 (evicts gfx and reassembly state).
	require.NoError(t, dc.HandleDRDYNVC(append([]byte{firstHdr, 5, 20, 0}, []byte("part")...)))
	assert.True(t, dc.gfxActive)
	require.NoError(t, dc.HandleDRDYNVC(makeCreate(5, "custom::b")))
	assert.Equal(t, uint32(drdynvc.CreateResultOK), lastCreateCode())
	assert.Equal(t, 1, customBOpened)
	assert.Equal(t, uint32(0), dc.gfxChannelID)
	assert.False(t, dc.gfxActive)
	assert.Equal(t, 0, dc.gfxTotal)
	require.NoError(t, dc.HandleDRDYNVC(append([]byte{dataHdr, 5}, []byte("to-b")...)))
	assert.Empty(t, gfxData)
	assert.Equal(t, [][]byte{[]byte("to-b")}, customBData)

	// custom::b on ID 5 -> custom::c reuses ID 5 (evicts custom::b).
	require.NoError(t, dc.HandleDRDYNVC(makeCreate(5, "custom::c")))
	assert.Equal(t, uint32(drdynvc.CreateResultOK), lastCreateCode())
	assert.Equal(t, 1, customCOpened)
	assert.Error(t, c.SendDynamicChannel("custom::b", []byte{1}))
	require.NoError(t, dc.HandleDRDYNVC(append([]byte{dataHdr, 5}, []byte("to-c")...)))
	assert.Equal(t, [][]byte{[]byte("to-b")}, customBData)
	assert.Equal(t, [][]byte{[]byte("to-c")}, customCData)
}

func TestMouseWheelMaskNegativeDelta(t *testing.T) {
	assert.Equal(t, MouseFlags(0x01FF), MouseWheelMask)

	down := -120
	downFlags := MouseWheel | (MouseFlags(down) & MouseWheelMask)
	assert.Equal(t, MouseFlags(0x0388), downFlags)
	assert.Equal(t, []byte{0x20, 0x88, 0x03, 0x0A, 0x00, 0x14, 0x00}, MouseEvent(downFlags, 10, 20))

	up := 120
	upFlags := MouseWheel | (MouseFlags(up) & MouseWheelMask)
	assert.Equal(t, MouseFlags(0x0278), upFlags)
}

func TestFastPathInputBuildersAndZeroAllocSend(t *testing.T) {
	assert.Equal(t, []byte{0x00, 0x1E}, ScancodeEvent(0x1E, 0))
	assert.Equal(t, []byte{0x01, 0x1E}, ScancodeEvent(0x1E, KeyRelease))
	assert.Equal(t, []byte{0x03, 0x48}, ScancodeEvent(0x48, KeyExtended|KeyRelease))
	assert.Equal(t, []byte{0x04, 0x1D}, ScancodeEvent(0x1D, KeyExtended1))

	assert.Equal(t, []byte{0x80, 0x41, 0x00}, UnicodeEvent('A', false))
	assert.Equal(t, []byte{0x81, 0x41, 0x00}, UnicodeEvent('A', true))
	assert.Equal(t, []byte{0x80, 0x05, 0x01}, UnicodeEvent(0x0105, false))

	assert.Equal(t, []byte{0x20, 0x00, 0x08, 0x64, 0x00, 0xC8, 0x00}, MouseEvent(MouseMove, 100, 200))
	assert.Equal(t, []byte{0x20, 0x00, 0x90, 0x0A, 0x00, 0x14, 0x00}, MouseEvent(MouseDown|MouseButton1, 10, 20))
	assert.Equal(t, []byte{0x20, 0x78, 0x02, 0x01, 0x00, 0x02, 0x00}, MouseEvent(MouseWheel|0x78, 1, 2))
	assert.Equal(t, []byte{0x20, 0x88, 0x05, 0x03, 0x00, 0x04, 0x00}, MouseEvent(MouseHWheel|MouseWheelNegative|0x88, 3, 4))

	assert.Equal(t, []byte{0x40, 0x01, 0x80, 0x05, 0x00, 0x06, 0x00}, ExtendedMouseEvent(ExtendedMouseDown|ExtendedMouseButton1, 5, 6))
	assert.Equal(t, []byte{0x60 | 0x06}, SyncEvent(SyncNumLock|SyncCapsLock))

	// Zero-allocation verification for convenience Send* helpers.
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()
	go func() {
		_, _ = io.Copy(io.Discard, srvConn)
	}()
	c := &Client{conn: cliConn}
	defer c.Close()

	allocs := testing.AllocsPerRun(100, func() {
		_ = c.SendScancode(0x1E, 0)
		_ = c.SendUnicode('A', false)
		_ = c.SendMouse(MouseMove, 10, 20)
		_ = c.SendExtendedMouse(ExtendedMouseDown|ExtendedMouseButton2, 10, 20)
		_ = c.SendSync(SyncNumLock)
	})
	assert.Equal(t, float64(0), allocs)
}

func TestNetMetricsRecordingAndCallbackOutsideLock(t *testing.T) {
	var seen []NetMetrics
	var c *Client
	c = New("example.com", "u", "p", 800, 600, 32, WithNetMetricsCallback(func(m NetMetrics) {
		// Re-entering NetMetrics() inside callback proves c.mu is not held.
		assert.Equal(t, m, c.NetMetrics())
		seen = append(seen, m)
	}))

	le := binary.LittleEndian
	// netCharResult (0x0840): 14 bytes (baseRTT, averageRTT)
	r1 := autodetectReq(1, netCharResult, le.AppendUint32(le.AppendUint32(nil, 12), 18)...)
	require.NoError(t, c.handleAutodetect(r1[4:]))

	// netCharResultBW (0x0880): 14 bytes (bandwidth, averageRTT)
	r2 := autodetectReq(2, netCharResultBW, le.AppendUint32(le.AppendUint32(nil, 50000), 20)...)
	require.NoError(t, c.handleAutodetect(r2[4:]))

	// netCharResultAll (0x08c0): 18 bytes (baseRTT, bandwidth, averageRTT)
	body3 := le.AppendUint32(le.AppendUint32(le.AppendUint32(nil, 10), 80000), 15)
	r3 := autodetectReq(3, netCharResultAll, body3...)
	require.NoError(t, c.handleAutodetect(r3[4:]))

	require.Len(t, seen, 3)
	assert.Equal(t, NetMetrics{BaseRTT: 12 * time.Millisecond, RTT: 18 * time.Millisecond, HasBaseRTT: true, HasRTT: true}, seen[0])
	assert.Equal(t, NetMetrics{BaseRTT: 12 * time.Millisecond, RTT: 20 * time.Millisecond, BandwidthKbps: 50000, HasBaseRTT: true, HasRTT: true, HasBandwidth: true}, seen[1])
	assert.Equal(t, NetMetrics{BaseRTT: 10 * time.Millisecond, RTT: 15 * time.Millisecond, BandwidthKbps: 80000, HasBaseRTT: true, HasRTT: true, HasBandwidth: true}, seen[2])
}

func TestExtractPublicKeyASN1(t *testing.T) {
	// RSA cert
	rsaKey, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "rsa"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	rsaDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &rsaKey.PublicKey, rsaKey)
	require.NoError(t, err)
	rsaCert, err := x509.ParseCertificate(rsaDER)
	require.NoError(t, err)

	rsaPub, err := extractPublicKey(rsaCert.RawSubjectPublicKeyInfo)
	require.NoError(t, err)
	var parsedRSA struct {
		N *big.Int
		E int
	}
	rest, err := asn1.Unmarshal(rsaPub, &parsedRSA)
	require.NoError(t, err)
	assert.Empty(t, rest)
	assert.Equal(t, rsaKey.N, parsedRSA.N)
	assert.Equal(t, rsaKey.E, parsedRSA.E)

	// ECDSA cert
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ecDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &ecKey.PublicKey, ecKey)
	require.NoError(t, err)
	ecCert, err := x509.ParseCertificate(ecDER)
	require.NoError(t, err)

	ecPub, err := extractPublicKey(ecCert.RawSubjectPublicKeyInfo)
	require.NoError(t, err)
	assert.Equal(t, byte(0x04), ecPub[0])
	assert.Len(t, ecPub, 65)

	// Rejects trailing bytes and truncated input.
	_, err = extractPublicKey(append(slices.Clone(rsaCert.RawSubjectPublicKeyInfo), 0x00))
	require.Error(t, err)
	_, err = extractPublicKey([]byte{0x30, 0x01})
	require.Error(t, err)
}

func TestDeprecatedGettersAndNLAError(t *testing.T) {
	c := &Client{}
	c.EnableAudio()
	assert.Same(t, c.AudioHandler(), c.GetAudioHandler())
	assert.Nil(t, c.AudioHandler().SelectedFormat())
	assert.Nil(t, c.AudioHandler().GetSelectedFormat())

	assert.Contains(t, nlaError(0xC000006D).Error(), "incorrect")
	assert.Contains(t, nlaError(0xC0000234).Error(), "locked out")
	assert.Contains(t, nlaError(0xDEADBEEF).Error(), "0xDEADBEEF")

	c.SetDomain("MYDOM")
	d, u := c.parseDomainUser()
	assert.Equal(t, "MYDOM", d)
	assert.Equal(t, "", u)
	c.username = `OTHER\bob`
	d, u = c.parseDomainUser()
	assert.Equal(t, "OTHER", d)
	assert.Equal(t, "bob", u)
	c.username = "bob@example.com"
	d, u = c.parseDomainUser()
	assert.Equal(t, "", d)
	assert.Equal(t, "bob@example.com", u)
	assert.False(t, strings.Contains(d, "\\"))
}

func TestBindHandshakeContextLateCancelClearsDeadlineOnSuccess(t *testing.T) {
	cliConn, srvConn := net.Pipe()
	defer cliConn.Close()
	defer srvConn.Close()

	c := &Client{conn: cliConn}
	ctx, cancel := context.WithCancel(context.Background())
	unbind := c.bindHandshakeContext(ctx)

	// Simulate ctx canceling right after finalization/refresh-rect completes,
	// right before ConnectContext returns nil.
	cancel()
	require.Eventually(t, func() bool {
		c.connMu.RLock()
		defer c.connMu.RUnlock()
		return c.handshakeCanceled
	}, time.Second, time.Millisecond)

	// On success (retErr == nil), unbind must clear the expired deadline so
	// post-connect I/O is not permanently poisoned.
	unbind(true)

	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 4)
		_, err := srvConn.Read(buf)
		done <- err
	}()
	_, err := cliConn.Write([]byte("ping"))
	require.NoError(t, err)
	require.NoError(t, <-done)

	// On failure (retErr != nil) with cancellation, unbind keeps the expired
	// deadline intact.
	ctx2, cancel2 := context.WithCancel(context.Background())
	unbind2 := c.bindHandshakeContext(ctx2)
	cancel2()
	require.Eventually(t, func() bool {
		c.connMu.RLock()
		defer c.connMu.RUnlock()
		return c.handshakeCanceled
	}, time.Second, time.Millisecond)
	unbind2(false)

	_, err = cliConn.Write([]byte("fail"))
	require.Error(t, err)
	assert.True(t, errors.Is(err, os.ErrDeadlineExceeded))
}
