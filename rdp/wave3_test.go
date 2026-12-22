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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orkuhh/gordp/protocol/audio"
	"github.com/orkuhh/gordp/protocol/drdynvc"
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

	// Deadline must be cleared after cancellation so a subsequent read succeeds.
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
