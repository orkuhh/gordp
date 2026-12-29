package rdp

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var _ io.ByteReader = (*Client)(nil)

// readSignalConn signals (best-effort) whenever the underlying Read is entered,
// letting tests deterministically wait until ReadUpdate is blocked on I/O.
type readSignalConn struct {
	net.Conn
	started chan struct{}
}

func (c *readSignalConn) Read(p []byte) (int, error) {
	select {
	case c.started <- struct{}{}:
	default:
	}
	return c.Conn.Read(p)
}

func rdpDrainReadSignal(ch chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func rdpWaitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func rdpFastPathPayload() []byte {
	return []byte{0x01, 0x02, 0x00, 0x01, 0x00}
}

func rdpWriteFrame(srv net.Conn, payload []byte) <-chan error {
	frame := append([]byte{0x00, byte(2 + len(payload))}, payload...)
	errCh := make(chan error, 1)
	go func() {
		_, err := srv.Write(frame)
		errCh <- err
	}()
	return errCh
}

func rdpRequireFrameDelivered(t *testing.T, srv net.Conn, c *Client, ctx context.Context, payload []byte, label string) *Update {
	t.Helper()
	errCh := rdpWriteFrame(srv, payload)
	u, err := c.ReadUpdate(ctx)
	require.NoError(t, err, label)
	require.NotNil(t, u, label)
	assert.Equal(t, payload, u.Data, label)
	require.NoError(t, <-errCh, label)
	return u
}

// TestReadUpdateRapidCancellationNoDeadlinePoison hammers cancellation right
// before, during, and right after ReadUpdate returns (including cancellation
// while the watcher is idle after a successful read). After every iteration a
// fresh Background read must succeed, proving no stale past read deadline was
// left behind to poison subsequent reads.
func TestReadUpdateRapidCancellationNoDeadlinePoison(t *testing.T) {
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()

	rsc := &readSignalConn{
		Conn:    &recordingDeadlineConn{Conn: cliConn},
		started: make(chan struct{}, 1),
	}
	c := &Client{conn: rsc}
	c.initProtocolLayers()
	defer c.Close()

	payload := rdpFastPathPayload()
	for i := range 1000 {
		rdpDrainReadSignal(rsc.started)

		switch i % 4 {
		case 0: // Cancelled before ReadUpdate is entered.
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			u, err := c.ReadUpdate(ctx)
			assert.Nil(t, u, "iter %d", i)
			require.ErrorIs(t, err, context.Canceled, "iter %d", i)

		case 1: // Cancelled while blocked in a read.
			ctx, cancel := context.WithCancel(context.Background())
			cancelDone := make(chan struct{})
			go func() {
				defer close(cancelDone)
				<-rsc.started
				cancel()
			}()
			u, err := c.ReadUpdate(ctx)
			assert.Nil(t, u, "iter %d", i)
			require.ErrorIs(t, err, context.Canceled, "iter %d", i)
			<-cancelDone
			cancel()

		case 2: // Cancelled right after a successful return (watcher idle).
			ctx, cancel := context.WithCancel(context.Background())
			errCh := rdpWriteFrame(srvConn, payload)
			u, err := c.ReadUpdate(ctx)
			require.NoError(t, err, "iter %d", i)
			require.NotNil(t, u, "iter %d", i)
			assert.Equal(t, payload, u.Data, "iter %d", i)
			require.NoError(t, <-errCh, "iter %d", i)

			w := c.readWatch.Load()
			cancel()
			if w != nil && w.doneCh == ctx.Done() {
				// Wait for the idle cancellation callback to run so its
				// (lack of) deadline side effects are exercised before the
				// next read.
				select {
				case <-w.done:
				case <-time.After(2 * time.Second):
					t.Fatal("idle cancellation callback did not complete")
				}
			}

		case 3: // Timing out while blocked.
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Microsecond)
			u, err := c.ReadUpdate(ctx)
			assert.Nil(t, u, "iter %d", i)
			require.ErrorIs(t, err, context.DeadlineExceeded, "iter %d", i)
			cancel()
		}

		// The next read must not observe a poisoned past deadline.
		rdpDrainReadSignal(rsc.started)
		rdpRequireFrameDelivered(t, srvConn, c, context.Background(), payload, "post-cancel read")
	}
}

// TestReadUpdateCancellationWhileIdleDoesNotTouchDeadline verifies that a
// cancellation callback firing between reads never calls SetReadDeadline and
// that a reused session context performs no deadline syscalls on the hot path.
func TestReadUpdateCancellationWhileIdleDoesNotTouchDeadline(t *testing.T) {
	pkt := makeFastPathUpdatePDU(64)
	rec := &recordingDeadlineConn{Conn: &benchLoopConn{stream: pkt}}
	c := &Client{conn: rec}
	c.initProtocolLayers()
	defer c.Close()

	ctx, cancel := context.WithCancel(context.Background())
	for i := range 10 {
		if _, err := c.ReadUpdate(ctx); err != nil {
			t.Fatalf("ReadUpdate(%d): %v", i, err)
		}
	}
	rec.mu.Lock()
	require.Empty(t, rec.readDeadlines, "steady-state ReadUpdate must not touch read deadlines")
	rec.mu.Unlock()

	w := c.readWatch.Load()
	require.NotNil(t, w)
	require.True(t, w.doneCh == ctx.Done())

	cancel()
	select {
	case <-w.done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation callback did not complete")
	}

	rec.mu.Lock()
	require.Empty(t, rec.readDeadlines, "idle cancellation must not touch read deadlines")
	rec.mu.Unlock()

	// Background read still succeeds while the fired watcher sits idle/cached.
	if _, err := c.ReadUpdate(context.Background()); err != nil {
		t.Fatalf("background read after idle cancellation: %v", err)
	}

	// A fresh cancellable context replaces and clears the dead registration.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	if _, err := c.ReadUpdate(ctx2); err != nil {
		t.Fatalf("fresh context read after idle cancellation: %v", err)
	}
	rec.mu.Lock()
	require.Empty(t, rec.readDeadlines)
	rec.mu.Unlock()
}

// TestReadUpdateAlternatingCancelContexts exercises switching between two
// cancellation contexts, cancelling one while idle/between reads, then
// cancelling the other while a read is blocked, and reading with a fresh
// cancellable context afterwards.
func TestReadUpdateAlternatingCancelContexts(t *testing.T) {
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()

	rsc := &readSignalConn{Conn: cliConn, started: make(chan struct{}, 1)}
	c := &Client{conn: rsc}
	c.initProtocolLayers()
	defer c.Close()

	payload := rdpFastPathPayload()
	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelB()

	for i := range 60 {
		ctx := ctxA
		if i%2 == 1 {
			ctx = ctxB
		}
		rdpRequireFrameDelivered(t, srvConn, c, ctx, payload, "alternating contexts")
	}

	// Cancel A while idle; B must still work and A must report Canceled.
	cancelA()
	rdpRequireFrameDelivered(t, srvConn, c, ctxB, payload, "after idle cancel A")
	u, err := c.ReadUpdate(ctxA)
	assert.Nil(t, u)
	require.ErrorIs(t, err, context.Canceled)

	// Cancel B while ReadUpdate is blocked on the connection.
	rdpDrainReadSignal(rsc.started)
	cancelBDone := make(chan struct{})
	go func() {
		defer close(cancelBDone)
		<-rsc.started
		cancelB()
	}()
	u, err = c.ReadUpdate(ctxB)
	assert.Nil(t, u)
	require.ErrorIs(t, err, context.Canceled)
	<-cancelBDone

	// A fresh cancellable context works after B's cancellation.
	ctxC, cancelC := context.WithCancel(context.Background())
	defer cancelC()
	rdpRequireFrameDelivered(t, srvConn, c, ctxC, payload, "after blocked cancel B")
}

// TestReadUpdatePerCallContexts exercises per-call cancellable and expired
// contexts, ensuring old registrations are swapped/cleaned and never poison a
// subsequent read.
func TestReadUpdatePerCallContexts(t *testing.T) {
	pkt := makeFastPathUpdatePDU(64)
	c := newBenchRDPClient(&benchLoopConn{stream: pkt})
	defer c.Close()

	for i := range 200 {
		ctx, cancel := context.WithCancel(context.Background())
		if _, err := c.ReadUpdate(ctx); err != nil {
			t.Fatalf("per-call ReadUpdate(%d): %v", i, err)
		}
		cancel()
	}

	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	u, err := c.ReadUpdate(expired)
	assert.Nil(t, u)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// Also exercise WithValue-wrapped contexts sharing the parent Done channel.
	base, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	wrapped := context.WithValue(base, struct{}{}, "value")
	if _, err := c.ReadUpdate(wrapped); err != nil {
		t.Fatalf("WithValue read: %v", err)
	}
	cancelBase()
	u, err = c.ReadUpdate(wrapped)
	assert.Nil(t, u)
	require.ErrorIs(t, err, context.Canceled)

	if _, err := c.ReadUpdate(context.Background()); err != nil {
		t.Fatalf("fresh background read after per-call contexts: %v", err)
	}
}

// TestReadUpdateWithTimeoutBlocksAndExpires verifies a timeout unblocks a
// blocked read and clears the expired deadline for the following read.
func TestReadUpdateWithTimeoutBlocksAndExpires(t *testing.T) {
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()

	c := &Client{conn: cliConn}
	c.initProtocolLayers()
	defer c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	u, err := c.ReadUpdate(ctx)
	assert.Nil(t, u)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), time.Second)

	rdpRequireFrameDelivered(t, srvConn, c, context.Background(), rdpFastPathPayload(), "after timeout")
}

// blockingPastDeadlineConn records SetReadDeadline calls and blocks the
// cancellation callback inside its past-deadline call (after forwarding it to
// the underlying pipe, so the blocked Read can return). This forces ReadUpdate
// to finish GetUpdate while the callback is still mid-flight.
type blockingPastDeadlineConn struct {
	net.Conn
	mu          sync.Mutex
	calls       []time.Time
	readStarted chan struct{}
	pastEntered chan struct{}
	releasePast chan struct{}
	once        sync.Once
}

func (c *blockingPastDeadlineConn) Read(p []byte) (int, error) {
	select {
	case c.readStarted <- struct{}{}:
	default:
	}
	return c.Conn.Read(p)
}

func (c *blockingPastDeadlineConn) SetReadDeadline(t time.Time) error {
	err := c.Conn.SetReadDeadline(t)
	c.mu.Lock()
	c.calls = append(c.calls, t)
	c.mu.Unlock()
	if t.Equal(time.Unix(1, 0)) {
		c.once.Do(func() {
			close(c.pastEntered)
			<-c.releasePast
		})
	}
	return err
}

func (c *blockingPastDeadlineConn) deadlineCalls() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Time(nil), c.calls...)
}

// TestReadUpdateWaitsForMidFlightCallbackBeforeClearingDeadline verifies the
// invariant that ReadUpdate never clears SetReadDeadline(time.Time{}) until an
// in-flight cancellation callback has finished installing the past deadline.
func TestReadUpdateWaitsForMidFlightCallbackBeforeClearingDeadline(t *testing.T) {
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()

	bc := &blockingPastDeadlineConn{
		Conn:        cliConn,
		readStarted: make(chan struct{}, 1),
		pastEntered: make(chan struct{}),
		releasePast: make(chan struct{}),
	}
	c := &Client{conn: bc}
	c.initProtocolLayers()
	defer c.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	type result struct {
		u   *Update
		err error
	}
	done := make(chan result, 1)
	go func() {
		u, err := c.ReadUpdate(ctx)
		done <- result{u: u, err: err}
	}()

	rdpWaitSignal(t, bc.readStarted, "blocked ReadUpdate")
	cancel()
	rdpWaitSignal(t, bc.pastEntered, "mid-flight cancellation callback")

	// The callback is blocked inside SetReadDeadline(past); ReadUpdate must not
	// return (and clear the deadline) while it is still in flight.
	select {
	case res := <-done:
		t.Fatalf("ReadUpdate returned before callback finished: u=%v err=%v", res.u, res.err)
	case <-time.After(50 * time.Millisecond):
	}

	close(bc.releasePast)

	var res result
	select {
	case res = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ReadUpdate did not return after callback was released")
	}
	assert.Nil(t, res.u)
	require.ErrorIs(t, res.err, context.Canceled)

	calls := bc.deadlineCalls()
	require.Len(t, calls, 2)
	assert.Equal(t, time.Unix(1, 0), calls[0], "past deadline must be set by callback first")
	assert.True(t, calls[1].IsZero(), "zero deadline clear must happen after callback finishes")
}

// TestReadUpdateConcurrentClose verifies Close unblocks a blocked ReadUpdate
// (with or without a concurrent context cancellation), clears the cached
// watcher, and is race-free.
func TestReadUpdateConcurrentClose(t *testing.T) {
	for i := range 50 {
		cliConn, srvConn := net.Pipe()
		rsc := &readSignalConn{Conn: cliConn, started: make(chan struct{}, 1)}
		c := &Client{conn: rsc}
		c.initProtocolLayers()

		ctx, cancel := context.WithCancel(context.Background())
		resCh := make(chan error, 1)
		go func() {
			_, err := c.ReadUpdate(ctx)
			resCh <- err
		}()

		rdpWaitSignal(t, rsc.started, "blocked ReadUpdate before Close")
		if i%2 == 0 {
			require.NoError(t, c.Close())
		} else {
			cancelDone := make(chan struct{})
			go func() {
				defer close(cancelDone)
				cancel()
			}()
			require.NoError(t, c.Close())
			<-cancelDone
		}

		select {
		case err := <-resCh:
			require.Error(t, err, "iter %d", i)
		case <-time.After(2 * time.Second):
			t.Fatalf("iter %d: ReadUpdate did not unblock after Close", i)
		}
		require.Nil(t, c.readWatch.Load(), "iter %d: Close must clear cached watcher", i)
		cancel()
		_ = srvConn.Close()
	}
}

// TestClientReadByteBeforeAfterTLSAndClosed verifies ReadByte works on the
// plaintext reader, after StartTLS swaps c.conn/c.buffReader, and on a closed
// or uninitialized client.
func TestClientReadByteBeforeAfterTLSAndClosed(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7),
		Subject:      pkix.Name{CommonName: "rdp-readbyte"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	serverTLS := &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MinVersion:   tls.VersionTLS12,
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	serverErr := make(chan error, 1)
	go func() {
		raw, err := ln.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer raw.Close()
		if _, err := raw.Write([]byte{'P'}); err != nil {
			serverErr <- err
			return
		}
		tlsConn := tls.Server(raw, serverTLS)
		if err := tlsConn.Handshake(); err != nil {
			serverErr <- err
			return
		}
		if _, err := tlsConn.Write([]byte{'T', 'L'}); err != nil {
			serverErr <- err
			return
		}
		var buf [1]byte
		_, _ = tlsConn.Read(buf[:])
		serverErr <- nil
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	c := &Client{conn: conn}
	c.initProtocolLayers()
	defer c.Close()
	c.SetTLSConfig(true, "")

	b, err := c.ReadByte()
	require.NoError(t, err)
	assert.Equal(t, byte('P'), b)

	require.NoError(t, c.StartTLS())
	b, err = c.ReadByte()
	require.NoError(t, err)
	assert.Equal(t, byte('T'), b)
	b, err = c.ReadByte()
	require.NoError(t, err)
	assert.Equal(t, byte('L'), b)

	require.NoError(t, c.Close())
	_, err = c.ReadByte()
	require.ErrorIs(t, err, net.ErrClosed)

	select {
	case err := <-serverErr:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("server goroutine did not finish")
	}

	uninitialized := &Client{}
	_, err = uninitialized.ReadByte()
	require.ErrorIs(t, err, net.ErrClosed)
}

// TestReadWatchStoppedPreventsRacingArm verifies that detaching a watcher marks
// it stopped before stopping its AfterFunc, so a racing ReadUpdate that loaded
// the old pointer cannot arm a dead registration.
func TestReadWatchStoppedPreventsRacingArm(t *testing.T) {
	pkt := makeFastPathUpdatePDU(64)
	c := newBenchRDPClient(&benchLoopConn{stream: pkt})
	defer c.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Seed the cancellation key, then promote it to the cached fast path.
	for range 2 {
		if _, err := c.ReadUpdate(ctx); err != nil {
			t.Fatalf("warmup ReadUpdate: %v", err)
		}
	}
	w := c.readWatch.Load()
	require.NotNil(t, w)
	require.Equal(t, int32(readWatchIdle), w.state.Load())

	c.readWatchMu.Lock()
	c.clearReadWatchLocked()
	c.readWatchMu.Unlock()
	require.Nil(t, c.readWatch.Load())
	require.Equal(t, int32(readWatchStopped), w.state.Load())
	assert.False(t, w.state.CompareAndSwap(readWatchIdle, readWatchReading),
		"a stopped watcher must never be armable by a racing ReadUpdate")

	// Same invariant on the dropReadWatch path.
	if _, err := c.ReadUpdate(ctx); err != nil {
		t.Fatalf("ReadUpdate after clear: %v", err)
	}
	w2 := c.readWatch.Load()
	require.NotNil(t, w2)
	require.NotEqual(t, w, w2)
	c.dropReadWatch(w2)
	require.Nil(t, c.readWatch.Load())
	require.Equal(t, int32(readWatchStopped), w2.state.Load())
	assert.False(t, w2.state.CompareAndSwap(readWatchIdle, readWatchReading),
		"a dropped watcher must never be armable by a racing ReadUpdate")
}

// TestClearReadWatchLeavesLiveReadingWatcherRunning verifies that detaching a
// watcher while a read is active does not stop its cancellation callback; the
// read still unblocks on cancel and the finish path stops the detached watcher.
func TestClearReadWatchLeavesLiveReadingWatcherRunning(t *testing.T) {
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()

	rsc := &readSignalConn{Conn: cliConn, started: make(chan struct{}, 1)}
	c := &Client{conn: rsc}
	c.initProtocolLayers()
	defer c.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	payload := rdpFastPathPayload()
	for range 2 {
		rdpRequireFrameDelivered(t, srvConn, c, ctx, payload, "seed+promote")
	}
	w := c.readWatch.Load()
	require.NotNil(t, w)
	require.Equal(t, int32(readWatchIdle), w.state.Load())

	rdpDrainReadSignal(rsc.started)
	resCh := make(chan error, 1)
	go func() {
		_, err := c.ReadUpdate(ctx)
		resCh <- err
	}()
	rdpWaitSignal(t, rsc.started, "blocked cached ReadUpdate")
	require.Equal(t, int32(readWatchReading), w.state.Load())

	c.readWatchMu.Lock()
	c.clearReadWatchLocked()
	c.readWatchMu.Unlock()
	require.Nil(t, c.readWatch.Load())
	require.Equal(t, int32(readWatchReading), w.state.Load(),
		"clear must not stop a live reading watcher underneath its reader")

	cancel()
	select {
	case err := <-resCh:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation callback was stopped; blocked read did not unblock")
	}
	require.Equal(t, int32(readWatchStopped), w.state.Load())

	rdpRequireFrameDelivered(t, srvConn, c, context.Background(), payload, "after detached cancel")
}

// TestCancelledReadWatchNeverReturnsToIdle verifies that a cancelled cached
// watcher is terminal and can never be re-armed by a racing ReadUpdate (whose
// AfterFunc already ran and whose done channel is already closed).
func TestCancelledReadWatchNeverReturnsToIdle(t *testing.T) {
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()

	rsc := &readSignalConn{Conn: cliConn, started: make(chan struct{}, 1)}
	c := &Client{conn: rsc}
	c.initProtocolLayers()
	defer c.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	payload := rdpFastPathPayload()
	for range 2 {
		rdpRequireFrameDelivered(t, srvConn, c, ctx, payload, "seed+promote")
	}
	w := c.readWatch.Load()
	require.NotNil(t, w)
	require.Equal(t, int32(readWatchIdle), w.state.Load())

	rdpDrainReadSignal(rsc.started)
	resCh := make(chan error, 1)
	go func() {
		_, err := c.ReadUpdate(ctx)
		resCh <- err
	}()
	rdpWaitSignal(t, rsc.started, "blocked cached ReadUpdate")
	require.Equal(t, int32(readWatchReading), w.state.Load())

	cancel()
	select {
	case err := <-resCh:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled cached ReadUpdate did not return")
	}
	require.NotEqual(t, int32(readWatchIdle), w.state.Load())
	require.Equal(t, int32(readWatchStopped), w.state.Load())
	assert.False(t, w.state.CompareAndSwap(readWatchIdle, readWatchReading),
		"a cancelled watcher must never return to an armable idle state")
	require.Nil(t, c.readWatch.Load())

	// settleCancelledReadWatch must leave a cancelled watcher terminal too.
	cli2, srv2 := net.Pipe()
	defer srv2.Close()
	c2 := &Client{conn: cli2}
	defer c2.Close()
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	w2 := newReadCtxWatcher(c2, ctx2, ctx2.Done())
	w2.state.Store(readWatchCancelled)
	c2.settleCancelledReadWatch(w2)
	require.NotEqual(t, int32(readWatchIdle), w2.state.Load())
	require.Equal(t, int32(readWatchStopped), w2.state.Load())
	assert.False(t, w2.state.CompareAndSwap(readWatchIdle, readWatchReading),
		"settled cancelled watcher must not become armable")
}

// TestClearReadDeadlineGenScopedToNewestWatcher verifies that a delayed clear
// from an older cancelled watcher cannot wipe a past deadline installed by a
// newer watcher.
func TestClearReadDeadlineGenScopedToNewestWatcher(t *testing.T) {
	cliConn, srvConn := net.Pipe()
	defer srvConn.Close()
	rec := &recordingDeadlineConn{Conn: cliConn}
	c := &Client{conn: rec}
	defer c.Close()

	gen1 := c.setReadDeadlinePast()
	require.NotZero(t, gen1)
	gen2 := c.setReadDeadlinePast()
	require.Greater(t, gen2, gen1)

	rec.mu.Lock()
	calls := append([]time.Time(nil), rec.readDeadlines...)
	rec.mu.Unlock()
	require.Len(t, calls, 2)
	assert.Equal(t, time.Unix(1, 0), calls[1])

	// A stale clear for gen1 must not touch the gen2 deadline.
	c.clearReadDeadlineGen(gen1)
	rec.mu.Lock()
	calls = append([]time.Time(nil), rec.readDeadlines...)
	rec.mu.Unlock()
	require.Len(t, calls, 2, "stale generation clear must not issue SetReadDeadline")
	c.connMu.RLock()
	current := c.readDeadlineGen
	c.connMu.RUnlock()
	assert.Equal(t, gen2, current)

	// Clearing the newest generation clears once; duplicate clears are no-ops.
	c.clearReadDeadlineGen(gen2)
	rec.mu.Lock()
	calls = append([]time.Time(nil), rec.readDeadlines...)
	rec.mu.Unlock()
	require.Len(t, calls, 3)
	assert.True(t, calls[2].IsZero())
	c.clearReadDeadlineGen(gen2)
	rec.mu.Lock()
	calls = append([]time.Time(nil), rec.readDeadlines...)
	rec.mu.Unlock()
	require.Len(t, calls, 3, "duplicate generation clear must be a no-op")
}

// TestReadUpdateSessionCtxZeroAllocs verifies a reused session context keeps
// ReadUpdate at zero allocations per call.
func TestReadUpdateSessionCtxZeroAllocs(t *testing.T) {
	pkt := makeFastPathUpdatePDU(64)
	c := newBenchRDPClient(&benchLoopConn{stream: pkt})
	defer c.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for range 2 {
		if _, err := c.ReadUpdate(ctx); err != nil {
			t.Fatalf("warmup ReadUpdate: %v", err)
		}
	}

	allocs := testing.AllocsPerRun(100, func() {
		if _, err := c.ReadUpdate(ctx); err != nil {
			panic(err)
		}
	})
	assert.Equal(t, float64(0), allocs)
}
