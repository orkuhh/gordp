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
