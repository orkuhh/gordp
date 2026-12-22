package rdp

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/orkuhh/gordp/logging"
	"github.com/orkuhh/gordp/protocol/pdu"
)

const (
	maxFinalizationPDUs  = 64
	finalizationDeadline = 30 * time.Second
)

func (c *Client) connectionFinalization() error {
	var err error

	c.mu.RLock()
	shareID := c.shareID
	userID := c.userID
	globalCh := c.channelIDMap["global"]
	c.mu.RUnlock()

	synchronize := pdu.NewSynchronize(shareID, userID)
	if err = c.mcsLayer.Send(userID, globalCh, synchronize.Serialize()); err != nil {
		return err
	}

	controlCooperate := pdu.NewControl(shareID, userID, pdu.ControlActionCooperate)
	if err = c.mcsLayer.Send(userID, globalCh, controlCooperate.Serialize()); err != nil {
		return err
	}

	controlRequestControl := pdu.NewControl(shareID, userID, pdu.ControlActionRequestControl)
	if err = c.mcsLayer.Send(userID, globalCh, controlRequestControl.Serialize()); err != nil {
		return err
	}

	fontList := pdu.NewFontList(shareID, userID)

	err = c.mcsLayer.Send(userID, globalCh, fontList.Serialize())
	if err != nil {
		return err
	}

	if conn, closed := c.currentConn(); !closed && conn != nil {
		_ = conn.SetReadDeadline(time.Now().Add(finalizationDeadline))
		defer func() { _ = conn.SetReadDeadline(time.Time{}) }()
	}

	var (
		serverSynchronizeReceived bool
		controlCooperateReceived  bool
		grantedControlReceived    bool
		fontMapReceived           bool

		dataPDU *pdu.Data
		wire    io.Reader
	)

	for range maxFinalizationPDUs {
		if serverSynchronizeReceived && controlCooperateReceived && grantedControlReceived && fontMapReceived {
			return nil
		}

		wire, err = c.receiveIO()
		if err != nil {
			return err
		}

		dataPDU = &pdu.Data{}
		if err = dataPDU.Deserialize(wire); err != nil {
			return err
		}

		pduType2 := dataPDU.ShareDataHeader.PDUType2
		if logging.DebugEnabled() {
			logging.Debug("Finalization: got pduType2=%d", pduType2)
		}

		switch {
		case pduType2.IsSynchronize():
			serverSynchronizeReceived = true
		case pduType2.IsControl():
			if dataPDU.ControlPDUData.Action == pdu.ControlActionCooperate {
				controlCooperateReceived = true
			}

			if dataPDU.ControlPDUData.Action == pdu.ControlActionGrantedControl {
				grantedControlReceived = true
			}
		case pduType2.IsFontmap():
			fontMapReceived = true
		case pduType2.IsErrorInfo():
			c.lastErrorInfo.Store(dataPDU.ErrorInfoPDUData.ErrorInfo)
			return fmt.Errorf("server error info: %d", dataPDU.ErrorInfoPDUData.ErrorInfo)
		default:
			logging.Debug("Finalization: skipping server message with pduType2 = %d", pduType2)
		}
	}

	if serverSynchronizeReceived && controlCooperateReceived && grantedControlReceived && fontMapReceived {
		return nil
	}
	return errors.New("connection finalization exceeded maximum PDU count")
}
