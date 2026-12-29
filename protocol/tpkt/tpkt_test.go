package tpkt

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

type mockConn struct {
	readBuf  *bytes.Buffer
	writeBuf *bytes.Buffer
}

func newMockConn() *mockConn {
	return &mockConn{readBuf: new(bytes.Buffer), writeBuf: new(bytes.Buffer)}
}

func (m *mockConn) Read(p []byte) (int, error)  { return m.readBuf.Read(p) }
func (m *mockConn) Write(p []byte) (int, error) { return m.writeBuf.Write(p) }
func (m *mockConn) Close() error                { return nil }

func TestProtocolSendReceive(t *testing.T) {
	conn := newMockConn()
	p := New(conn)
	payload := []byte{0x01, 0x02, 0x03, 0x04}
	if err := p.Send(payload); err != nil {
		t.Fatalf("Send: %v", err)
	}
	conn.readBuf = bytes.NewBuffer(conn.writeBuf.Bytes())
	r, err := p.Receive()
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	got, _ := io.ReadAll(r)
	if !bytes.Equal(got, payload) {
		t.Fatalf("got %x, want %x", got, payload)
	}
}

func TestSendChunksRejectsOversizedPayload(t *testing.T) {
	conn := newMockConn()
	p := New(conn)

	// 4-byte TPKT header + 0xfffc bytes exceeds max uint16 packet length (0xffff).
	err := p.SendChunks([]byte{0x01, 0x02}, make([]byte, 0xfffa))
	if err == nil {
		t.Fatal("SendChunks accepted payload exceeding 65535-byte TPKT limit")
	}
	if conn.writeBuf.Len() != 0 {
		t.Fatalf("SendChunks wrote %d bytes despite overflow error", conn.writeBuf.Len())
	}
}

func TestReceiveRejectsInvalidVersionAndSendFixedHeadersBounds(t *testing.T) {
	conn := newMockConn()
	conn.readBuf = bytes.NewBuffer([]byte{0x04, 0x00, 0x00, 0x04})
	if _, err := New(conn).ReceiveBytes(); err == nil {
		t.Fatal("ReceiveBytes accepted non-0x03 TPKT version")
	}

	p := New(newMockConn())
	if err := p.SendFixedHeaders([3]byte{}, 4, [8]byte{}, 0, [18]byte{}, 0, nil); err == nil {
		t.Fatal("SendFixedHeaders accepted h1Len > 3")
	}
	if err := p.SendFixedHeaders([3]byte{}, 0, [8]byte{}, -1, [18]byte{}, 0, nil); err == nil {
		t.Fatal("SendFixedHeaders accepted negative h2Len")
	}
	if err := p.SendFixedHeaders([3]byte{}, 0, [8]byte{}, 0, [18]byte{}, 19, nil); err == nil {
		t.Fatal("SendFixedHeaders accepted h3Len > 18")
	}
}

type batchTestConn struct {
	buf         bytes.Buffer
	writes      int
	writeLens   []int
	maxPerWrite int
	failErr     error
	failAfter   int
	discard     bool
}

func newBatchTestConn() *batchTestConn {
	return &batchTestConn{failAfter: -1}
}

func (c *batchTestConn) Read([]byte) (int, error) { return 0, io.EOF }
func (c *batchTestConn) Close() error             { return nil }

func (c *batchTestConn) Write(p []byte) (int, error) {
	c.writes++
	c.writeLens = append(c.writeLens, len(p))
	n := len(p)
	if c.maxPerWrite > 0 && n > c.maxPerWrite {
		n = c.maxPerWrite
	}
	var err error
	if c.failErr != nil {
		if c.failAfter <= 0 {
			return 0, c.failErr
		}
		if n > c.failAfter {
			n = c.failAfter
		}
	}
	if n > 0 {
		if !c.discard {
			c.buf.Write(p[:n])
		}
		if c.failErr != nil {
			c.failAfter -= n
			if c.failAfter <= 0 {
				err = c.failErr
			}
		}
	}
	return n, err
}

func (c *batchTestConn) clearFailure() {
	c.failErr = nil
	c.failAfter = -1
}

func (c *batchTestConn) reset() {
	c.buf.Reset()
	c.writes = 0
	c.writeLens = nil
}

type zeroWriteConn struct {
	writes int
}

func (c *zeroWriteConn) Read([]byte) (int, error) { return 0, io.EOF }
func (c *zeroWriteConn) Close() error             { return nil }
func (c *zeroWriteConn) Write(p []byte) (int, error) {
	c.writes++
	return 0, nil
}

type panicWriteConn struct {
	writes int
	value  any
}

func (c *panicWriteConn) Read([]byte) (int, error) { return 0, io.EOF }
func (c *panicWriteConn) Close() error             { return nil }
func (c *panicWriteConn) Write(p []byte) (int, error) {
	c.writes++
	panic(c.value)
}

func catchPanic(fn func()) (got any) {
	defer func() { got = recover() }()
	fn()
	return nil
}

type frameSpec struct {
	h1      [3]byte
	h1Len   int
	h2      [8]byte
	h2Len   int
	h3      [18]byte
	h3Len   int
	payload []byte
}

func testFrames() []frameSpec {
	f1 := frameSpec{h1: [3]byte{0x02, 0xF0, 0x80}, h1Len: 3, payload: []byte{1, 2, 3}}
	copy(f1.h2[:], []byte{0x70, 0, 0, 0x03, 0xec, 0x70, 0x08})
	f1.h2Len = 7
	copy(f1.h3[:], []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10})
	f1.h3Len = 10

	f2 := frameSpec{
		h1:      [3]byte{0x02, 0xF0, 0x80},
		h1Len:   3,
		h2:      [8]byte{0x70, 0, 0, 0x03, 0xec, 0x70, 0x80, 0x90},
		h2Len:   8,
		payload: bytes.Repeat([]byte{0xAA}, 150),
	}

	f3 := frameSpec{payload: bytes.Repeat([]byte{0x5A}, 20)}
	return []frameSpec{f1, f2, f3}
}

func sendFramesRef(t *testing.T, p *Protocol, frames []frameSpec) {
	t.Helper()
	for i, f := range frames {
		if err := p.SendFixedHeaders(f.h1, f.h1Len, f.h2, f.h2Len, f.h3, f.h3Len, f.payload); err != nil {
			t.Fatalf("SendFixedHeaders frame %d: %v", i, err)
		}
	}
}

func appendFrames(t *testing.T, b *TxBatch, frames []frameSpec) {
	t.Helper()
	for i, f := range frames {
		if err := b.AppendFixedHeaders(f.h1, f.h1Len, f.h2, f.h2Len, f.h3, f.h3Len, f.payload); err != nil {
			t.Fatalf("AppendFixedHeaders frame %d: %v", i, err)
		}
	}
}

func TestTxBatchMatchesSingleFrameWrites(t *testing.T) {
	frames := testFrames()

	refConn := newBatchTestConn()
	ref := New(refConn)
	sendFramesRef(t, ref, frames)

	batchConn := newBatchTestConn()
	batched := New(batchConn)
	b := batched.BeginBatch()
	appendFrames(t, &b, frames)
	if err := b.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if !bytes.Equal(batchConn.buf.Bytes(), refConn.buf.Bytes()) {
		t.Fatalf("batched bytes %x, want %x", batchConn.buf.Bytes(), refConn.buf.Bytes())
	}
	if batchConn.writes != 1 {
		t.Fatalf("batched write count %d, want 1", batchConn.writes)
	}
	if refConn.writes != len(frames) {
		t.Fatalf("reference write count %d, want %d", refConn.writes, len(frames))
	}
	if batched.txUsed != 0 {
		t.Fatalf("txUsed = %d after Flush, want 0", batched.txUsed)
	}
	if cap(batched.txBuf) > txBatchLimit {
		t.Fatalf("retained txBuf cap %d exceeds limit %d", cap(batched.txBuf), txBatchLimit)
	}
	// Flush is idempotent; Append after Flush is rejected.
	if err := b.Flush(); err != nil {
		t.Fatalf("second Flush: %v", err)
	}
	if err := b.AppendFixedHeaders([3]byte{}, 0, [8]byte{}, 0, [18]byte{}, 0, nil); err == nil {
		t.Fatal("AppendFixedHeaders succeeded after Flush")
	}
}

func TestTxBatchFlushesInBoundedChunks(t *testing.T) {
	payload := bytes.Repeat([]byte{0x33}, 1600)
	headers := [3]byte{0x02, 0xF0, 0x80}
	var h2 [8]byte
	copy(h2[:], []byte{0x70, 0, 0, 3, 0xec, 0x70, 0x86, 0x48})
	var h3 [18]byte
	copy(h3[:], bytes.Repeat([]byte{0x11}, 10))

	refConn := newBatchTestConn()
	ref := New(refConn)
	batchConn := newBatchTestConn()
	batched := New(batchConn)
	b := batched.BeginBatch()
	const frames = 500
	for i := 0; i < frames; i++ {
		if err := ref.SendFixedHeaders(headers, 3, h2, 8, h3, 10, payload); err != nil {
			t.Fatalf("ref frame %d: %v", i, err)
		}
		if err := b.AppendFixedHeaders(headers, 3, h2, 8, h3, 10, payload); err != nil {
			t.Fatalf("append frame %d: %v", i, err)
		}
	}
	if err := b.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if !bytes.Equal(batchConn.buf.Bytes(), refConn.buf.Bytes()) {
		t.Fatal("batched stream differs from per-frame stream")
	}
	if refConn.writes != frames {
		t.Fatalf("reference writes %d, want %d", refConn.writes, frames)
	}
	if batchConn.writes < 2 {
		t.Fatalf("batched writes %d, want multiple bounded flushes", batchConn.writes)
	}
	for i, n := range batchConn.writeLens {
		if n > txBatchLimit {
			t.Fatalf("write %d length %d exceeds txBatchLimit %d", i, n, txBatchLimit)
		}
	}
	if batched.txUsed != 0 {
		t.Fatalf("txUsed = %d after Flush", batched.txUsed)
	}
	if cap(batched.txBuf) > txBatchLimit {
		t.Fatalf("retained txBuf cap %d exceeds limit %d", cap(batched.txBuf), txBatchLimit)
	}
}

func TestTxBatchBounds16MBBuffer(t *testing.T) {
	conn := newBatchTestConn()
	conn.discard = true
	p := New(conn)
	b := p.BeginBatch()
	payload := bytes.Repeat([]byte{0x42}, 1600)
	var h1 [3]byte
	var h2 [8]byte
	var h3 [18]byte
	const totalBytes = 16 << 20
	frameLen := headerLen + 3 + 8 + 10 + len(payload)
	nFrames := (totalBytes + frameLen - 1) / frameLen
	for i := 0; i < nFrames; i++ {
		if err := b.AppendFixedHeaders(h1, 3, h2, 8, h3, 10, payload); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	if err := b.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if len(conn.writeLens) == 0 {
		t.Fatal("no writes recorded")
	}
	total := 0
	for i, n := range conn.writeLens {
		if n > txBatchLimit {
			t.Fatalf("write %d length %d exceeds %d", i, n, txBatchLimit)
		}
		total += n
	}
	if total != nFrames*frameLen {
		t.Fatalf("wrote %d bytes, want %d", total, nFrames*frameLen)
	}
	if conn.writes >= nFrames/16 {
		t.Fatalf("wrote %d times for %d frames (expected heavy coalescing)", conn.writes, nFrames)
	}
	if cap(p.txBuf) > txBatchLimit {
		t.Fatalf("retained txBuf cap %d exceeds %d", cap(p.txBuf), txBatchLimit)
	}
	if p.txUsed != 0 {
		t.Fatalf("txUsed = %d after Flush", p.txUsed)
	}
}

func TestTxBatchShortWritesAndZeroWriter(t *testing.T) {
	frames := testFrames()
	refConn := newBatchTestConn()
	sendFramesRef(t, New(refConn), frames)
	wantAll := append([]byte(nil), refConn.buf.Bytes()...)

	shortConn := newBatchTestConn()
	shortConn.maxPerWrite = 13
	shortP := New(shortConn)
	b := shortP.BeginBatch()
	appendFrames(t, &b, frames)
	if err := b.Flush(); err != nil {
		t.Fatalf("Flush short writes: %v", err)
	}
	if !bytes.Equal(shortConn.buf.Bytes(), wantAll) {
		t.Fatal("short-write batch bytes differ")
	}
	if shortConn.writes <= len(frames) {
		t.Fatalf("short-write calls = %d, want > %d", shortConn.writes, len(frames))
	}

	// Single-frame SendFixedHeaders must also loop over short writes.
	singleRef := newBatchTestConn()
	if err := New(singleRef).SendFixedHeaders(frames[0].h1, frames[0].h1Len, frames[0].h2, frames[0].h2Len, frames[0].h3, frames[0].h3Len, frames[0].payload); err != nil {
		t.Fatalf("single ref: %v", err)
	}
	firstFrameLen := len(singleRef.buf.Bytes())
	singleShort := newBatchTestConn()
	singleShort.maxPerWrite = 13
	if err := New(singleShort).SendFixedHeaders(frames[0].h1, frames[0].h1Len, frames[0].h2, frames[0].h2Len, frames[0].h3, frames[0].h3Len, frames[0].payload); err != nil {
		t.Fatalf("SendFixedHeaders short writes: %v", err)
	}
	if !bytes.Equal(singleShort.buf.Bytes(), singleRef.buf.Bytes()) {
		t.Fatal("SendFixedHeaders short-write bytes differ")
	}
	if singleShort.writes <= 1 || len(singleShort.buf.Bytes()) != firstFrameLen {
		t.Fatalf("SendFixedHeaders writes=%d len=%d, want multiple writes for %d bytes",
			singleShort.writes, singleShort.buf.Len(), firstFrameLen)
	}

	// SendChunks also loops over short writes.
	chunkRef := newBatchTestConn()
	if err := New(chunkRef).SendChunks([]byte{1, 2}, []byte{3, 4, 5}); err != nil {
		t.Fatalf("SendChunks ref: %v", err)
	}
	chunkShort := newBatchTestConn()
	chunkShort.maxPerWrite = 13
	if err := New(chunkShort).SendChunks([]byte{1, 2}, []byte{3, 4, 5}); err != nil {
		t.Fatalf("SendChunks short: %v", err)
	}
	if !bytes.Equal(chunkShort.buf.Bytes(), chunkRef.buf.Bytes()) {
		t.Fatal("SendChunks short-write bytes differ")
	}

	// A writer returning (0, nil) must produce io.ErrShortWrite rather than spin.
	zero := &zeroWriteConn{}
	zp := New(zero)
	if err := zp.SendFixedHeaders(frames[0].h1, frames[0].h1Len, frames[0].h2, frames[0].h2Len, frames[0].h3, frames[0].h3Len, frames[0].payload); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("SendFixedHeaders zero write error = %v, want io.ErrShortWrite", err)
	}
	zb := zp.BeginBatch()
	if err := zb.AppendFixedHeaders(frames[0].h1, frames[0].h1Len, frames[0].h2, frames[0].h2Len, frames[0].h3, frames[0].h3Len, frames[0].payload); err != nil {
		t.Fatalf("Append zero writer: %v", err)
	}
	if err := zb.Flush(); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("Flush zero writer error = %v, want io.ErrShortWrite", err)
	}
	// Lock must be released: reuse the protocol with a working connection.
	good := newBatchTestConn()
	zp.conn = good
	if err := zp.SendFixedHeaders(frames[0].h1, frames[0].h1Len, frames[0].h2, frames[0].h2Len, frames[0].h3, frames[0].h3Len, frames[0].payload); err != nil {
		t.Fatalf("reuse after zero writer: %v", err)
	}
	if !bytes.Equal(good.buf.Bytes(), singleRef.buf.Bytes()) {
		t.Fatal("reused protocol wrote unexpected bytes")
	}
}

func TestTxBatchWriteErrorResetsState(t *testing.T) {
	frames := testFrames()
	boom := errors.New("write boom")

	// Error during Flush (pending bytes must be discarded).
	failConn := newBatchTestConn()
	failConn.failErr = boom
	failConn.failAfter = 10
	p := New(failConn)
	b := p.BeginBatch()
	if err := b.AppendFixedHeaders(frames[0].h1, frames[0].h1Len, frames[0].h2, frames[0].h2Len, frames[0].h3, frames[0].h3Len, frames[0].payload); err != nil {
		t.Fatalf("append before error: %v", err)
	}
	if err := b.Flush(); !errors.Is(err, boom) {
		t.Fatalf("Flush error = %v, want boom", err)
	}
	if p.txUsed != 0 {
		t.Fatalf("txUsed = %d after failed Flush, want 0", p.txUsed)
	}
	failConn.clearFailure()
	failConn.reset()
	b = p.BeginBatch()
	appendFrames(t, &b, frames)
	if err := b.Flush(); err != nil {
		t.Fatalf("Flush after recovery: %v", err)
	}
	if failConn.buf.Bytes()[0] != 0x03 {
		t.Fatalf("recovered stream starts with %#x, want TPKT 0x03", failConn.buf.Bytes()[0])
	}
	refConn := newBatchTestConn()
	sendFramesRef(t, New(refConn), frames)
	if !bytes.Equal(failConn.buf.Bytes(), refConn.buf.Bytes()) {
		t.Fatal("recovered stream contains stale bytes from failed batch")
	}

	// Error while Append triggers an internal flush: Append returns the error,
	// Flush still releases the transmit lock, and a later batch is clean.
	failConn2 := newBatchTestConn()
	failConn2.failErr = boom
	failConn2.failAfter = 500
	p2 := New(failConn2)
	payload := bytes.Repeat([]byte{0x77}, 1600)
	b2 := p2.BeginBatch()
	var varErr error
	for i := 0; i < 300; i++ {
		if varErr = b2.AppendFixedHeaders([3]byte{2, 0xF0, 0x80}, 3, [8]byte{}, 8, [18]byte{}, 10, payload); varErr != nil {
			break
		}
	}
	if !errors.Is(varErr, boom) {
		t.Fatalf("Append error = %v, want boom", varErr)
	}
	if err := b2.Flush(); err != nil {
		t.Fatalf("Flush after Append error: %v", err)
	}
	if p2.txUsed != 0 {
		t.Fatalf("txUsed = %d after Append error, want 0", p2.txUsed)
	}
	failConn2.clearFailure()
	failConn2.reset()
	gotConn := newBatchTestConn()
	p2.conn = gotConn
	if err := p2.SendFixedHeaders(frames[0].h1, frames[0].h1Len, frames[0].h2, frames[0].h2Len, frames[0].h3, frames[0].h3Len, frames[0].payload); err != nil {
		t.Fatalf("send after Append error: %v", err)
	}
	refSingle := newBatchTestConn()
	sendFramesRef(t, New(refSingle), frames[:1])
	if !bytes.Equal(gotConn.buf.Bytes(), refSingle.buf.Bytes()) {
		t.Fatal("stream after Append error contains stale buffered frames")
	}
}

func TestTxBatchPanicReleasesLock(t *testing.T) {
	frames := testFrames()

	t.Run("Flush", func(t *testing.T) {
		pw := &panicWriteConn{value: "flush panic"}
		p := New(pw)
		b := p.BeginBatch()
		appendFrames(t, &b, frames[:1])
		if got := catchPanic(func() { _ = b.Flush() }); got != "flush panic" {
			t.Fatalf("Flush panic = %v, want flush panic", got)
		}
		if pw.writes != 1 {
			t.Fatalf("panic writer writes = %d, want 1", pw.writes)
		}
		// Flush already marked the batch inactive; Discard must be a safe no-op.
		b.Discard()
		if p.txUsed != 0 {
			t.Fatalf("txUsed = %d after panicking Flush", p.txUsed)
		}
		// The transmit lock must be free: reuse the protocol with a healthy writer.
		good := newBatchTestConn()
		p.conn = good
		b2 := p.BeginBatch()
		appendFrames(t, &b2, frames)
		if err := b2.Flush(); err != nil {
			t.Fatalf("Flush after panicking Flush: %v", err)
		}
		ref := newBatchTestConn()
		sendFramesRef(t, New(ref), frames)
		if !bytes.Equal(good.buf.Bytes(), ref.buf.Bytes()) {
			t.Fatal("recovered stream differs after panicking Flush")
		}
	})

	t.Run("AppendAutoFlush", func(t *testing.T) {
		pw := &panicWriteConn{value: "append panic"}
		p := New(pw)
		payload := bytes.Repeat([]byte{0x44}, 1600)
		b := p.BeginBatch()
		panicked := false
		func() {
			defer func() {
				if r := recover(); r != nil {
					panicked = true
				}
				b.Discard()
			}()
			for i := 0; i < 300; i++ {
				if err := b.AppendFixedHeaders([3]byte{2, 0xF0, 0x80}, 3, [8]byte{}, 8, [18]byte{}, 10, payload); err != nil {
					t.Fatalf("append %d: %v", i, err)
				}
			}
		}()
		if !panicked {
			t.Fatal("expected panic from auto-flush inside AppendFixedHeaders")
		}
		if pw.writes != 1 {
			t.Fatalf("panic writer writes = %d, want 1", pw.writes)
		}
		if p.txUsed != 0 {
			t.Fatalf("txUsed = %d after Discard, want 0", p.txUsed)
		}
		good := newBatchTestConn()
		p.conn = good
		b2 := p.BeginBatch()
		appendFrames(t, &b2, frames[:1])
		if err := b2.Flush(); err != nil {
			t.Fatalf("Flush after panicking auto-flush: %v", err)
		}
		ref := newBatchTestConn()
		sendFramesRef(t, New(ref), frames[:1])
		if !bytes.Equal(good.buf.Bytes(), ref.buf.Bytes()) {
			t.Fatal("recovered stream differs after panicking auto-flush")
		}
	})

	t.Run("DiscardDropsWithoutWriting", func(t *testing.T) {
		conn := newBatchTestConn()
		p := New(conn)
		b := p.BeginBatch()
		appendFrames(t, &b, frames)
		b.Discard()
		b.Discard() // idempotent
		if conn.writes != 0 {
			t.Fatalf("Discard wrote %d times, want 0", conn.writes)
		}
		if p.txUsed != 0 {
			t.Fatalf("txUsed = %d after Discard", p.txUsed)
		}
		b2 := p.BeginBatch()
		appendFrames(t, &b2, frames[:1])
		if err := b2.Flush(); err != nil {
			t.Fatalf("Flush after Discard: %v", err)
		}
		ref := newBatchTestConn()
		sendFramesRef(t, New(ref), frames[:1])
		if !bytes.Equal(conn.buf.Bytes(), ref.buf.Bytes()) {
			t.Fatal("stream after Discard differs")
		}
	})
}

func TestTxBatchValidation(t *testing.T) {
	conn := newBatchTestConn()
	p := New(conn)
	b := p.BeginBatch()
	if err := b.AppendFixedHeaders([3]byte{}, 4, [8]byte{}, 0, [18]byte{}, 0, nil); err == nil {
		t.Fatal("AppendFixedHeaders accepted h1Len > 3")
	}
	if err := b.AppendFixedHeaders([3]byte{}, 0, [8]byte{}, 9, [18]byte{}, 0, nil); err == nil {
		t.Fatal("AppendFixedHeaders accepted h2Len > 8")
	}
	if err := b.AppendFixedHeaders([3]byte{}, 0, [8]byte{}, 0, [18]byte{}, 19, nil); err == nil {
		t.Fatal("AppendFixedHeaders accepted h3Len > 18")
	}
	if err := b.AppendFixedHeaders([3]byte{}, 0, [8]byte{}, 0, [18]byte{}, 0, make([]byte, 0x10000)); err == nil {
		t.Fatal("AppendFixedHeaders accepted oversized TPKT payload")
	}
	// Validation failures must not corrupt the active batch.
	frames := testFrames()
	appendFrames(t, &b, frames[:1])
	if err := b.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	refConn := newBatchTestConn()
	sendFramesRef(t, New(refConn), frames[:1])
	if !bytes.Equal(conn.buf.Bytes(), refConn.buf.Bytes()) {
		t.Fatal("batch after validation errors wrote different bytes")
	}
	if conn.writes != 1 {
		t.Fatalf("writes = %d, want 1", conn.writes)
	}
	var zero TxBatch
	if err := zero.Flush(); err != nil {
		t.Fatalf("zero-value Flush error: %v", err)
	}
	if err := zero.AppendFixedHeaders([3]byte{}, 0, [8]byte{}, 0, [18]byte{}, 0, nil); err == nil {
		t.Fatal("zero-value AppendFixedHeaders succeeded")
	}
}

func BenchmarkSend(b *testing.B) {
	conn := newMockConn()
	p := New(conn)
	data := bytes.Repeat([]byte{0x00}, 1024)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		conn.writeBuf.Reset()
		_ = p.Send(data)
	}
}

func BenchmarkReceive(b *testing.B) {
	var packetBuf bytes.Buffer
	packetBuf.Write([]byte{0x03, 0x00})
	_ = binary.Write(&packetBuf, binary.BigEndian, uint16(1028))
	packetBuf.Write(bytes.Repeat([]byte{0x00}, 1024))
	packetData := packetBuf.Bytes()

	conn := newMockConn()
	p := New(conn)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		conn.readBuf = bytes.NewBuffer(packetData)
		_, _ = p.Receive()
	}
}
