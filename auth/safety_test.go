package auth

import (
	"bytes"
	"crypto/rc4"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

func TestEncodeIntegerDER(t *testing.T) {
	cases := []struct {
		val  int
		want []byte
	}{
		{0, []byte{0x02, 0x01, 0x00}},
		{127, []byte{0x02, 0x01, 0x7f}},
		{128, []byte{0x02, 0x02, 0x00, 0x80}},
		{255, []byte{0x02, 0x02, 0x00, 0xff}},
		{0x7fff, []byte{0x02, 0x02, 0x7f, 0xff}},
		{0x8000, []byte{0x02, 0x03, 0x00, 0x80, 0x00}},
		{0xffff, []byte{0x02, 0x03, 0x00, 0xff, 0xff}},
		{0x7fffff, []byte{0x02, 0x03, 0x7f, 0xff, 0xff}},
		{0x800000, []byte{0x02, 0x04, 0x00, 0x80, 0x00, 0x00}},
		{0xffffff, []byte{0x02, 0x04, 0x00, 0xff, 0xff, 0xff}},
		{0x7fffffff, []byte{0x02, 0x04, 0x7f, 0xff, 0xff, 0xff}},
		{-1, []byte{0x02, 0x01, 0xff}},
		{-128, []byte{0x02, 0x01, 0x80}},
		{-129, []byte{0x02, 0x02, 0xff, 0x7f}},
		{-32768, []byte{0x02, 0x02, 0x80, 0x00}},
		{-32769, []byte{0x02, 0x03, 0xff, 0x7f, 0xff}},
		{-8388609, []byte{0x02, 0x04, 0xff, 0x7f, 0xff, 0xff}},
		{-2147483648, []byte{0x02, 0x04, 0x80, 0x00, 0x00, 0x00}},
	}
	if int64(int(0x7fffffff))+1 > 0 {
		cases = append(cases, struct {
			val  int
			want []byte
		}{int(uint32(0x80000000)), []byte{0x02, 0x05, 0x00, 0x80, 0x00, 0x00, 0x00}})
	}
	for _, tc := range cases {
		got := encodeInteger(tc.val)
		if !bytes.Equal(got, tc.want) {
			t.Errorf("encodeInteger(%d) = %x, want %x", tc.val, got, tc.want)
		}
	}
}

func TestParseDERIntegerStrictAndCanonical(t *testing.T) {
	invalidInts := [][]byte{
		{0x02, 0x01, 0xff},       // negative -1
		{0x02, 0x01, 0x80},       // negative -128
		{0x02, 0x02, 0xff, 0x7f}, // negative -129
		{0x02, 0x02, 0x00, 0x01}, // redundant leading 0x00
		{0x02, 0x02, 0x00, 0x7f}, // redundant leading 0x00
		{0x02, 0x02, 0xff, 0x80}, // redundant leading 0xff
		{0x02, 0x02, 0xff, 0xff}, // redundant leading 0xff
	}
	for _, raw := range invalidInts {
		if _, err := parseIntegerStrict(raw); err == nil {
			t.Errorf("parseIntegerStrict(%x) succeeded, want error", raw)
		}
		if _, err := parseUint32Strict(raw); err == nil {
			t.Errorf("parseUint32Strict(%x) succeeded, want error", raw)
		}
	}

	// Valid canonical uint32 with high bit set (e.g. STATUS_LOGON_FAILURE).
	gotU32, err := parseUint32Strict([]byte{0x02, 0x05, 0x00, 0xc0, 0x00, 0x00, 0x6d})
	if err != nil || gotU32 != 0xC000006D {
		t.Fatalf("parseUint32Strict(0xC000006D) = (0x%x, %v), want (0xc000006d, nil)", gotU32, err)
	}
	// Non-canonical 5-byte uint32 with redundant leading zero.
	if _, err := parseUint32Strict([]byte{0x02, 0x05, 0x00, 0x7f, 0xff, 0xff, 0xff}); err == nil {
		t.Fatal("parseUint32Strict accepted non-canonical 5-byte integer")
	}
}

func TestParseNTStatusAndDecodeTSRequestErrorCode(t *testing.T) {
	valid := []struct {
		name string
		raw  []byte
		want uint32
	}{
		{"zero", []byte{0x02, 0x01, 0x00}, 0x00000000},
		{"positive_small", []byte{0x02, 0x01, 0x07}, 0x00000007},
		{"signed_neg_one", []byte{0x02, 0x01, 0xFF}, 0xFFFFFFFF},
		{"signed_4byte_logon_failure", []byte{0x02, 0x04, 0xC0, 0x00, 0x00, 0x6D}, 0xC000006D},
		{"signed_4byte_sec_e_logon_denied", []byte{0x02, 0x04, 0x80, 0x09, 0x03, 0x0C}, 0x8009030C},
		{"unsigned_5byte_logon_failure", []byte{0x02, 0x05, 0x00, 0xC0, 0x00, 0x00, 0x6D}, 0xC000006D},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseNTStatusStrict(tc.raw)
			if err != nil || got != tc.want {
				t.Fatalf("parseNTStatusStrict(%x) = (0x%08x, %v), want (0x%08x, nil)", tc.raw, got, err, tc.want)
			}
			inner := append(encodeContextTag(0, encodeInteger(6)), encodeContextTag(4, tc.raw)...)
			req, err := DecodeTSRequest(encodeSequence(inner))
			if err != nil {
				t.Fatalf("DecodeTSRequest(%s): %v", tc.name, err)
			}
			if req.ErrorCode != tc.want {
				t.Fatalf("req.ErrorCode = 0x%08x, want 0x%08x", req.ErrorCode, tc.want)
			}
		})
	}

	invalid := []struct {
		name string
		raw  []byte
	}{
		{"empty", []byte{0x02, 0x00}},
		{"wrong_tag", []byte{0x04, 0x04, 0xC0, 0x00, 0x00, 0x6D}},
		{"redundant_zero", []byte{0x02, 0x02, 0x00, 0x01}},
		{"redundant_ff", []byte{0x02, 0x02, 0xFF, 0xFF}},
		{"non_canonical_5byte_zero", []byte{0x02, 0x05, 0x00, 0x7F, 0xFF, 0xFF, 0xFF}},
		{"nonzero_5byte_prefix", []byte{0x02, 0x05, 0x01, 0x00, 0x00, 0x00, 0x00}},
		{"negative_5byte", []byte{0x02, 0x05, 0xFF, 0x80, 0x00, 0x00, 0x00}},
		{"oversized_6byte", []byte{0x02, 0x06, 0x00, 0x00, 0xC0, 0x00, 0x00, 0x6D}},
	}
	for _, tc := range invalid {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if _, err := parseNTStatusStrict(tc.raw); err == nil {
				t.Fatalf("parseNTStatusStrict(%x) succeeded, want error", tc.raw)
			}
			inner := append(encodeContextTag(0, encodeInteger(6)), encodeContextTag(4, tc.raw)...)
			if _, err := DecodeTSRequest(encodeSequence(inner)); err == nil {
				t.Fatalf("DecodeTSRequest(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestParseTagExactCanonicalAndEOF(t *testing.T) {
	nonCanonical := [][]byte{
		{0x04, 0x81, 0x05, 1, 2, 3, 4, 5}, // long form for length < 128
		{0x04, 0x81, 0x7f},                // long form for length 127
		append([]byte{0x04, 0x82, 0x00, 0x80}, make([]byte, 0x80)...),
	}
	for _, raw := range nonCanonical {
		if _, _, _, err := parseTagExact(raw); err == nil {
			t.Errorf("parseTagExact(%x...) succeeded, want non-canonical error", raw[:min(len(raw), 4)])
		}
	}

	truncated := [][]byte{
		{0x30},
		{0x30, 0x81},
		{0x30, 0x05, 0x01, 0x02},
	}
	for _, raw := range truncated {
		_, _, _, err := parseTagExact(raw)
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("parseTagExact(%x) err = %v, want io.ErrUnexpectedEOF", raw, err)
		}
		if errors.Is(err, bytes.ErrTooLarge) {
			t.Errorf("parseTagExact(%x) returned bytes.ErrTooLarge", raw)
		}
	}
}

func TestDecodeTSRequestDuplicateTagsAndErrors(t *testing.T) {
	dupFields := [][]byte{
		append(encodeContextTag(0, encodeInteger(6)), encodeContextTag(0, encodeInteger(5))...),
		append(encodeContextTag(2, encodeOctetString([]byte("a"))), encodeContextTag(2, encodeOctetString([]byte("b")))...),
		append(encodeContextTag(3, encodeOctetString([]byte("a"))), encodeContextTag(3, encodeOctetString([]byte("b")))...),
		append(encodeContextTag(4, encodeInteger(1)), encodeContextTag(4, encodeInteger(2))...),
		append(encodeContextTag(5, encodeOctetString([]byte("a"))), encodeContextTag(5, encodeOctetString([]byte("b")))...),
	}
	for i, inner := range dupFields {
		pkt := encodeSequence(inner)
		_, err := DecodeTSRequest(pkt)
		if err == nil {
			t.Errorf("case %d: DecodeTSRequest accepted duplicate tag", i)
		} else if !strings.HasPrefix(err.Error(), "credssp: ") {
			t.Errorf("case %d: error %q missing lowercase 'credssp: ' prefix", i, err.Error())
		}
	}

	if err := ValidateCredSSPVersion(1, 1); err == nil || !strings.HasPrefix(err.Error(), "credssp: ") {
		t.Errorf("ValidateCredSSPVersion(1, 1) = %v, want 'credssp: ' prefix", err)
	}
	if err := ValidateCredSSPVersion(6, 5); err == nil || !strings.HasPrefix(err.Error(), "credssp: ") {
		t.Errorf("ValidateCredSSPVersion(6, 5) = %v, want 'credssp: ' prefix", err)
	}
	if err := ValidateCredSSPVersion(6, 0); err == nil || !strings.HasPrefix(err.Error(), "credssp: ") {
		t.Errorf("ValidateCredSSPVersion(6, 0) = %v, want 'credssp: ' prefix", err)
	}
	if _, err := DecodeTSRequest([]byte{0x30}); err == nil || !strings.HasPrefix(err.Error(), "credssp: ") {
		t.Errorf("DecodeTSRequest truncated = %v, want 'credssp: ' prefix", err)
	}
}

func TestCredSSPHashMagicImmutable(t *testing.T) {
	origCS := append([]byte(nil), ClientServerHashMagic...)
	origSC := append([]byte(nil), ServerClientHashMagic...)
	t.Cleanup(func() {
		copy(ClientServerHashMagic, origCS)
		copy(ServerClientHashMagic, origSC)
	})

	pubKey := []byte("test-pubkey-bytes")
	nonce := bytes.Repeat([]byte{0x42}, 32)
	wantClient := ComputeClientPubKeyAuth(6, pubKey, nonce)

	h := sha256.New()
	h.Write(origSC)
	h.Write(nonce)
	h.Write(pubKey)
	wantServer := h.Sum(nil)

	ClientServerHashMagic[0] ^= 0xff
	ServerClientHashMagic[0] ^= 0xff

	gotClient := ComputeClientPubKeyAuth(6, pubKey, nonce)
	if !bytes.Equal(gotClient, wantClient) {
		t.Fatal("ComputeClientPubKeyAuth changed after exported slice mutation")
	}
	if !VerifyServerPubKeyAuth(6, wantServer, pubKey, nonce) {
		t.Fatal("VerifyServerPubKeyAuth failed after exported slice mutation")
	}
}

func buildValidChallenge(targetInfo []byte, offset uint32) []byte {
	msg := make([]byte, 56+len(targetInfo))
	copy(msg[0:8], ntlmSignature)
	binary.LittleEndian.PutUint32(msg[8:12], 2)
	binary.LittleEndian.PutUint32(msg[20:24], NTLMSSP_NEGOTIATE_UNICODE)
	copy(msg[24:32], []byte{1, 2, 3, 4, 5, 6, 7, 8})
	binary.LittleEndian.PutUint16(msg[40:42], uint16(len(targetInfo)))
	binary.LittleEndian.PutUint16(msg[42:44], uint16(len(targetInfo)))
	binary.LittleEndian.PutUint32(msg[44:48], offset)
	if int(offset)+len(targetInfo) <= len(msg) {
		copy(msg[offset:], targetInfo)
	}
	return msg
}

func TestParseChallengeMessageValidationAndAliasing(t *testing.T) {
	if _, err := ParseChallengeMessage(make([]byte, 55)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated err = %v, want io.ErrUnexpectedEOF", err)
	}

	badSig := buildValidChallenge(nil, 56)
	badSig[0] = 'X'
	if _, err := ParseChallengeMessage(badSig); err == nil {
		t.Fatal("ParseChallengeMessage accepted invalid signature")
	}

	for _, msgType := range []uint32{0, 1, 3} {
		badType := buildValidChallenge(nil, 56)
		binary.LittleEndian.PutUint32(badType[8:12], msgType)
		if _, err := ParseChallengeMessage(badType); err == nil {
			t.Fatalf("ParseChallengeMessage accepted message type %d", msgType)
		}
	}

	// Overflow offset must not panic or expose TargetInfo.
	overflow := buildValidChallenge(nil, 0xFFFFFFFF)
	binary.LittleEndian.PutUint16(overflow[40:42], 16)
	parsedOverflow, err := ParseChallengeMessage(overflow)
	if err != nil {
		t.Fatalf("ParseChallengeMessage(overflow) unexpected error: %v", err)
	}
	if parsedOverflow.TargetInfo != nil {
		t.Fatalf("TargetInfo = %x, want nil on overflow offset", parsedOverflow.TargetInfo)
	}

	// Verify TargetInfo and Timestamp do not alias caller-owned slice.
	ts := []byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88}
	ti := make([]byte, 0, 16)
	ti = append(ti, 0x07, 0x00, 0x08, 0x00) // MsvAvTimestamp, len 8
	ti = append(ti, ts...)
	ti = append(ti, 0x00, 0x00, 0x00, 0x00) // MsvAvEOL
	raw := buildValidChallenge(ti, 56)
	msg, err := ParseChallengeMessage(raw)
	if err != nil {
		t.Fatalf("ParseChallengeMessage: %v", err)
	}
	tiBefore := append([]byte(nil), msg.TargetInfo...)
	tsBefore := append([]byte(nil), msg.Timestamp...)
	for i := range raw {
		raw[i] ^= 0xFF
	}
	if !bytes.Equal(msg.TargetInfo, tiBefore) {
		t.Fatalf("TargetInfo aliased caller buffer: got %x, want %x", msg.TargetInfo, tiBefore)
	}
	if !bytes.Equal(msg.Timestamp, tsBefore) {
		t.Fatalf("Timestamp aliased caller buffer: got %x, want %x", msg.Timestamp, tsBefore)
	}
}

func TestGssDecryptSequenceVerification(t *testing.T) {
	sealKey := bytes.Repeat([]byte{0x11}, 16)
	signKey := bytes.Repeat([]byte{0x22}, 16)
	senderEnc, _ := rc4.NewCipher(sealKey)
	recvDec, _ := rc4.NewCipher(sealKey)

	sender := &Security{encryptRC4: senderEnc, signingKey: signKey}
	receiver := &Security{decryptRC4: recvDec, verifyKey: signKey}

	tok0 := sender.GssEncrypt([]byte("first"))
	tok1 := sender.GssEncrypt([]byte("second"))

	// Out-of-order token must be rejected without advancing receiver state or RC4 stream.
	if got := receiver.GssDecrypt(tok1); got != nil {
		t.Fatalf("out-of-order GssDecrypt(tok1) = %q, want nil", got)
	}
	if receiver.recvSeqNum != 0 {
		t.Fatalf("recvSeqNum = %d after rejected out-of-order token, want 0", receiver.recvSeqNum)
	}

	if got := receiver.GssDecrypt(tok0); string(got) != "first" {
		t.Fatalf("GssDecrypt(tok0) = %q, want %q", got, "first")
	}
	if receiver.recvSeqNum != 1 {
		t.Fatalf("recvSeqNum = %d after tok0, want 1", receiver.recvSeqNum)
	}

	// Replayed tok0 must be rejected.
	if got := receiver.GssDecrypt(tok0); got != nil {
		t.Fatalf("replayed GssDecrypt(tok0) = %q, want nil", got)
	}
	if got := receiver.GssDecrypt(tok1); string(got) != "second" {
		t.Fatalf("GssDecrypt(tok1) = %q, want %q", got, "second")
	}
	if receiver.recvSeqNum != 2 {
		t.Fatalf("recvSeqNum = %d after tok1, want 2", receiver.recvSeqNum)
	}

	// Tampered checksum must fail, not increment recvSeqNum, and poison the
	// receive context so subsequent calls fail closed.
	tok2 := sender.GssEncrypt([]byte("third"))
	tok2Tampered := append([]byte(nil), tok2...)
	tok2Tampered[4] ^= 0x01
	if got := receiver.GssDecrypt(tok2Tampered); got != nil {
		t.Fatalf("tampered GssDecrypt(tok2Tampered) = %q, want nil", got)
	}
	if receiver.recvSeqNum != 2 {
		t.Fatalf("recvSeqNum = %d after tampered tok2, want 2", receiver.recvSeqNum)
	}
	if !receiver.recvFailed {
		t.Fatal("expected recvFailed=true after MAC failure")
	}
	if got := receiver.GssDecrypt(tok2); got != nil {
		t.Fatalf("GssDecrypt(tok2) after MAC failure = %q, want nil", got)
	}
	tok3 := sender.GssEncrypt([]byte("fourth"))
	if got := receiver.GssDecrypt(tok3); got != nil {
		t.Fatalf("GssDecrypt(tok3) after MAC failure = %q, want nil", got)
	}
}

func TestBuildAuthenticateMessageFieldLengthLimit(t *testing.T) {
	n := NewNTLMv2("DOMAIN", "user", "pass")
	tooLong := make([]byte, math.MaxUint16+1)
	if _, err := n.buildAuthenticateMessage(0, tooLong, nil, nil, nil, nil, nil); err == nil {
		t.Fatal("buildAuthenticateMessage accepted field > MaxUint16")
	}
}

func TestMakeTimestamp(t *testing.T) {
	ts := makeTimestamp()
	if len(ts) != 8 {
		t.Fatalf("len(makeTimestamp()) = %d, want 8", len(ts))
	}
	ft := binary.LittleEndian.Uint64(ts)
	wantApprox := uint64(time.Now().Unix()+11644473600) * 10000000
	const tenSeconds = uint64(10 * 10_000_000)
	if ft+tenSeconds < wantApprox || ft > wantApprox+tenSeconds {
		t.Fatalf("makeTimestamp() FILETIME = %d, far from %d", ft, wantApprox)
	}
}

func TestMD4VectorsAndNoMutation(t *testing.T) {
	vectors := []struct {
		in   string
		want string
	}{
		{"", "31d6cfe0d16ae931b73c59d7e0c089c0"},
		{"a", "bde52cb31de33e46245e05fbdbd6fb24"},
		{"abc", "a448017aaf21d8525fc10ae87aa6729d"},
		{"message digest", "d9130a8164549fe818874806e1c7014b"},
		{"abcdefghijklmnopqrstuvwxyz", "d79e1c308aa5bbcdeea8ed63df412da9"},
		{"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789", "043f8582f241db351ce627e153e7f0e4"},
	}
	for _, tc := range vectors {
		want, _ := hex.DecodeString(tc.want)
		got := md4([]byte(tc.in))
		if !bytes.Equal(got, want) {
			t.Errorf("md4(%q) = %x, want %x", tc.in, got, want)
		}
	}

	// Ensure md4 never mutates caller's backing array when cap(data) > len(data).
	for _, length := range []int{0, 1, 55, 56, 63, 64} {
		backing := bytes.Repeat([]byte{0xAA}, length+128)
		for i := 0; i < length; i++ {
			backing[i] = byte(i)
		}
		orig := append([]byte(nil), backing...)
		_ = md4(backing[:length])
		if !bytes.Equal(backing, orig) {
			t.Fatalf("md4 mutated caller backing array for len=%d", length)
		}
	}
}
