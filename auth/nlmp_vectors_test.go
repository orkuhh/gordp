package auth

import (
	"bytes"
	"crypto/rc4"
	"testing"
)

// The NTLMv2 example of MS-NLMP 4.2.4, with the values the spec gives (as
// pyspnego's tests check them, citing each page): user "User" of "Domain"
// with password "Password", the server's challenge 0123456789abcdef, the
// client's aaaaaaaaaaaaaaaa, time zero, and the random session key 0x55
// sixteen times.
var (
	nlmpServerChallenge = []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}
	nlmpClientChallenge = bytes.Repeat([]byte{0xaa}, 8)
	nlmpTime            = make([]byte, 8)
	nlmpRandomKey       = bytes.Repeat([]byte{0x55}, 16)
	// MsvAvNbDomainName "Domain", MsvAvNbComputerName "Server", MsvAvEOL.
	nlmpServerName = []byte{
		0x02, 0x00, 0x0c, 0x00, 'D', 0, 'o', 0, 'm', 0, 'a', 0, 'i', 0, 'n', 0,
		0x01, 0x00, 0x0c, 0x00, 'S', 0, 'e', 0, 'r', 0, 'v', 0, 'e', 0, 'r', 0,
		0x00, 0x00, 0x00, 0x00,
	}
)

func TestNLMPExampleResponses(t *testing.T) {
	n := NewNTLMv2("Domain", "User", "Password")
	if want := []byte{0x0c, 0x86, 0x8a, 0x40, 0x3b, 0xfd, 0x7a, 0x93, 0xa3, 0x00, 0x1e, 0xf2, 0x2e, 0xf0, 0x2e, 0x3f}; !bytes.Equal(ntowfv2("Password", "User", "Domain"), want) {
		t.Errorf("NTOWFv2 = %x, want %x", ntowfv2("Password", "User", "Domain"), want)
	}
	nt, lm, sessionBaseKey := n.computeResponseV2(nlmpServerChallenge, nlmpClientChallenge, nlmpTime, nlmpServerName)
	for _, c := range []struct {
		name      string
		got, want []byte
	}{
		{"SessionBaseKey", sessionBaseKey, []byte{0x8d, 0xe4, 0x0c, 0xca, 0xdb, 0xc1, 0x4a, 0x82, 0xf1, 0x5c, 0xb0, 0xad, 0x0d, 0xe9, 0x5c, 0xa3}},
		{"LMv2 response", lm, append([]byte{0x86, 0xc3, 0x50, 0x97, 0xac, 0x9c, 0xec, 0x10, 0x25, 0x54, 0x76, 0x4a, 0x57, 0xcc, 0xcc, 0x19}, nlmpClientChallenge...)},
		{"NTProofStr", nt[:16], []byte{0x68, 0xcd, 0x0a, 0xb8, 0x51, 0xe5, 0x1c, 0x96, 0xaa, 0xbc, 0x92, 0x7b, 0xeb, 0xef, 0x6a, 0x1c}},
	} {
		if !bytes.Equal(c.got, c.want) {
			t.Errorf("%s = %x, want %x", c.name, c.got, c.want)
		}
	}
	// With KEY_EXCH, the key exchange key is the session base key, and the
	// random session key goes encrypted with RC4 under it.
	enc := make([]byte, 16)
	rc, _ := rc4.NewCipher(sessionBaseKey)
	rc.XORKeyStream(enc, nlmpRandomKey)
	if want := []byte{0xc5, 0xda, 0xd2, 0x54, 0x4f, 0xc9, 0x79, 0x90, 0x94, 0xce, 0x1c, 0xe9, 0x0b, 0xc9, 0xd0, 0x3e}; !bytes.Equal(enc, want) {
		t.Errorf("encrypted session key = %x, want %x", enc, want)
	}
}

// GssEncrypt seals as GSS_WrapEx does in the example (MS-NLMP 4.2.4.4),
// with the client's keys from the random session key.
func TestNLMPExampleSeal(t *testing.T) {
	signKey := md5Hash(append(append([]byte(nil), nlmpRandomKey...), append([]byte("session key to client-to-server signing key magic constant"), 0)...))
	sealKey := md5Hash(append(append([]byte(nil), nlmpRandomKey...), append([]byte("session key to client-to-server sealing key magic constant"), 0)...))
	if want := []byte{0x59, 0xf6, 0x00, 0x97, 0x3c, 0xc4, 0x96, 0x0a, 0x25, 0x48, 0x0a, 0x7c, 0x19, 0x6e, 0x4c, 0x58}; !bytes.Equal(sealKey, want) {
		t.Fatalf("SEALKEY = %x, want %x", sealKey, want)
	}
	if want := []byte{0x47, 0x88, 0xdc, 0x86, 0x1b, 0x47, 0x82, 0xf3, 0x5d, 0x43, 0xfd, 0x98, 0xfe, 0x1a, 0x2d, 0x39}; !bytes.Equal(signKey, want) {
		t.Fatalf("SIGNKEY = %x, want %x", signKey, want)
	}
	serverSealKey := md5Hash(append(append([]byte(nil), nlmpRandomKey...), append([]byte("session key to server-to-client sealing key magic constant"), 0)...))
	if want := []byte{0x93, 0x55, 0xf3, 0xa9, 0x57, 0xc1, 0x58, 0x3d, 0x25, 0xc4, 0xc2, 0xf1, 0x1e, 0x40, 0x39, 0x0e}; !bytes.Equal(serverSealKey, want) {
		t.Fatalf("server SEALKEY = %x, want %x", serverSealKey, want)
	}
	enc, _ := rc4.NewCipher(sealKey)
	s := &Security{encryptRC4: enc, signingKey: signKey}
	out := s.GssEncrypt(unicodeEncode("Plaintext"))
	wantSig := []byte{0x01, 0x00, 0x00, 0x00, 0x7f, 0xb3, 0x8e, 0xc5, 0xc5, 0x5d, 0x49, 0x76, 0x00, 0x00, 0x00, 0x00}
	wantData := []byte{0x54, 0xe5, 0x01, 0x65, 0xbf, 0x19, 0x36, 0xdc, 0x99, 0x60, 0x20, 0xc1, 0x81, 0x1b, 0x0f, 0x06, 0xfb, 0x5f}
	if !bytes.Equal(out[:16], wantSig) {
		t.Errorf("signature = %x, want %x", out[:16], wantSig)
	}
	if !bytes.Equal(out[16:], wantData) {
		t.Errorf("sealed data = %x, want %x", out[16:], wantData)
	}
}
