package rdp

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"math/big"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orkuhh/gordp/protocol/mcs"
	"github.com/orkuhh/gordp/protocol/tpkt"
	"github.com/orkuhh/gordp/protocol/x224"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartTLSCustomVerifyKeepsTLS12(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "rdp"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)

	var (
		mu       sync.Mutex
		versions []uint16
	)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MaxVersion:   tls.VersionTLS12,
		GetConfigForClient: func(chi *tls.ClientHelloInfo) (*tls.Config, error) {
			mu.Lock()
			versions = append([]uint16(nil), chi.SupportedVersions...)
			mu.Unlock()
			return nil, nil
		},
	})
	require.NoError(t, err)
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_ = c.(*tls.Conn).Handshake()
				time.Sleep(100 * time.Millisecond)
				c.Close()
			}()
		}
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer conn.Close()

	c := &Client{conn: conn}
	// Simulate remotedesktop/client.go configuring skipValidation=true alongside TOFU verifyCert.
	c.SetTLSConfig(true, "")
	c.SetCertificateCheck(func(*x509.Certificate) error { return nil })

	require.NoError(t, c.StartTLS())

	mu.Lock()
	offered := versions
	mu.Unlock()
	require.NotEmpty(t, offered)
	for _, v := range offered {
		assert.GreaterOrEqual(t, v, uint16(tls.VersionTLS12), "custom verify must not advertise legacy TLS %#x", v)
	}
}

func TestStartTLSForNLAPinsTLS12(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "rdp-nla"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)

	var (
		mu       sync.Mutex
		versions []uint16
	)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MinVersion:   tls.VersionTLS12,
		MaxVersion:   tls.VersionTLS13,
		GetConfigForClient: func(chi *tls.ClientHelloInfo) (*tls.Config, error) {
			mu.Lock()
			versions = append([]uint16(nil), chi.SupportedVersions...)
			mu.Unlock()
			return nil, nil
		},
	})
	require.NoError(t, err)
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_ = c.(*tls.Conn).Handshake()
				time.Sleep(100 * time.Millisecond)
				c.Close()
			}()
		}
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer conn.Close()

	c := &Client{conn: conn}
	c.SetTLSConfig(true, "")
	c.SetCertificateCheck(func(*x509.Certificate) error { return nil })

	require.NoError(t, c.startTLSForNLA())
	tlsConn, ok := c.conn.(*tls.Conn)
	require.True(t, ok)
	assert.Equal(t, uint16(tls.VersionTLS12), tlsConn.ConnectionState().Version)

	mu.Lock()
	offered := versions
	mu.Unlock()
	require.Equal(t, []uint16{tls.VersionTLS12}, offered, "NLA TLS must strictly negotiate TLS 1.2")
}

type framingConn struct {
	net.Conn
	writeMu sync.Mutex
	closed  atomic.Bool
	frames  [][]byte
}

func (f *framingConn) Read([]byte) (int, error) { return 0, net.ErrClosed }
func (f *framingConn) Write(p []byte) (int, error) {
	if !f.writeMu.TryLock() {
		return 0, errors.New("concurrent Write without lock")
	}
	defer f.writeMu.Unlock()
	if f.closed.Load() {
		return 0, net.ErrClosed
	}
	// Validate TPKT or fast-path input frame boundaries are intact. A write
	// may carry multiple coalesced TPKT packets; record each as its own frame.
	if len(p) >= 4 && p[0] == 0x03 && p[1] == 0x00 {
		for off := 0; off < len(p); {
			if len(p)-off < 4 || p[off] != 0x03 || p[off+1] != 0x00 {
				return 0, errors.New("corrupt TPKT header")
			}
			n := int(binary.BigEndian.Uint16(p[off+2 : off+4]))
			if n < 4 || off+n > len(p) {
				return 0, errors.New("corrupt TPKT length")
			}
			f.frames = append(f.frames, append([]byte(nil), p[off:off+n]...))
			off += n
		}
		return len(p), nil
	}
	cp := append([]byte(nil), p...)
	f.frames = append(f.frames, cp)
	return len(p), nil
}
func (f *framingConn) Close() error {
	f.closed.Store(true)
	return nil
}
func (f *framingConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (f *framingConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (f *framingConn) SetDeadline(time.Time) error      { return nil }
func (f *framingConn) SetReadDeadline(time.Time) error  { return nil }
func (f *framingConn) SetWriteDeadline(time.Time) error { return nil }

func TestConcurrentWriteAndClose(t *testing.T) {
	fc := &framingConn{}
	c := &Client{
		conn:         fc,
		userID:       1007,
		channelIDMap: map[string]uint16{"global": 1003, "cliprdr": 1004},
	}
	c.tpktLayer = tpkt.New(c)
	c.x224Layer = x224.New(c.tpktLayer)
	c.mcsLayer = mcs.New(c.x224Layer)

	var wg sync.WaitGroup
	errs := make(chan error, 128)
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			payload := bytes.Repeat([]byte{byte(id + 1)}, 2000) // forces multi-chunk SendChannel
			for range 20 {
				if err := c.SendChannel("cliprdr", payload); err != nil && !errors.Is(err, net.ErrClosed) {
					errs <- err
				}
				if err := c.SendInputEvents(1, []byte{1, 2, 3, 4, 5, 6, 7}); err != nil && !errors.Is(err, net.ErrClosed) {
					errs <- err
				}
			}
		}(g)
	}
	time.Sleep(5 * time.Millisecond)
	require.NoError(t, c.Close())
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("unexpected concurrent write error: %v", err)
	}
	_, err := c.Write([]byte{0x01})
	require.ErrorIs(t, err, net.ErrClosed)
}

func TestChannelDataSingleAndMultiChunkReuse(t *testing.T) {
	var got [][]byte
	c := &Client{
		channelIDMap: map[string]uint16{"testch": 1005},
	}
	c.AddChannel("testch", func(data []byte) {
		got = append(got, append([]byte(nil), data...))
	})

	// Single-chunk PDU should dispatch without populating ch.buf.
	pkt := make([]byte, 12)
	binary.LittleEndian.PutUint32(pkt[0:], 4)
	binary.LittleEndian.PutUint32(pkt[4:], uint32(ChannelFlagFirst|ChannelFlagLast))
	copy(pkt[8:], []byte{0xDE, 0xAD, 0xBE, 0xEF})

	handled, err := c.channelData(1005, bytes.NewBuffer(pkt))
	require.NoError(t, err)
	require.True(t, handled)
	require.Equal(t, [][]byte{{0xDE, 0xAD, 0xBE, 0xEF}}, got)

	ch := c.staticByID[1005]
	require.NotNil(t, ch)
	require.Equal(t, 0, cap(ch.buf))

	// Small multi-chunk PDU (<64 KB) reuses backing array across calls.
	mkChunk := func(total int, flags ChannelFlag, payload []byte) *bytes.Buffer {
		b := make([]byte, 8+len(payload))
		binary.LittleEndian.PutUint32(b[0:], uint32(total))
		binary.LittleEndian.PutUint32(b[4:], uint32(flags))
		copy(b[8:], payload)
		return bytes.NewBuffer(b)
	}
	handled, err = c.channelData(1005, mkChunk(6, ChannelFlagFirst, []byte{1, 2, 3}))
	require.NoError(t, err)
	require.True(t, handled)
	handled, err = c.channelData(1005, mkChunk(6, ChannelFlagLast, []byte{4, 5, 6}))
	require.NoError(t, err)
	require.True(t, handled)
	require.Equal(t, []byte{1, 2, 3, 4, 5, 6}, got[1])
	require.GreaterOrEqual(t, cap(ch.buf), 6)
	require.Empty(t, ch.buf)

	// Multi-chunk PDU within 256 KiB retention cap retains ch.buf.
	medHalf := bytes.Repeat([]byte{0x55}, 40<<10)
	handled, err = c.channelData(1005, mkChunk(80<<10, ChannelFlagFirst, medHalf))
	require.NoError(t, err)
	require.True(t, handled)
	handled, err = c.channelData(1005, mkChunk(80<<10, ChannelFlagLast, medHalf))
	require.NoError(t, err)
	require.True(t, handled)
	require.Len(t, got[2], 80<<10)
	require.GreaterOrEqual(t, cap(ch.buf), 80<<10)
	require.Empty(t, ch.buf)

	// Huge multi-chunk PDU (>256 KiB) releases ch.buf after completion.
	bigHalf := bytes.Repeat([]byte{0x77}, 150<<10)
	handled, err = c.channelData(1005, mkChunk(300<<10, ChannelFlagFirst, bigHalf))
	require.NoError(t, err)
	require.True(t, handled)
	handled, err = c.channelData(1005, mkChunk(300<<10, ChannelFlagLast, bigHalf))
	require.NoError(t, err)
	require.True(t, handled)
	require.Len(t, got[3], 300<<10)
	require.Nil(t, ch.buf)

	// Unknown channel ID returns handled=false.
	handled, err = c.channelData(1999, bytes.NewBuffer([]byte{1, 2}))
	require.NoError(t, err)
	require.False(t, handled)
}
