package rdp

import "io"

// MockMCSLayer implements a mock for MCS layer testing.
type MockMCSLayer struct {
	SendFunc         func(userID, channelID uint16, data []byte) error
	ReceiveFunc      func() (channelID uint16, reader io.Reader, err error)
	ConnectFunc      func(userData []byte) (io.Reader, error)
	ErectDomainFunc  func() error
	AttachUserFunc   func() (uint16, error)
	JoinChannelsFunc func(userID uint16, channelIDMap map[string]uint16) error

	SendCalls         []mockSendCall
	ReceiveCalls      int
	ConnectCalls      [][]byte
	ErectDomainCalls  int
	AttachUserCalls   int
	JoinChannelsCalls []mockJoinChannelsCall
}

type mockSendCall struct {
	UserID    uint16
	ChannelID uint16
	Data      []byte
}

type mockJoinChannelsCall struct {
	UserID       uint16
	ChannelIDMap map[string]uint16
}

func (m *MockMCSLayer) Send(userID, channelID uint16, data []byte) error {
	m.SendCalls = append(m.SendCalls, mockSendCall{userID, channelID, data})
	if m.SendFunc != nil {
		return m.SendFunc(userID, channelID, data)
	}
	return nil
}

func (m *MockMCSLayer) Receive() (uint16, io.Reader, error) {
	m.ReceiveCalls++
	if m.ReceiveFunc != nil {
		return m.ReceiveFunc()
	}
	return 0, nil, nil
}

func (m *MockMCSLayer) Connect(userData []byte) (io.Reader, error) {
	m.ConnectCalls = append(m.ConnectCalls, userData)
	if m.ConnectFunc != nil {
		return m.ConnectFunc(userData)
	}
	return nil, nil
}

func (m *MockMCSLayer) ErectDomain() error {
	m.ErectDomainCalls++
	if m.ErectDomainFunc != nil {
		return m.ErectDomainFunc()
	}
	return nil
}

func (m *MockMCSLayer) AttachUser() (uint16, error) {
	m.AttachUserCalls++
	if m.AttachUserFunc != nil {
		return m.AttachUserFunc()
	}
	return 1001, nil
}

func (m *MockMCSLayer) JoinChannels(userID uint16, channelIDMap map[string]uint16) error {
	m.JoinChannelsCalls = append(m.JoinChannelsCalls, mockJoinChannelsCall{userID, channelIDMap})
	if m.JoinChannelsFunc != nil {
		return m.JoinChannelsFunc(userID, channelIDMap)
	}
	return nil
}
