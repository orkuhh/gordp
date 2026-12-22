package rdp

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"io"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/orkuhh/gordp/protocol/audio"
	"github.com/orkuhh/gordp/protocol/drdynvc"
	"github.com/orkuhh/gordp/protocol/pdu"
	"github.com/orkuhh/gordp/protocol/tpkt"
	"github.com/orkuhh/gordp/protocol/x224"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConnectionInitiationNLANoSilentDowngrade(t *testing.T) {
	cliConn, srvConn := net.Pipe()
	defer cliConn.Close()
	defer srvConn.Close()

	var requestedOnWire uint32
	done := make(chan struct{})
	go func() {
		defer close(done)
		srvTPKT := tpkt.New(srvConn)
		if r, err := srvTPKT.Receive(); err == nil {
			reqBytes, _ := io.ReadAll(r)
			// X.224 CR (7 bytes) + Cookie optional + RDP_NEG_REQ (8 bytes at tail).
			if len(reqBytes) >= 8 {
				requestedOnWire = binary.LittleEndian.Uint32(reqBytes[len(reqBytes)-4:])
			}
		}
		// Server attempts to downgrade NLA to plain SSL (0x01).
		cc := []byte{
			0x0e, 0xd0, 0x00, 0x00, 0x00, 0x00, 0x00,
			0x02, 0x00, 0x08, 0x00, 0x01, 0x00, 0x00, 0x00,
		}
		_ = srvTPKT.Send(cc)
	}()

	tpktLayer := tpkt.New(cliConn)
	c := &Client{
		conn:             cliConn,
		tpktLayer:        tpktLayer,
		x224Layer:        x224.New(tpktLayer),
		selectedProtocol: pdu.NegotiationProtocolHybrid,
		useNLA:           true,
	}
	err := c.connectionInitiation()
	<-done

	assert.Equal(t, uint32(pdu.NegotiationProtocolSSL|pdu.NegotiationProtocolHybrid), requestedOnWire,
		"useNLA must request PROTOCOL_SSL|PROTOCOL_HYBRID per MS-RDPBCGR 2.2.1.1.1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "downgrade")
}

func TestValidateSelectedProtocolRejectsHybridEx(t *testing.T) {
	err := ValidateSelectedProtocol(pdu.NegotiationProtocolHybridEx, pdu.NegotiationProtocolHybridEx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "HYBRID_EX")

	err = ValidateSelectedProtocol(
		pdu.NegotiationProtocolHybrid|pdu.NegotiationProtocolHybridEx,
		pdu.NegotiationProtocolHybrid|pdu.NegotiationProtocolHybridEx,
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "HYBRID_EX")

	require.NoError(t, ValidateSelectedProtocol(pdu.NegotiationProtocolHybrid, pdu.NegotiationProtocolHybrid))
	require.NoError(t, ValidateSelectedProtocol(pdu.NegotiationProtocolSSL, pdu.NegotiationProtocolSSL))
}

func TestNormalizeRDPAddrAndServerName(t *testing.T) {
	tests := []struct {
		input    string
		wantAddr string
		wantHost string
		wantSNI  string
	}{
		{"rdp.example.com", "rdp.example.com:3389", "rdp.example.com", "rdp.example.com"},
		{"rdp.example.com:3390", "rdp.example.com:3390", "rdp.example.com", "rdp.example.com"},
		{"rdp.example.com:", "rdp.example.com:3389", "rdp.example.com", "rdp.example.com"},
		{"127.0.0.1", "127.0.0.1:3389", "127.0.0.1", ""},
		{"127.0.0.1:3390", "127.0.0.1:3390", "127.0.0.1", ""},
		{"::1", "[::1]:3389", "::1", ""},
		{"[::1]", "[::1]:3389", "::1", ""},
		{"[::1]:3390", "[::1]:3390", "::1", ""},
		{"2001:db8::1", "[2001:db8::1]:3389", "2001:db8::1", ""},
		{"fe80::1%en0", "[fe80::1%en0]:3389", "fe80::1%en0", ""},
		{"[fe80::1%en0]:3390", "[fe80::1%en0]:3390", "fe80::1%en0", ""},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			addr, host := normalizeRDPAddr(tt.input)
			assert.Equal(t, tt.wantAddr, addr)
			assert.Equal(t, tt.wantHost, host)
			c := &Client{dialHost: host}
			assert.Equal(t, tt.wantSNI, c.getServerName())
		})
	}
}

type stubAddrConn struct {
	net.Conn
	remote net.Addr
}

func (s stubAddrConn) RemoteAddr() net.Addr { return s.remote }

type stubAddr string

func (a stubAddr) Network() string { return "tcp" }
func (a stubAddr) String() string  { return string(a) }

func TestResolveTLSServerName(t *testing.T) {
	cli, srv := net.Pipe()
	defer cli.Close()
	defer srv.Close()

	tests := []struct {
		name           string
		tlsServerName  string
		dialHost       string
		conn           net.Conn
		allowSynthetic bool
		want           string
	}{
		{"explicit_override", "override.example", "fe80::1%en0", cli, false, "override.example"},
		{"dns_host_strict", "", "rdp.example.com", cli, false, "rdp.example.com"},
		{"ipv4_strict", "", "127.0.0.1", cli, false, "127.0.0.1"},
		{"zoned_ipv6_strict_strips_zone", "", "fe80::1%en0", cli, false, "fe80::1"},
		{"zoned_ipv6_synthetic_strips_zone", "", "fe80::1%en0", cli, true, "fe80::1"},
		{"no_host_strict_no_synthetic", "", "", cli, false, ""},
		{"no_host_allow_synthetic", "", "", cli, true, "rdp-server"},
		{"remote_zoned_ipv6_strict", "", "", stubAddrConn{Conn: cli, remote: stubAddr("[fe80::1%en0]:3389")}, false, "fe80::1"},
		{"remote_hostname_strict_ignored", "", "", stubAddrConn{Conn: cli, remote: stubAddr("host.example:3389")}, false, ""},
		{"remote_hostname_synthetic_allowed", "", "", stubAddrConn{Conn: cli, remote: stubAddr("host.example:3389")}, true, "host.example"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := &Client{tlsServerName: tc.tlsServerName, dialHost: tc.dialHost}
			assert.Equal(t, tc.want, c.resolveTLSServerName(tc.conn, tc.allowSynthetic))
		})
	}
}

func TestParseRSAPublicKeyBlobValidation(t *testing.T) {
	makeBlob := func(keyLen, bitLen, exp uint32, modulusBE []byte) []byte {
		b := make([]byte, 20+len(modulusBE))
		binary.LittleEndian.PutUint32(b[0:], rsaMagic)
		binary.LittleEndian.PutUint32(b[4:], keyLen)
		binary.LittleEndian.PutUint32(b[8:], bitLen)
		binary.LittleEndian.PutUint32(b[16:], exp)
		copy(b[20:], reverse(modulusBE))
		return b
	}

	// Valid 1024-bit RSA key passes.
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	mod := key.N.FillBytes(make([]byte, 128))
	pub, err := parseRSAPublicKeyBlob(makeBlob(128, 1024, uint32(key.E), mod))
	require.NoError(t, err)
	assert.Equal(t, key.N, pub.N)
	assert.Equal(t, key.E, pub.E)

	// Invalid cases fail closed.
	invalid := []struct {
		name string
		blob []byte
	}{
		{"bitLen not multiple of 8", makeBlob(128, 1023, 65537, mod)},
		{"keyLen smaller than modLen", makeBlob(64, 1024, 65537, mod)},
		{"exp zero", makeBlob(128, 1024, 0, mod)},
		{"exp even", makeBlob(128, 1024, 65536, mod)},
		{"exp one", makeBlob(128, 1024, 1, mod)},
		{"zero modulus", makeBlob(128, 1024, 65537, make([]byte, 128))},
		{"too small modulus (<512 bits)", makeBlob(32, 256, 65537, big.NewInt(1).Lsh(big.NewInt(1), 255).FillBytes(make([]byte, 32)))},
		{"oversized modulus (>16384 bits)", makeBlob(2049, 16392, 65537, big.NewInt(1).Lsh(big.NewInt(1), 16391).FillBytes(make([]byte, 2049)))},
		{"truncated modulus", makeBlob(128, 1024, 65537, mod[:64])},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseRSAPublicKeyBlob(tc.blob)
			require.Error(t, err)
		})
	}
}

func TestParseServerCertificateV2RSAValidation(t *testing.T) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "licensing-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	wrapV2 := func(der []byte) []byte {
		out := make([]byte, 0, 12+len(der))
		out = binary.LittleEndian.AppendUint32(out, certChainVersion2)
		out = binary.LittleEndian.AppendUint32(out, 1)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(der)))
		return append(out, der...)
	}

	makeV2Cert := func(pub *rsa.PublicKey) []byte {
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, caKey)
		require.NoError(t, err)
		return wrapV2(der)
	}

	validKey, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	got, err := parseServerCertificate(makeV2Cert(&validKey.PublicKey))
	require.NoError(t, err)
	assert.Equal(t, validKey.N, got.N)

	smallMod := new(big.Int).Or(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(1))
	hugeMod := new(big.Int).Or(new(big.Int).Lsh(big.NewInt(1), 16391), big.NewInt(1))

	invalid := []struct {
		name string
		pub  *rsa.PublicKey
	}{
		{"small_modulus_256", &rsa.PublicKey{N: smallMod, E: 65537}},
		{"oversized_modulus_16392", &rsa.PublicKey{N: hugeMod, E: 65537}},
		{"even_exponent", &rsa.PublicKey{N: validKey.N, E: 65536}},
		{"exponent_one", &rsa.PublicKey{N: validKey.N, E: 1}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseServerCertificate(makeV2Cert(tc.pub))
			require.Error(t, err)
		})
	}
}

func TestParseLicensingPDUFailsClosed(t *testing.T) {
	// Security header (secLicensePkt) + preamble with invalid size=2 (<4).
	raw := []byte{0x80, 0x00, 0x00, 0x00, licenseErrorAlert, preambleVersion3, 0x02, 0x00, 0x00, 0x00}
	_, _, err := parseLicensingPDU(raw)
	require.Error(t, err)

	// Invalid size=100 (> len(pre)).
	raw[6], raw[7] = 100, 0
	_, _, err = parseLicensingPDU(raw)
	require.Error(t, err)
}

func TestAudioHandlerSkipsVolumeForCompressedAndRaceSafe(t *testing.T) {
	client := &Client{
		channelIDMap: map[string]uint16{audio.ChannelRDPSND: 1006},
		mcsLayer:     &MockMCSLayer{SendFunc: func(_, _ uint16, _ []byte) error { return nil }},
	}
	h := NewAudioHandler(client)
	h.Enable()

	// Set non-unity volume (muted).
	volBody := make([]byte, 4)
	binary.LittleEndian.PutUint16(volBody[0:2], 0x0000)
	binary.LittleEndian.PutUint16(volBody[2:4], 0x0000)
	require.NoError(t, h.handleSetVolume(volBody))

	// Configure MP3 format and AAC format.
	h.clientFormats = []audio.AudioFormat{
		{FormatTag: audio.WAVE_FORMAT_MPEGLAYER3, Channels: 2, SamplesPerSec: 44100, BitsPerSample: 16},
		{FormatTag: audio.WAVE_FORMAT_AAC, Channels: 2, SamplesPerSec: 48000, BitsPerSample: 16},
		{FormatTag: audio.WAVE_FORMAT_PCM, Channels: 2, SamplesPerSec: 44100, BitsPerSample: 16},
	}
	h.selectedFormat = 0

	var got [][]byte
	h.SetCallback(func(data []byte, _ *audio.AudioFormat, _ uint16) {
		got = append(got, append([]byte(nil), data...))
	})

	raw := []byte{0xFF, 0xFB, 0x90, 0x64, 0x12, 0x34}
	h.deliver(raw, 0, 1) // MP3: must NOT be modified
	h.deliver(raw, 1, 2) // AAC: must NOT be modified
	h.deliver(raw, 2, 3) // PCM: muted to zero

	require.Len(t, got, 3)
	assert.Equal(t, raw, got[0], "MP3 payload must not be scaled by ApplyPCMVolume")
	assert.Equal(t, raw, got[1], "AAC payload must not be scaled by ApplyPCMVolume")
	assert.Equal(t, make([]byte, len(raw)), got[2], "PCM payload should be muted at volume 0")

	// ApplyPCMVolume returns input unchanged for unsupported bitsPerSample.
	orig := []byte{1, 2, 3, 4}
	assert.Equal(t, orig, ApplyPCMVolume(orig, 2, 24, 0x1000, 0x1000))

	// GetSelectedFormat returns a deep copy so mutations (including ExtraData)
	// don't affect internal state.
	h.clientFormats[0].ExtraData = []byte{0xAA, 0xBB}
	f := h.GetSelectedFormat()
	require.NotNil(t, f)
	f.Channels = 99
	f.ExtraData[0] = 0x00
	assert.Equal(t, uint16(2), h.GetSelectedFormat().Channels)
	assert.Equal(t, []byte{0xAA, 0xBB}, h.GetSelectedFormat().ExtraData)

	// EnableAudio initializes audioHandler even if rdpsnd is already in channels.
	c2 := &Client{channels: []string{audio.ChannelRDPSND}}
	c2.EnableAudio()
	require.NotNil(t, c2.GetAudioHandler())
	assert.True(t, c2.GetAudioHandler().IsEnabled())

	// Concurrent AudioHandler access must be race-free under -race.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				h.SetPreferPCM(false)
				h.Enable()
				_ = h.IsEnabled()
				_ = h.GetSelectedFormat()
				_, _ = h.Volume()
				h.SetCallback(func([]byte, *audio.AudioFormat, uint16) {})
				_ = h.handleSetVolume(volBody)
				h.deliver(raw, 0, 10)
			}
		}()
	}
	wg.Wait()
}

func TestRequestResizeRejectsNonPositive(t *testing.T) {
	c := &Client{}
	c.EnableDisplayControl()

	require.Error(t, c.RequestResize(0, 720))
	require.Error(t, c.RequestResize(-1, 720))
	require.Error(t, c.RequestResize(1280, 0))
	require.Error(t, c.RequestResize(1280, -100))
}

func TestChannelDataNilHandlerOrphanAndTruncated(t *testing.T) {
	c := &Client{channelIDMap: map[string]uint16{"nilch": 1008}}
	c.AddChannel("nilch", nil)
	c.rebuildStaticByID()

	mkPkt := func(total uint32, flags ChannelFlag, payload []byte) []byte {
		b := make([]byte, 8+len(payload))
		binary.LittleEndian.PutUint32(b[0:], total)
		binary.LittleEndian.PutUint32(b[4:], uint32(flags))
		copy(b[8:], payload)
		return b
	}

	// Nil handler does not panic on single-chunk or empty payload.
	handled, err := c.channelDataBytes(1008, mkPkt(0, ChannelFlagFirst|ChannelFlagLast, nil))
	require.NoError(t, err)
	require.True(t, handled)

	handled, err = c.channelDataBytes(1008, mkPkt(2, ChannelFlagFirst|ChannelFlagLast, []byte{1, 2}))
	require.NoError(t, err)
	require.True(t, handled)

	// Orphan Last chunk is ignored safely.
	handled, err = c.channelDataBytes(1008, mkPkt(4, ChannelFlagLast, []byte{3, 4}))
	require.NoError(t, err)
	require.True(t, handled)

	// Truncated single-chunk PDU returns an error.
	handled, err = c.channelDataBytes(1008, mkPkt(10, ChannelFlagFirst|ChannelFlagLast, []byte{1, 2}))
	require.Error(t, err)
	require.True(t, handled)

	// Truncated multi-chunk PDU returns an error and resets state.
	handled, err = c.channelDataBytes(1008, mkPkt(10, ChannelFlagFirst, []byte{1, 2}))
	require.NoError(t, err)
	require.True(t, handled)
	handled, err = c.channelDataBytes(1008, mkPkt(10, ChannelFlagLast, []byte{3, 4}))
	require.Error(t, err)
	require.True(t, handled)

	// Intermediate chunks exceeding declared total + padding cap fail closed
	// rather than buffering up to maxDynamicMessage.
	handled, err = c.channelDataBytes(1008, mkPkt(16, ChannelFlagFirst, bytes.Repeat([]byte{1}, 16)))
	require.NoError(t, err)
	require.True(t, handled)
	handled, err = c.channelDataBytes(1008, mkPkt(16, 0, bytes.Repeat([]byte{2}, 4097)))
	require.Error(t, err)
	require.True(t, handled)
	assert.False(t, c.staticByID[1008].active)
	assert.Nil(t, c.staticByID[1008].buf)

	// Minor trailing padding within the cap still reassembles and trims to total.
	var reassembled []byte
	c.AddChannel("padch", func(p []byte) { reassembled = append([]byte(nil), p...) })
	c.channelIDMap["padch"] = 1010
	c.rebuildStaticByID()
	wantPayload := bytes.Repeat([]byte{0x42}, 16)
	handled, err = c.channelDataBytes(1010, mkPkt(16, ChannelFlagFirst, wantPayload[:8]))
	require.NoError(t, err)
	require.True(t, handled)
	handled, err = c.channelDataBytes(1010, mkPkt(16, ChannelFlagLast, append(append([]byte(nil), wantPayload[8:]...), 0xDE, 0xAD, 0xBE, 0xEF)))
	require.NoError(t, err)
	require.True(t, handled)
	assert.Equal(t, wantPayload, reassembled)
}

func TestDisplayControlSingleChunkDataFirstTruncatesToTotal(t *testing.T) {
	var got []byte
	c := &Client{}
	c.EnableGraphics(GraphicsHandler{
		Data: func(p []byte) { got = append([]byte(nil), p...) },
	})
	h := NewDisplayControlHandler(c)
	h.gfxChannelID = 5

	// Single-chunk DYNVC_DATA_FIRST with total=6 (2-byte ZGFX header + 4-byte payload)
	// plus 5 trailing padding bytes that must be sliced off.
	hdr := drdynvc.Header{CbChID: 0, Sp: 0, Cmd: drdynvc.CmdDataFirst}
	pkt := []byte{
		hdr.Serialize(), 5, 6, // header, channelID=5, total=6
		0xe0, 0x04, 'O', 'K', '!', '?', // 6 valid bytes
		0xDE, 0xAD, 0xBE, 0xEF, 0x99, // trailing padding bytes
	}
	require.NoError(t, h.HandleDRDYNVC(pkt))
	assert.Equal(t, []byte("OK!?"), got)
}

func TestReadServerUserDataMissingNetworkData(t *testing.T) {
	c := &Client{}
	err := c.readServerUserData(bytes.NewReader(nil))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ServerNetworkData")
}

func TestGetUpdateEmptyPayloadSafety(t *testing.T) {
	// autodetectOrBytes and channelDataBytes with empty non-nil slices must not crash.
	c := &Client{channelIDMap: map[string]uint16{"test": 1009}}
	c.AddChannel("test", func([]byte) {})
	c.rebuildStaticByID()

	handled, err := c.channelDataBytes(1009, []byte{})
	require.Error(t, err)
	require.True(t, handled)

	_, handled, err = c.autodetectOrBytes([]byte{})
	require.NoError(t, err)
	assert.False(t, handled)
}
