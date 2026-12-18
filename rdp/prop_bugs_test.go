package rdp

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/rand"
	"testing"

	"github.com/orkuhh/gordp/auth"
	"github.com/orkuhh/gordp/protocol/audio"
)

type nlaChunkReader struct {
	data []byte
	rng  *rand.Rand
}

func (r *nlaChunkReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := 1 + r.rng.Intn(9)
	if n > len(p) {
		n = len(p)
	}
	if n > len(r.data) {
		n = len(r.data)
	}
	copy(p, r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

// Covers commits 117ecea & b40f7d2: rdpsnd Training PDU wPackSize counts the 4-byte
// header too, fragmented readNLAMessage reassembly/size cap, and ServerNonce priority.
func TestPropBugs_RDP_117ecea_b40f7d2(t *testing.T) {
	rng := rand.New(rand.NewSource(0x117ecea))
	// Commit 117ecea: TrainingPDU with random payload sizes.
	for range 150 {
		extraLen := rng.Intn(64)
		// Body sent in PDU = timestamp(2) + packSize(2) + max(0, packSize-4) zero/random bytes.
		packSize := uint16(4 + extraLen)
		body := make([]byte, 4+extraLen)
		binary.LittleEndian.PutUint16(body[0:], uint16(rng.Intn(65536)))
		binary.LittleEndian.PutUint16(body[2:], packSize)
		var tp audio.TrainingPDU
		if err := tp.Deserialize(body); err != nil {
			t.Fatalf("TrainingPDU failed for packSize=%d body=%d: %v", packSize, len(body), err)
		}
	}

	// Commit b40f7d2: readNLAMessage across split reads and oversized rejection.
	for range 100 {
		raw := auth.EncodeTSRequestWithNonce(nil, make([]byte, rng.Intn(200)), nil, make([]byte, 32))
		got, err := readNLAMessage(&nlaChunkReader{data: raw, rng: rng}, maxNLAMessageSize)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("readNLAMessage split mismatch: err=%v len=%d/%d", err, len(got), len(raw))
		}
	}
	oversized := []byte{0x30, 0x83, 0x02, 0x00, 0x00}
	if _, err := readNLAMessage(bytes.NewReader(oversized), maxNLAMessageSize); err == nil {
		t.Fatal("readNLAMessage accepted oversized TSRequest")
	}

	// ServerNonce overrides clientNonce when present (b40f7d2 / CredSSP v5+).
	cn := []byte{1, 2, 3, 4}
	sn := []byte{9, 8, 7, 6}
	if got := auth.CredSSPBindingNonce(&auth.TSRequest{ServerNonce: sn}, cn); !bytes.Equal(got, sn) {
		t.Fatalf("CredSSPBindingNonce = %x, want ServerNonce %x", got, sn)
	}
	if got := auth.CredSSPBindingNonce(&auth.TSRequest{}, cn); !bytes.Equal(got, cn) {
		t.Fatalf("CredSSPBindingNonce fallback = %x, want ClientNonce %x", got, cn)
	}
}
