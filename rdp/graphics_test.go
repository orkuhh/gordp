package rdp

import (
	"bytes"
	"testing"

	"github.com/orkuhh/gordp/protocol/drdynvc"
)

func TestGraphicsReassembly(t *testing.T) {
	var got [][]byte
	c := &Client{}
	c.EnableGraphics(GraphicsHandler{Data: func(p []byte) { got = append(got, append([]byte(nil), p...)) }})
	h := NewDisplayControlHandler(c)
	h.gfxChannelID = 5

	// An uncompressed RDP_SEGMENTED_DATA, in three pieces: a
	// DYNVC_DATA_FIRST with a 2-byte length (Sp 1), then two DYNVC_DATA.
	msg := append([]byte{0xe0, 0x04}, bytes.Repeat([]byte("pdu!"), 10)...)
	first := drdynvc.Header{CbChID: 0, Sp: 1, Cmd: drdynvc.CmdDataFirst}
	data := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdData}
	pieces := [][]byte{
		append([]byte{first.Serialize(), 5, byte(len(msg)), 0}, msg[:10]...),
		append([]byte{data.Serialize(), 5}, msg[10:30]...),
		append([]byte{data.Serialize(), 5}, msg[30:]...),
	}
	for i, p := range pieces {
		if err := h.HandleDRDYNVC(p); err != nil {
			t.Fatalf("piece %d: %v", i, err)
		}
		if i < 2 && len(got) != 0 {
			t.Fatalf("delivered after piece %d", i)
		}
	}
	if len(got) != 1 || !bytes.Equal(got[0], msg[2:]) {
		t.Fatalf("got %q", got)
	}
	// A whole message in one DYNVC_DATA.
	if err := h.HandleDRDYNVC(append([]byte{data.Serialize(), 5}, msg...)); err != nil || len(got) != 2 {
		t.Fatalf("single: %v, %d", err, len(got))
	}
	// Other channels' data isn't the pipeline's.
	_ = h.HandleDRDYNVC(append([]byte{data.Serialize(), 6}, msg...))
	if len(got) != 2 {
		t.Error("took another channel's data")
	}
}

func TestDataFirstHeader(t *testing.T) {
	b := dataFirstHeader(0x01020304, 70000)
	var hdr drdynvc.Header
	hdr.Deserialize(b[0])
	if hdr.Cmd != drdynvc.CmdDataFirst || hdr.CbChID != 2 || hdr.Sp != 2 ||
		!bytes.Equal(b[1:], []byte{4, 3, 2, 1, 0x70, 0x11, 0x01, 0}) {
		t.Errorf("% x", b)
	}
}

func TestGraphicsReopenResetsZGFX(t *testing.T) {
	var opened int
	var got [][]byte
	c := &Client{
		userID:       1001,
		channelIDMap: map[string]uint16{"drdynvc": 1005},
		mcsLayer: &MockMCSLayer{
			SendFunc: func(_, _ uint16, _ []byte) error { return nil },
		},
	}
	c.EnableGraphics(GraphicsHandler{
		Opened: func() { opened++ },
		Data:   func(p []byte) { got = append(got, append([]byte(nil), p...)) },
	})
	h := NewDisplayControlHandler(c)
	h.Initialize(1005)

	initialZGFX := c.graphics.zgfx
	createReq := func(chID byte) []byte {
		hdr := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdCreate}
		b := append([]byte{hdr.Serialize(), chID}, []byte(GraphicsChannelName)...)
		return append(b, 0)
	}
	closeReq := func(chID byte) []byte {
		hdr := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdClose}
		return []byte{hdr.Serialize(), chID}
	}

	// Initial open keeps the already-fresh decompressor without extra 2.5MB alloc.
	if err := h.HandleDRDYNVC(createReq(7)); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if opened != 1 || c.graphics.zgfx != initialZGFX {
		t.Fatalf("first open: opened=%d sameZGFX=%v, want 1, true", opened, c.graphics.zgfx == initialZGFX)
	}

	// Feed an uncompressed ZGFX message to advance history state.
	dataHdrVal := drdynvc.Header{CbChID: 0, Cmd: drdynvc.CmdData}
	dataHdr := dataHdrVal.Serialize()
	msg1 := append([]byte{0xe0, 0x04}, []byte("first-channel")...)
	if err := h.HandleDRDYNVC(append([]byte{dataHdr, 7}, msg1...)); err != nil {
		t.Fatalf("msg1: %v", err)
	}

	// Close and reopen the graphics channel -> zgfx decompressor must reset in place (no 2.5 MiB realloc).
	if err := h.HandleDRDYNVC(closeReq(7)); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := h.HandleDRDYNVC(createReq(8)); err != nil {
		t.Fatalf("reopen create: %v", err)
	}
	if opened != 2 {
		t.Fatalf("opened = %d, want 2", opened)
	}
	if c.graphics.zgfx != initialZGFX {
		t.Fatal("reopening EGFX channel allocated a new ZGFX decompressor instead of calling Reset()")
	}

	msg2 := append([]byte{0xe0, 0x04}, []byte("reopened-channel")...)
	if err := h.HandleDRDYNVC(append([]byte{dataHdr, 8}, msg2...)); err != nil {
		t.Fatalf("msg2: %v", err)
	}
	if len(got) != 2 || !bytes.Equal(got[1], []byte("reopened-channel")) {
		t.Fatalf("got = %q, want second message decoded cleanly", got)
	}
}

func TestGraphicsPoolDataPtr(t *testing.T) {
	var got []byte
	var gotPtr *[]byte
	c := &Client{}
	c.EnableGraphics(GraphicsHandler{
		PoolDataPtr: func(pdus *[]byte) {
			gotPtr = pdus
			got = append([]byte(nil), (*pdus)...)
			PutGraphicsBufPtr(pdus)
		},
	})
	msg := append([]byte{0xe0, 0x04}, []byte("egfx-pool-ptr")...)
	if err := c.graphics.receive(msg); err != nil {
		t.Fatalf("receive: %v", err)
	}
	if gotPtr == nil || !bytes.Equal(got, []byte("egfx-pool-ptr")) {
		t.Fatalf("got=%q ptr=%v", got, gotPtr)
	}

	// Empty message returns pooled buffer without calling PoolDataPtr.
	gotPtr = nil
	if err := c.graphics.receive([]byte{0xe0, 0x04}); err != nil {
		t.Fatalf("receive empty: %v", err)
	}
	if gotPtr != nil {
		t.Fatal("PoolDataPtr called for empty payload")
	}

	// Corrupt message returns pooled buffer and propagates error.
	if err := c.graphics.receive([]byte{0xff}); err == nil {
		t.Fatal("expected error for invalid ZGFX descriptor")
	}
	// PutGraphicsBufPtr(nil) must be a safe no-op.
	PutGraphicsBufPtr(nil)
}
