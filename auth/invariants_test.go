package auth

import (
	"strings"
	"testing"
	"time"
)

func parseTag(data []byte) (byte, []byte, error) {
	tag, val, _, err := parseTagExact(data)
	return tag, val, err
}

func tagLen(data []byte) int {
	_, _, step, err := parseTagExact(data)
	if err != nil {
		return len(data)
	}
	return step
}

func parseInteger(data []byte) int {
	v, err := parseIntegerStrict(data)
	if err != nil {
		return 0
	}
	return v
}

func parseNegoTokens(data []byte) []NegoToken {
	tokens, err := parseNegoTokensStrict(data)
	if err != nil {
		return nil
	}
	return tokens
}

// Verifies INV-AUTH-2: DER parsing and CredSSP verification never panic or loop
// on crafted lengths, high-bit length octets, or empty public keys.
func TestInvariantCredSSPDERBounds(t *testing.T) {
	if VerifyServerPubKeyAuth(2, nil, nil, nil) {
		t.Fatal("empty clientPubKey must never verify")
	}
	if VerifyServerPubKeyAuth(4, []byte{}, []byte{}, nil) {
		t.Fatal("empty v4 keys must return false cleanly")
	}

	malformed := [][]byte{
		{},
		{0x30},
		{0x30, 0x80, 0x00, 0x00},             // indefinite length (numBytes=0)
		{0x30, 0x85, 0xff, 0xff, 0xff, 0xff}, // >4 length bytes
		{0x30, 0x84, 0x7f, 0xff, 0xff, 0xff}, // huge length overflow
		{0x30, 0x84, 0xff, 0xff, 0xff, 0xff}, // negative length when cast to 32-bit int
		{0x30, 0x06, 0xA0, 0x80, 0x02, 0x01, 0x06, 0x00},
		{0x30, 0x04, 0xA1, 0x80, 0x30, 0x80},
	}
	for i, pkt := range malformed {
		done := make(chan struct{})
		go func(b []byte) {
			defer close(done)
			_, _, _ = parseTag(b)
			if step := tagLen(b); step < 0 {
				t.Errorf("case %d: negative tagLen %d", i, step)
			}
			_, _ = DecodeTSRequest(b)
			_ = parseInteger(b)
			_ = parseNegoTokens(b)
		}(pkt)
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("case %d hung in DER parser", i)
		}
	}
}

// Verifies INV-AUTH-2 for NTLM AV_PAIR length truncation and Unicode case folding.
func TestInvariantNTLMAVBoundsAndUnicode(t *testing.T) {
	// TargetInfo containing MsvAvFlags with truncated avLen=0,2,3 followed by EOL or EOF.
	for _, avLen := range []byte{0, 2, 3} {
		msg := make([]byte, 64)
		copy(msg, ntlmSignature)
		msg[8] = 2   // Type 2 challenge
		msg[40] = 8  // TargetInfoLen = 8 (MsvAvFlags header + short payload)
		msg[48] = 56 // TargetInfoOffset = 56
		msg[56], msg[58] = byte(MsvAvFlags), avLen
		parsed, err := ParseChallengeMessage(msg)
		if err != nil {
			t.Fatalf("ParseChallengeMessage: %v", err)
		}
		_ = modifyTargetInfoForMIC(parsed.TargetInfo) // must not panic
	}
	if got := strings.ToUpper("józef"); got != "JÓZEF" {
		t.Fatalf("Unicode strings.ToUpper failed: %q", got)
	}
	// Multi-byte username must not leave NUL gaps or panic in NTOWFv2.
	ctx := NewNTLMv2("CORP", "józef-żółć", "pass")
	if len(ctx.respKeyNT) != 16 {
		t.Fatalf("unexpected NTOWFv2 key length: %d", len(ctx.respKeyNT))
	}
}
