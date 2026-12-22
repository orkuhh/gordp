package mcs

import (
	"bytes"
	"errors"
	"io"
	"testing"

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
