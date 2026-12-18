package rdp

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"testing"
	"time"
)

// tlsServer serves TLS with a self-signed certificate, returning its
// address and certificate.
func tlsServer(t *testing.T) (string, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "rdp"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MaxVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_ = c.(*tls.Conn).Handshake()
				time.Sleep(200 * time.Millisecond)
				c.Close()
			}()
		}
	}()
	return ln.Addr().String(), cert
}

func TestCertificateCheck(t *testing.T) {
	addr, cert := tlsServer(t)
	refused := errors.New("refused")
	for _, nla := range []bool{false, true} {
		dial := func(check func(*x509.Certificate) error) error {
			conn, err := net.Dial("tcp", addr)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			c := &Client{conn: conn}
			c.SetCertificateCheck(check)
			if nla {
				return c.startTLSForNLA()
			}
			return c.StartTLS()
		}
		var seen *x509.Certificate
		if err := dial(func(c *x509.Certificate) error { seen = c; return nil }); err != nil {
			t.Fatalf("nla %v: accepted certificate: %v", nla, err)
		}
		if seen == nil || !seen.Equal(cert) {
			t.Errorf("nla %v: check saw another certificate", nla)
		}
		if err := dial(func(*x509.Certificate) error { return refused }); !errors.Is(err, refused) {
			t.Errorf("nla %v: refusal: %v", nla, err)
		}
	}
}

func TestSessionOptions(t *testing.T) {
	var o sessionOptions
	if o.layout() != 0x0409 {
		t.Errorf("default layout %#x", o.layout())
	}
	if d, v := o.scale(); d != 100 || v != 100 {
		t.Errorf("default scale %d %d", d, v)
	}
	o = sessionOptions{keyboardLayout: 0x0415, desktopScale: 150, deviceScale: 140}
	if d, v := o.scale(); o.layout() != 0x0415 || d != 150 || v != 140 {
		t.Errorf("options %#x %d %d", o.layout(), d, v)
	}
}

func TestSendChannelShowProtocol(t *testing.T) {
	var sent [][]byte
	c := &Client{
		userID:       1001,
		channelIDMap: map[string]uint16{"cliprdr": 1004, "drdynvc": 1005},
		mcsLayer: &MockMCSLayer{SendFunc: func(_, _ uint16, data []byte) error {
			sent = append(sent, data)
			return nil
		}},
	}
	if err := c.SendChannel("cliprdr", []byte{1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := c.SendChannel("drdynvc", []byte{3}); err != nil {
		t.Fatal(err)
	}
	flags := func(p []byte) uint32 { return uint32(p[4]) | uint32(p[5])<<8 | uint32(p[6])<<16 | uint32(p[7])<<24 }
	if got := flags(sent[0]); got != uint32(ChannelFlagFirst|ChannelFlagLast|ChannelFlagShowProtocol) {
		t.Errorf("cliprdr flags %#x", got)
	}
	if got := flags(sent[1]); got != uint32(ChannelFlagFirst|ChannelFlagLast) {
		t.Errorf("drdynvc flags %#x", got)
	}
}
