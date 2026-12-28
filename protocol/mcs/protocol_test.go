package mcs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/orkuhh/gordp/protocol/tpkt"
	"github.com/orkuhh/gordp/protocol/x224"
	"github.com/stretchr/testify/require"
)

type mockX224Conn struct {
	sendErr     error
	sendCalled  bool
	sendData    []byte
	receiveData io.Reader
	receiveErr  error
}

func (m *mockX224Conn) Send(pduData []byte) error {
	m.sendCalled = true
	m.sendData = pduData
	return m.sendErr
}

func (m *mockX224Conn) Receive() (io.Reader, error) {
	return m.receiveData, m.receiveErr
}

func TestProtocol_Send(t *testing.T) {
	testCases := []struct {
		name      string
		userID    uint16
		channelID uint16
		data      []byte
		sendErr   error
		wantErr   bool
	}{
		{name: "successful send", userID: 1007, channelID: 1003, data: []byte{0x01, 0x02, 0x03}},
		{name: "send error", userID: 1007, channelID: 1003, data: []byte{0x01}, sendErr: errors.New("connection closed"), wantErr: true},
		{name: "empty data", userID: 1007, channelID: 1003, data: []byte{}},
		{name: "oversized payload rejected", userID: 1007, channelID: 1003, data: make([]byte, 0x4000), wantErr: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockX224Conn{sendErr: tc.sendErr}
			err := newWithConn(mock).Send(tc.userID, tc.channelID, tc.data)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.True(t, mock.sendCalled)
			require.NotEmpty(t, mock.sendData)
		})
	}
}

func TestProtocol_Receive(t *testing.T) {
	testCases := []struct {
		name        string
		receiveData []byte
		receiveErr  error
		wantChannel uint16
		wantErr     bool
	}{
		{name: "successful receive", receiveData: []byte{0x68, 0x00, 0x06, 0x03, 0xeb, 0x00, 0x04}, wantChannel: 1003},
		{name: "receive error", receiveErr: errors.New("connection closed"), wantErr: true},
		{name: "disconnect ultimatum", receiveData: []byte{0x20, 0x80}, wantErr: true},
		{name: "unknown application", receiveData: []byte{0x28}, wantErr: true},
		{name: "malformed data", receiveData: []byte{0x68}, wantErr: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockX224Conn{receiveData: bytes.NewBuffer(tc.receiveData), receiveErr: tc.receiveErr}
			ch, _, err := newWithConn(mock).Receive()
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantChannel, ch)
		})
	}
}

type mockX224SeqConn struct {
	sent     [][]byte
	recvSeq  [][]byte
	recvIdx  int
	bytesPkt []byte
}

func (m *mockX224SeqConn) Send(pduData []byte) error {
	m.sent = append(m.sent, append([]byte(nil), pduData...))
	return nil
}

func (m *mockX224SeqConn) Receive() (io.Reader, error) {
	if m.recvIdx >= len(m.recvSeq) {
		return nil, io.EOF
	}
	b := m.recvSeq[m.recvIdx]
	m.recvIdx++
	return bytes.NewReader(b), nil
}

func (m *mockX224SeqConn) ReceiveBytes() ([]byte, error) {
	return m.bytesPkt, nil
}

func TestAttachUserOptionalInitiator(t *testing.T) {
	// Non-success result omitting optional Initiator should report unsuccessful attach, not io.EOF.
	mock := &mockX224SeqConn{
		recvSeq: [][]byte{{byte(attachUserConfirm << 2), RTUserRejected}},
	}
	_, err := newWithConn(mock).AttachUser()
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsuccessful MCS attach user")
}

func TestJoinChannelsRejectsDuplicateAndUnexpected(t *testing.T) {
	// Duplicate confirm for channel 1003 when requesting 1003 and 1004.
	dupConfirm := []byte{byte(channelJoinConfirm << 2), RTSuccessful, 0x00, 0x01, 0x03, 0xeb, 0x03, 0xeb}
	mock := &mockX224SeqConn{recvSeq: [][]byte{dupConfirm, dupConfirm}}
	err := newWithConn(mock).JoinChannels(1002, map[string]uint16{"a": 1003, "b": 1004})
	require.Error(t, err)
	require.Contains(t, err.Error(), "duplicate")

	// Unexpected channel confirm id 1009.
	badConfirm := []byte{byte(channelJoinConfirm << 2), RTSuccessful, 0x00, 0x01, 0x03, 0xf1, 0x03, 0xf1}
	mock = &mockX224SeqConn{recvSeq: [][]byte{badConfirm}}
	err = newWithConn(mock).JoinChannels(1002, map[string]uint16{"a": 1003})
	require.Error(t, err)
	require.Contains(t, err.Error(), "unexpected")
}

func TestSendValidationAndReceiveBytesPERLength(t *testing.T) {
	mock := &mockX224SeqConn{}
	p := newWithConn(mock)
	require.Error(t, p.Send(1000, 1003, []byte{1}))
	require.Error(t, p.SendSVCChunk(1000, 1003, 1, 3, [10]byte{}, 0, []byte{1}))
	require.Error(t, p.SendSVCChunk(1001, 1003, 1, 3, [10]byte{}, -1, []byte{1}))
	require.Error(t, p.SendSVCChunk(1001, 1003, 1, 3, [10]byte{}, 11, []byte{1}))

	// Fragmented PER length 0xC0 must be rejected.
	mock.bytesPkt = []byte{byte(SendDataIndication << 2), 0x00, 0x01, 0x03, 0xeb, 0x70, 0xC0, 0x00}
	_, _, err := p.ReceiveBytes()
	require.Error(t, err)

	// Declared length exceeding packet must be rejected.
	mock.bytesPkt = []byte{byte(SendDataIndication << 2), 0x00, 0x01, 0x03, 0xeb, 0x70, 0x05, 0xaa, 0xbb}
	_, _, err = p.ReceiveBytes()
	require.Error(t, err)

	// Valid short length slices exact payload bytes.
	mock.bytesPkt = []byte{byte(SendDataIndication << 2), 0x00, 0x01, 0x03, 0xeb, 0x70, 0x02, 0xaa, 0xbb, 0xff}
	ch, data, err := p.ReceiveBytes()
	require.NoError(t, err)
	require.Equal(t, uint16(1003), ch)
	require.Equal(t, []byte{0xaa, 0xbb}, data)
}

type mcsCaptureConn struct {
	buf    bytes.Buffer
	writes int
}

func (c *mcsCaptureConn) Read([]byte) (int, error) { return 0, io.EOF }
func (c *mcsCaptureConn) Close() error             { return nil }
func (c *mcsCaptureConn) Write(p []byte) (int, error) {
	c.writes++
	return c.buf.Write(p)
}

func newMCSTransport() (*tpkt.Protocol, *Protocol, *mcsCaptureConn) {
	conn := &mcsCaptureConn{}
	tp := tpkt.New(conn)
	return tp, New(x224.New(tp)), conn
}

type recordingX224 struct {
	sent [][]byte
}

func (r *recordingX224) Send(data []byte) error {
	r.sent = append(r.sent, append([]byte(nil), data...))
	return nil
}
func (r *recordingX224) Receive() (io.Reader, error) { return nil, io.EOF }

func makeSVCData(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*29 + 5)
	}
	return b
}

// sendSVCChunksPerChunk reproduces the old per-chunk call sequence used by the
// RDP callers before batching.
func sendSVCChunksPerChunk(p *Protocol, userID, channelID uint16, baseFlags uint32, chunkSize int, data []byte) error {
	for off := 0; off == 0 || off < len(data); off += chunkSize {
		end := min(off+chunkSize, len(data))
		flags := baseFlags
		if off == 0 {
			flags |= svcFlagFirst
		}
		if end == len(data) {
			flags |= svcFlagLast
		}
		var zero [10]byte
		if err := p.SendSVCChunk(userID, channelID, uint32(len(data)), flags, zero, 0, data[off:end]); err != nil {
			return err
		}
		if len(data) == 0 {
			break
		}
	}
	return nil
}

func TestSendSVCChunksMatchesPerChunkWire(t *testing.T) {
	cases := []struct {
		name      string
		userID    uint16
		chunkSize int
		baseFlags uint32
		data      []byte
	}{
		{"zero-data", 1001, 137, 0x10, nil},
		{"single-chunk-per-1byte", 1001, 500, 0, makeSVCData(100)},
		{"per-length-boundary-127", 1001, 119, 0, makeSVCData(119)},
		{"per-length-boundary-128", 1001, 120, 0, makeSVCData(120)},
		{"tiny-chunks", 1001, 7, 0x10, makeSVCData(40)},
		{"many-chunks", 1001, 137, 0x10, makeSVCData(5000)},
		{"default-1600", 1001, 1600, 0, makeSVCData(40000)},
		{"max-16256", 1007, 16256, 0x10, makeSVCData(40000)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			batchTp, batchP, batchConn := newMCSTransport()
			require.NoError(t, batchP.SendSVCChunks(batchTp, tc.userID, 1004, tc.baseFlags, tc.chunkSize, tc.data))

			_, refP, refConn := newMCSTransport()
			require.NoError(t, sendSVCChunksPerChunk(refP, tc.userID, 1004, tc.baseFlags, tc.chunkSize, tc.data))

			require.Equal(t, refConn.buf.Bytes(), batchConn.buf.Bytes(), "batched wire must be bit-identical")
			require.Equal(t, 1, batchConn.writes, "all sub-256KiB chunks should coalesce into one write")
			chunks := 1
			if len(tc.data) > 0 {
				chunks = (len(tc.data) + tc.chunkSize - 1) / tc.chunkSize
			}
			require.Equal(t, chunks, refConn.writes, "reference writes one packet per chunk")
		})
	}
}

func TestSVCBatchMatchesPerChunkWithPrefixes(t *testing.T) {
	const userID, channelID = uint16(1007), uint16(1005)
	type entry struct {
		totalLen  uint32
		flags     uint32
		prefix    [10]byte
		prefixLen int
		payload   []byte
	}
	entries := []entry{
		{totalLen: 2 + 117, flags: svcFlagFirst | svcFlagLast, prefixLen: 2, payload: makeSVCData(117)}, // pduLen 127
		{totalLen: 2 + 118, flags: svcFlagFirst | svcFlagLast, prefixLen: 2, payload: makeSVCData(118)}, // pduLen 128
		{totalLen: 9 + 1583, flags: svcFlagFirst | svcFlagLast, prefixLen: 9, payload: makeSVCData(1583)},
		{totalLen: 5 + 17, flags: svcFlagFirst | svcFlagLast, prefixLen: 5, payload: makeSVCData(17)},
		{totalLen: 10, flags: svcFlagFirst | svcFlagLast, prefixLen: 10, payload: nil},
		{totalLen: 3, flags: svcFlagFirst | svcFlagLast, prefixLen: 0, payload: makeSVCData(3)},
	}
	for i := range entries {
		for j := 0; j < entries[i].prefixLen; j++ {
			entries[i].prefix[j] = byte(0x80 + i*11 + j)
		}
	}
	batchTp, batchP, batchConn := newMCSTransport()
	batch, err := batchP.BeginSVCBatch(batchTp, userID, channelID)
	require.NoError(t, err)
	_, refP, refConn := newMCSTransport()
	for i, e := range entries {
		require.NoError(t, batch.Append(e.totalLen, e.flags, e.prefix, e.prefixLen, e.payload), "append %d", i)
		require.NoError(t, refP.SendSVCChunk(userID, channelID, e.totalLen, e.flags, e.prefix, e.prefixLen, e.payload), "ref %d", i)
	}
	require.NoError(t, batch.Flush())
	require.Equal(t, refConn.buf.Bytes(), batchConn.buf.Bytes())
	require.Equal(t, 1, batchConn.writes)
	require.Equal(t, len(entries), refConn.writes)

	// Flush is idempotent and Append after Flush is rejected.
	require.NoError(t, batch.Flush())
	require.Error(t, batch.Append(1, svcFlagFirst|svcFlagLast, [10]byte{}, 0, []byte{1}))
}

func TestSendSVCChunksFallbackAndSingleChunk(t *testing.T) {
	data := makeSVCData(350)
	const chunkSize = 100

	// t == nil falls back to x224 Send per chunk with identical SVC payloads.
	rec := &recordingX224{}
	p := newWithConn(rec)
	require.NoError(t, p.SendSVCChunks(nil, 1007, 1005, 0x10, chunkSize, data))

	refRec := &recordingX224{}
	refP := newWithConn(refRec)
	require.NoError(t, sendSVCChunksPerChunk(refP, 1007, 1005, 0x10, chunkSize, data))
	require.Equal(t, refRec.sent, rec.sent)
	require.Equal(t, 4, len(rec.sent))
	for i, chunk := range rec.sent {
		hdrLen := 7
		if len(chunk) >= 8 && chunk[6]&0x80 != 0 {
			hdrLen = 8
		}
		require.GreaterOrEqual(t, len(chunk), hdrLen+8)
		body := chunk[hdrLen:]
		require.Equal(t, uint32(len(data)), binary.LittleEndian.Uint32(body[0:4]), "chunk %d totalLen", i)
		require.Equal(t, 8+min(chunkSize, len(data)-i*chunkSize), len(body), "chunk %d body len", i)
	}

	// Single-chunk messages use the existing SendSVCChunk path through x224
	// (not the TPKT batch path), preserving its fast path and error behavior.
	conn := &mcsCaptureConn{}
	tp := tpkt.New(conn)
	singleRec := &recordingX224{}
	singleP := newWithConn(singleRec)
	require.NoError(t, singleP.SendSVCChunks(tp, 1007, 1005, 0, 100, data[:50]))
	require.Equal(t, 0, conn.writes, "single-chunk path should not open a TPKT batch")
	require.Equal(t, 1, len(singleRec.sent))
	singleRefRec := &recordingX224{}
	require.NoError(t, newWithConn(singleRefRec).SendSVCChunk(1007, 1005, 50, svcFlagFirst|svcFlagLast, [10]byte{}, 0, data[:50]))
	require.Equal(t, singleRefRec.sent, singleRec.sent)
}

func TestSVCBatchValidationAndErrors(t *testing.T) {
	tp, p, conn := newMCSTransport()

	_, err := p.BeginSVCBatch(tp, 1000, 1005)
	require.Error(t, err)
	// Invalid BeginSVCBatch must not leave the TPKT transmit lock held.
	probe := tp.BeginBatch()
	require.NoError(t, probe.Flush())

	require.Error(t, p.SendSVCChunks(tp, 1001, 1005, 0, 0, []byte{1}))
	require.Error(t, p.SendSVCChunks(tp, 1001, 1005, 0, 20000, makeSVCData(30000)))
	probe = tp.BeginBatch()
	require.NoError(t, probe.Flush(), "failed SendSVCChunks must release batch lock")
	require.Equal(t, 0, conn.writes)

	batch, err := p.BeginSVCBatch(tp, 1001, 1005)
	require.NoError(t, err)
	require.Error(t, batch.Append(1, svcFlagFirst|svcFlagLast, [10]byte{}, -1, []byte{1}))
	require.Error(t, batch.Append(1, svcFlagFirst|svcFlagLast, [10]byte{}, 11, []byte{1}))
	require.Error(t, batch.Append(1, svcFlagFirst|svcFlagLast, [10]byte{}, 0, make([]byte, 16376))) // pduLen 16384
	require.NoError(t, batch.Flush())
	require.NoError(t, batch.Flush())
	require.Equal(t, 0, conn.writes, "validation failures must not write bytes")
	require.Error(t, batch.Append(1, svcFlagFirst|svcFlagLast, [10]byte{}, 0, []byte{1}))

	var zero SVCBatch
	require.Error(t, zero.Append(1, svcFlagFirst|svcFlagLast, [10]byte{}, 0, []byte{1}))
	require.NoError(t, zero.Flush())

	// Transport errors propagate through Append/Flush with wrapping.
	pipeErr := errors.New("pipe boom")
	failTp := tpkt.New(&failWriteConn{err: pipeErr})
	failP := New(x224.New(failTp))
	b, err := failP.BeginSVCBatch(failTp, 1001, 1005)
	require.NoError(t, err)
	require.NoError(t, b.Append(10, svcFlagFirst|svcFlagLast, [10]byte{}, 0, makeSVCData(10)))
	require.ErrorIs(t, b.Flush(), pipeErr)
}

type failWriteConn struct {
	err error
}

func (c *failWriteConn) Read([]byte) (int, error)    { return 0, io.EOF }
func (c *failWriteConn) Close() error                { return nil }
func (c *failWriteConn) Write(p []byte) (int, error) { return 0, c.err }
