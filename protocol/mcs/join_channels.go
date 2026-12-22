package mcs

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/orkuhh/gordp/protocol/encoding"
)

// ClientChannelJoinRequest represents an MCS Channel Join Request PDU (T.125).
type ClientChannelJoinRequest struct {
	Initiator uint16
	ChannelId uint16
}

// Serialize encodes the channel join request to wire format.
func (pdu *ClientChannelJoinRequest) Serialize() []byte {
	buf := new(bytes.Buffer)

	encoding.PerWriteInteger16(pdu.Initiator, 1001, buf)
	encoding.PerWriteInteger16(pdu.ChannelId, 0, buf)

	return buf.Bytes()
}

// ServerChannelJoinConfirm represents an MCS Channel Join Confirm PDU (T.125).
type ServerChannelJoinConfirm struct {
	Result    uint8
	Initiator uint16
	Requested uint16
	ChannelId uint16
}

// Deserialize decodes the channel join confirm from wire format.
func (pdu *ServerChannelJoinConfirm) Deserialize(wire io.Reader) error {
	var err error

	pdu.Result, err = encoding.PerReadEnumerates(wire)
	if err != nil {
		return err
	}

	pdu.Initiator, err = encoding.PerReadInteger16(1001, wire)
	if err != nil {
		return err
	}

	pdu.Requested, err = encoding.PerReadInteger16(0, wire)
	if err != nil {
		return err
	}

	// optional
	pdu.ChannelId, err = encoding.PerReadInteger16(0, wire)
	switch {
	case errors.Is(err, nil), // pass
		errors.Is(err, io.EOF):
	default:
		return err
	}

	return nil
}

// JoinChannels pipelines MCS Channel Join Requests for every entry in
// channelIDMap and validates each corresponding confirm.
func (p *Protocol) JoinChannels(userID uint16, channelIDMap map[string]uint16) error {
	if len(channelIDMap) == 0 {
		return nil
	}

	type channelEntry struct {
		name string
		id   uint16
	}
	entries := make([]channelEntry, 0, len(channelIDMap))
	idToName := make(map[uint16]string, len(channelIDMap))
	for channelName, channelID := range channelIDMap {
		entries = append(entries, channelEntry{name: channelName, id: channelID})
		idToName[channelID] = channelName
	}
	slices.SortFunc(entries, func(a, b channelEntry) int {
		if c := cmp.Compare(a.id, b.id); c != 0 {
			return c
		}
		return cmp.Compare(a.name, b.name)
	})

	// Pipeline all ChannelJoinRequests before awaiting confirms to eliminate per-channel RTT stalls.
	for _, ch := range entries {
		req := DomainPDU{
			Application: channelJoinRequest,
			ClientChannelJoinRequest: &ClientChannelJoinRequest{
				Initiator: userID,
				ChannelId: ch.id,
			},
		}

		if err := p.x224Conn.Send(req.Serialize()); err != nil {
			return fmt.Errorf("client MCS channel join request for channel=%s: %w", ch.name, err)
		}
	}

	remaining := make(map[uint16]int, len(entries))
	for _, ch := range entries {
		remaining[ch.id]++
	}

	for range entries {
		wire, err := p.x224Conn.Receive()
		if err != nil {
			return err
		}

		var resp DomainPDU
		if err = resp.Deserialize(wire); err != nil {
			return fmt.Errorf("server MCS channel join confirm response: %w", err)
		}

		if resp.ServerChannelJoinConfirm == nil {
			return errors.New("server MCS channel join confirm missing payload")
		}
		reqID := resp.ServerChannelJoinConfirm.Requested
		if resp.ServerChannelJoinConfirm.Result != RTSuccessful {
			channelName := idToName[reqID]
			if channelName == "" {
				channelName = fmt.Sprintf("id=%d", reqID)
			}
			return fmt.Errorf(
				"unsuccessful MCS channel join confirm for channel=%s; result=%d",
				channelName,
				resp.ServerChannelJoinConfirm.Result,
			)
		}
		if _, ok := idToName[reqID]; !ok {
			return fmt.Errorf("unexpected MCS channel join confirm for channel id=%d", reqID)
		}
		if remaining[reqID] == 0 {
			return fmt.Errorf("duplicate MCS channel join confirm for channel=%s", idToName[reqID])
		}
		remaining[reqID]--
		if remaining[reqID] == 0 {
			delete(remaining, reqID)
		}
	}

	if len(remaining) != 0 {
		return errors.New("missing MCS channel join confirms")
	}

	return nil
}
