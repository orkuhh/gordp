package auth

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"testing"
	"time"
)

func selfSignedCertDER(t *testing.T, key any, sigAlg x509.SignatureAlgorithm) []byte {
	t.Helper()
	var pub any
	switch k := key.(type) {
	case *rsa.PrivateKey:
		pub = &k.PublicKey
	case *ecdsa.PrivateKey:
		pub = &k.PublicKey
	case ed25519.PrivateKey:
		pub = k.Public()
	default:
		t.Fatalf("unsupported key type %T", key)
	}
	tmpl := &x509.Certificate{
		SerialNumber:       big.NewInt(1),
		Subject:            pkix.Name{CommonName: "rdp.example.test"},
		NotBefore:          time.Now().Add(-time.Hour),
		NotAfter:           time.Now().Add(time.Hour),
		SignatureAlgorithm: sigAlg,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		t.Fatalf("x509.CreateCertificate(%v): %v", sigAlg, err)
	}
	return der
}

func expectedTLSServerEndPointCBT(certDER []byte, certHash []byte) []byte {
	appData := append([]byte("tls-server-end-point:"), certHash...)
	var header [20]byte
	binary.LittleEndian.PutUint32(header[16:20], uint32(len(appData)))
	h := md5.New()
	h.Write(header[:])
	h.Write(appData)
	return h.Sum(nil)
}

func TestComputeTLSServerEndPointCBT(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}

	cases := []struct {
		name     string
		certDER  []byte
		hashFunc func([]byte) []byte
	}{
		{
			name:     "SHA1WithRSA uses SHA-256",
			certDER:  selfSignedCertDER(t, rsaKey, x509.SHA1WithRSA),
			hashFunc: func(b []byte) []byte { s := sha256.Sum256(b); return s[:] },
		},
		{
			name:     "SHA256WithRSA uses SHA-256",
			certDER:  selfSignedCertDER(t, rsaKey, x509.SHA256WithRSA),
			hashFunc: func(b []byte) []byte { s := sha256.Sum256(b); return s[:] },
		},
		{
			name:     "SHA384WithRSA uses SHA-384",
			certDER:  selfSignedCertDER(t, rsaKey, x509.SHA384WithRSA),
			hashFunc: func(b []byte) []byte { s := sha512.Sum384(b); return s[:] },
		},
		{
			name:     "SHA512WithRSA uses SHA-512",
			certDER:  selfSignedCertDER(t, rsaKey, x509.SHA512WithRSA),
			hashFunc: func(b []byte) []byte { s := sha512.Sum512(b); return s[:] },
		},
		{
			name:     "ECDSAWithSHA384 uses SHA-384",
			certDER:  selfSignedCertDER(t, ecKey, x509.ECDSAWithSHA384),
			hashFunc: func(b []byte) []byte { s := sha512.Sum384(b); return s[:] },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ComputeTLSServerEndPointCBT(tc.certDER)
			if err != nil {
				t.Fatalf("ComputeTLSServerEndPointCBT: %v", err)
			}
			want := expectedTLSServerEndPointCBT(tc.certDER, tc.hashFunc(tc.certDER))
			if len(got) != 16 || !bytes.Equal(got, want) {
				t.Fatalf("CBT = %x, want %x", got, want)
			}
		})
	}

	if _, err := ComputeTLSServerEndPointCBT([]byte("not-a-cert")); err == nil {
		t.Fatal("ComputeTLSServerEndPointCBT accepted invalid DER")
	}

	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	edCertDER := selfSignedCertDER(t, edKey, x509.PureEd25519)
	if _, err := ComputeTLSServerEndPointCBT(edCertDER); err == nil {
		t.Fatal("ComputeTLSServerEndPointCBT accepted PureEd25519 certificate")
	}
}

func parseAVPairs(t *testing.T, targetInfo []byte) map[AVPairID][]byte {
	t.Helper()
	pairs := make(map[AVPairID][]byte)
	offset := 0
	for offset+4 <= len(targetInfo) {
		avID := AVPairID(binary.LittleEndian.Uint16(targetInfo[offset:]))
		avLen := int(binary.LittleEndian.Uint16(targetInfo[offset+2:]))
		offset += 4
		if avID == AVPairEOL {
			return pairs
		}
		if offset+avLen > len(targetInfo) {
			t.Fatalf("truncated AV_PAIR id=0x%04x len=%d", avID, avLen)
		}
		pairs[avID] = targetInfo[offset : offset+avLen]
		offset += avLen
	}
	t.Fatalf("targetInfo missing MsvAvEOL")
	return nil
}

func TestNTLMv2ChannelBindingsMICAndWorkstation(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	certDER := selfSignedCertDER(t, rsaKey, x509.SHA256WithRSA)
	cbt, err := ComputeTLSServerEndPointCBT(certDER)
	if err != nil {
		t.Fatalf("ComputeTLSServerEndPointCBT: %v", err)
	}

	// Build a TargetInfo with NbDomainName + EOL (no Timestamp, no Flags) to verify
	// channel bindings alone trigger MsvAvFlags=0x02, MsvAvChannelBindings, and MIC.
	var ti bytes.Buffer
	nbDom := unicodeEncode("CORP")
	_ = binary.Write(&ti, binary.LittleEndian, uint16(AVPairNbDomainName))
	_ = binary.Write(&ti, binary.LittleEndian, uint16(len(nbDom)))
	ti.Write(nbDom)
	writeAVPairEOL(&ti)
	challenge := buildValidChallenge(ti.Bytes(), 56)

	n := NewNTLMv2("CORP", "alice", "SecretPass1!")
	n.SetWorkstation("CLIENT-PC")
	n.SetChannelBindings(cbt)
	// Mutating caller's CBT slice must not affect NTLMv2 state.
	cbtCopy := append([]byte(nil), cbt...)
	cbt[0] ^= 0xFF

	negMsg := n.NegotiateMessage()
	authMsg, sec, err := n.AuthenticateMessage(challenge)
	if err != nil {
		t.Fatalf("AuthenticateMessage: %v", err)
	}
	if sec == nil {
		t.Fatal("AuthenticateMessage returned nil Security")
	}

	// Extract NtChallengeResponse, Workstation, and EncryptedRandomSessionKey from Type 3 header.
	ntLen := int(binary.LittleEndian.Uint16(authMsg[20:22]))
	ntOff := int(binary.LittleEndian.Uint32(authMsg[24:28]))
	ntResp := authMsg[ntOff : ntOff+ntLen]

	wsLen := int(binary.LittleEndian.Uint16(authMsg[44:46]))
	wsOff := int(binary.LittleEndian.Uint32(authMsg[48:52]))
	wantWS := unicodeEncode("CLIENT-PC")
	if !bytes.Equal(authMsg[wsOff:wsOff+wsLen], wantWS) {
		t.Fatalf("workstation = %x, want %x", authMsg[wsOff:wsOff+wsLen], wantWS)
	}

	keyLen := int(binary.LittleEndian.Uint16(authMsg[52:54]))
	keyOff := int(binary.LittleEndian.Uint32(authMsg[56:60]))
	encSessionKey := authMsg[keyOff : keyOff+keyLen]

	// Inside NtChallengeResponse: NTProofStr(16) || RespType/Hi/Reserved(8) || TimeStamp(8) || ClientChallenge(8) || Reserved(4) || AvPairs || Reserved(4).
	if len(ntResp) < 16+28+4 {
		t.Fatalf("NtChallengeResponse too short: %d", len(ntResp))
	}
	ntProofStr := ntResp[:16]
	avBytes := ntResp[16+28 : len(ntResp)-4]
	pairs := parseAVPairs(t, avBytes)

	flagsVal, ok := pairs[AVPairFlags]
	if !ok || len(flagsVal) != 4 || binary.LittleEndian.Uint32(flagsVal)&avFlagMICProvided == 0 {
		t.Fatalf("MsvAvFlags = %x (present=%v), want MIC_PROVIDED set", flagsVal, ok)
	}
	gotCBT, ok := pairs[AVPairChannelBindings]
	if !ok || !bytes.Equal(gotCBT, cbtCopy) {
		t.Fatalf("MsvAvChannelBindings = %x (present=%v), want %x", gotCBT, ok, cbtCopy)
	}

	// Recover ExportedSessionKey and verify MIC over NEGOTIATE || CHALLENGE || AUTH_WITH_ZERO_MIC.
	sessionBaseKey := hmacMD5(n.respKeyNT, ntProofStr)
	exportedKey := make([]byte, 16)
	rc, err := rc4.NewCipher(sessionBaseKey)
	if err != nil {
		t.Fatalf("rc4.NewCipher: %v", err)
	}
	rc.XORKeyStream(exportedKey, encSessionKey)

	authZeroMIC := append([]byte(nil), authMsg...)
	clear(authZeroMIC[72:88])
	h := hmac.New(md5.New, exportedKey)
	h.Write(negMsg)
	h.Write(challenge)
	h.Write(authZeroMIC)
	wantMIC := h.Sum(nil)[:16]
	if !bytes.Equal(authMsg[72:88], wantMIC) {
		t.Fatalf("MIC = %x, want %x", authMsg[72:88], wantMIC)
	}

	// Clearing channel bindings removes them from subsequent calls.
	n.SetChannelBindings(nil)
	authCleared, _, err := n.AuthenticateMessage(challenge)
	if err != nil {
		t.Fatalf("AuthenticateMessage after clear: %v", err)
	}
	if !bytes.Equal(authCleared[72:88], make([]byte, 16)) {
		t.Fatalf("MIC after clearing CBT = %x, want zero", authCleared[72:88])
	}
}

func TestModifyTargetInfoReplacesExistingPairs(t *testing.T) {
	oldCBT := bytes.Repeat([]byte{0x11}, 16)
	newCBT := bytes.Repeat([]byte{0x22}, 16)
	var ti bytes.Buffer
	writeAVPairFlags(&ti, 0x00000001)
	writeAVPairChannelBindings(&ti, oldCBT)
	writeAVPairEOL(&ti)
	orig := append([]byte(nil), ti.Bytes()...)

	got := modifyTargetInfo(ti.Bytes(), true, newCBT)
	if !bytes.Equal(ti.Bytes(), orig) {
		t.Fatal("modifyTargetInfo mutated input TargetInfo")
	}
	pairs := parseAVPairs(t, got)
	if gotFlags := binary.LittleEndian.Uint32(pairs[AVPairFlags]); gotFlags != 0x00000003 {
		t.Fatalf("MsvAvFlags = 0x%x, want 0x3", gotFlags)
	}
	if !bytes.Equal(pairs[AVPairChannelBindings], newCBT) {
		t.Fatalf("MsvAvChannelBindings = %x, want %x", pairs[AVPairChannelBindings], newCBT)
	}
}

func TestModifyTargetInfoTruncatedTrailingBytesWithoutEOL(t *testing.T) {
	cbt := bytes.Repeat([]byte{0xAB}, 16)
	nbDom := unicodeEncode("CORP")

	var base bytes.Buffer
	_ = binary.Write(&base, binary.LittleEndian, uint16(AVPairNbDomainName))
	_ = binary.Write(&base, binary.LittleEndian, uint16(len(nbDom)))
	base.Write(nbDom)

	cases := []struct {
		name  string
		extra []byte
	}{
		{
			name:  "trailing partial header",
			extra: []byte{0x03, 0x00, 0x08},
		},
		{
			name:  "trailing truncated av pair value",
			extra: []byte{0x03, 0x00, 0x10, 0x00, 0xAA, 0xBB},
		},
		{
			name:  "trailing single garbage byte",
			extra: []byte{0xFF},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ti := append(append([]byte(nil), base.Bytes()...), tc.extra...)
			orig := append([]byte(nil), ti...)

			got := modifyTargetInfo(ti, true, cbt)
			if !bytes.Equal(ti, orig) {
				t.Fatal("modifyTargetInfo mutated input TargetInfo")
			}

			pairs := parseAVPairs(t, got)
			if !bytes.Equal(pairs[AVPairNbDomainName], nbDom) {
				t.Fatalf("MsvAvNbDomainName = %x, want %x", pairs[AVPairNbDomainName], nbDom)
			}
			if gotFlags := binary.LittleEndian.Uint32(pairs[AVPairFlags]); gotFlags != avFlagMICProvided {
				t.Fatalf("MsvAvFlags = 0x%x, want 0x%x", gotFlags, avFlagMICProvided)
			}
			if !bytes.Equal(pairs[AVPairChannelBindings], cbt) {
				t.Fatalf("MsvAvChannelBindings = %x, want %x", pairs[AVPairChannelBindings], cbt)
			}
		})
	}
}

func TestAuthenticateMessageVersionField(t *testing.T) {
	cases := []struct {
		name        string
		flags       uint32
		wantVersion []byte
	}{
		{
			name:        "version flag clear zeros version field",
			flags:       uint32(FlagNegotiateUnicode),
			wantVersion: make([]byte, 8),
		},
		{
			name:        "version flag set writes version field",
			flags:       uint32(FlagNegotiateUnicode | FlagNegotiateVersion),
			wantVersion: []byte{0x06, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0F},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			challenge := buildValidChallenge(nil, 56)
			binary.LittleEndian.PutUint32(challenge[20:24], tc.flags)

			n := NewNTLMv2("CORP", "alice", "SecretPass1!")
			_ = n.NegotiateMessage()
			authMsg, _, err := n.AuthenticateMessage(challenge)
			if err != nil {
				t.Fatalf("AuthenticateMessage: %v", err)
			}
			if payloadOff := binary.LittleEndian.Uint32(authMsg[16:20]); payloadOff != 88 {
				t.Fatalf("LmChallengeResponseBufferOffset = %d, want 88", payloadOff)
			}
			if !bytes.Equal(authMsg[64:72], tc.wantVersion) {
				t.Fatalf("Version = %x, want %x", authMsg[64:72], tc.wantVersion)
			}
		})
	}
}

func TestSecurityUnsealErrorsAndEmptyPlaintext(t *testing.T) {
	newPair := func() (*Security, *Security) {
		sealKey := bytes.Repeat([]byte{0x33}, 16)
		signKey := bytes.Repeat([]byte{0x44}, 16)
		enc, _ := rc4.NewCipher(sealKey)
		dec, _ := rc4.NewCipher(sealKey)
		return &Security{encryptRC4: enc, signingKey: signKey},
			&Security{decryptRC4: dec, verifyKey: signKey}
	}

	// Valid empty plaintext must return non-nil empty slice and nil error.
	sender, receiver := newPair()
	emptyTok := sender.GssEncrypt([]byte{})
	plain, err := receiver.Unseal(emptyTok)
	if err != nil {
		t.Fatalf("Unseal(empty) unexpected error: %v", err)
	}
	if plain == nil || len(plain) != 0 {
		t.Fatalf("Unseal(empty) = %#v, want non-nil empty slice", plain)
	}

	// Deprecated GssDecrypt preserves empty slice on valid empty plaintext.
	emptyTok2 := sender.GssEncrypt([]byte{})
	if got := receiver.GssDecrypt(emptyTok2); got == nil || len(got) != 0 {
		t.Fatalf("GssDecrypt(empty) = %#v, want non-nil empty slice", got)
	}

	// Short input.
	_, recvShort := newPair()
	if _, err := recvShort.Unseal(make([]byte, 15)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("Unseal(short) err = %v, want io.ErrUnexpectedEOF", err)
	}

	// Bad version.
	sndVer, recvVer := newPair()
	badVer := sndVer.GssEncrypt([]byte("hi"))
	binary.LittleEndian.PutUint32(badVer[0:4], 2)
	if _, err := recvVer.Unseal(badVer); err == nil {
		t.Fatal("Unseal accepted invalid version")
	}

	// Sequence number mismatch.
	sndSeq, recvSeq := newPair()
	_ = sndSeq.GssEncrypt([]byte("first"))
	tok1 := sndSeq.GssEncrypt([]byte("second"))
	if _, err := recvSeq.Unseal(tok1); err == nil {
		t.Fatal("Unseal accepted out-of-order sequence number")
	}

	// Bad HMAC checksum.
	sndMAC, recvMAC := newPair()
	badMAC := sndMAC.GssEncrypt([]byte("secret"))
	badMAC[4] ^= 0x80
	if _, err := recvMAC.Unseal(badMAC); err == nil {
		t.Fatal("Unseal accepted tampered checksum")
	}
}

func TestComputeClientPubKeyAuthNonAliasing(t *testing.T) {
	pubKey := []byte{0x01, 0x02, 0x03, 0x04}
	out := ComputeClientPubKeyAuth(4, pubKey, nil)
	out[0] ^= 0xFF
	if pubKey[0] != 0x01 {
		t.Fatalf("ComputeClientPubKeyAuth(v4) aliased input slice: pubKey=%x", pubKey)
	}
}
