package pdu

import (
	"encoding/binary"
	"fmt"
	"io"
)

// ErrorInfoPDUData represents the TS_SET_ERROR_INFO_PDU structure (MS-RDPBCGR 2.2.5.1.1).
type ErrorInfoPDUData struct {
	ErrorInfo uint32
}

// Deserialize decodes the PDU data from wire format.
func (pdu *ErrorInfoPDUData) Deserialize(wire io.Reader) error {
	var b [4]byte
	if _, err := io.ReadFull(wire, b[:]); err != nil {
		return err
	}
	pdu.ErrorInfo = binary.LittleEndian.Uint32(b[:])
	return nil
}

// String returns the hex error code along with its MS-RDPBCGR 2.2.5.1.1
// description when known.
func (pdu *ErrorInfoPDUData) String() string {
	if desc := errorInfoDescription(pdu.ErrorInfo); desc != "" {
		return fmt.Sprintf("0x%08x (%s)", pdu.ErrorInfo, desc)
	}
	return fmt.Sprintf("0x%08x", pdu.ErrorInfo)
}

func errorInfoDescription(code uint32) string {
	switch code {
	case 0x00000000:
		return "ERRINFO_NONE: no error"
	case 0x00000001:
		return "ERRINFO_RPC_INITIATED_DISCONNECT: disconnection initiated by administrative tool"
	case 0x00000002:
		return "ERRINFO_RPC_INITIATED_LOGOFF: logoff initiated by administrative tool"
	case 0x00000003:
		return "ERRINFO_IDLE_TIMEOUT: idle session limit reached"
	case 0x00000004:
		return "ERRINFO_LOGON_TIMEOUT: active session limit reached"
	case 0x00000005:
		return "ERRINFO_DISCONNECTED_BY_OTHERCONNECTION: replaced by another connection"
	case 0x00000006:
		return "ERRINFO_OUT_OF_MEMORY: server out of memory"
	case 0x00000007:
		return "ERRINFO_SERVER_DENIED_CONNECTION: server denied connection"
	case 0x00000009:
		return "ERRINFO_SERVER_INSUFFICIENT_PRIVILEGES: insufficient privileges"
	case 0x0000000A:
		return "ERRINFO_SERVER_FRESH_CREDENTIALS_REQUIRED: fresh credentials required"
	case 0x0000000B:
		return "ERRINFO_RPC_INITIATED_DISCONNECT_BYUSER: disconnection initiated by user"
	case 0x0000000C:
		return "ERRINFO_LOGOFF_BY_USER: logoff initiated by user"
	case 0x0000000F:
		return "ERRINFO_CLOSE_STACK_ON_DRIVER_NOT_READY: display driver not ready"
	case 0x00000010:
		return "ERRINFO_SERVER_DWM_CRASH: server DWM process terminated unexpectedly"
	case 0x00000011:
		return "ERRINFO_CLOSE_STACK_ON_DRIVER_FAILURE: display driver failed to start"
	case 0x00000012:
		return "ERRINFO_CLOSE_STACK_ON_DRIVER_IFACE_FAILURE: display driver interface failure"
	case 0x00000017:
		return "ERRINFO_SERVER_WINLOGON_CRASH: server Winlogon process terminated unexpectedly"
	case 0x00000018:
		return "ERRINFO_SERVER_CSRSS_CRASH: server CSRSS process terminated unexpectedly"
	case 0x00000100:
		return "ERRINFO_LICENSE_INTERNAL: internal licensing error"
	case 0x00000101:
		return "ERRINFO_LICENSE_NO_LICENSE_SERVER: no license server found"
	case 0x00000102:
		return "ERRINFO_LICENSE_NO_LICENSE: no client access licenses available"
	case 0x00000103:
		return "ERRINFO_LICENSE_BAD_CLIENT_MSG: invalid licensing message from client"
	case 0x00000104:
		return "ERRINFO_LICENSE_HWID_DOESNT_MATCH_LICENSE: hardware ID does not match license"
	case 0x00000105:
		return "ERRINFO_LICENSE_BAD_CLIENT_LICENSE: invalid client license format"
	case 0x00000106:
		return "ERRINFO_LICENSE_CANT_FINISH_PROTOCOL: licensing protocol interrupted"
	case 0x00000107:
		return "ERRINFO_LICENSE_CLIENT_ENDED_PROTOCOL: client ended licensing protocol"
	case 0x00000108:
		return "ERRINFO_LICENSE_BAD_CLIENT_ENCRYPTION: invalid client licensing encryption"
	case 0x00000109:
		return "ERRINFO_LICENSE_CANT_UPGRADE_LICENSE: cannot upgrade client license"
	case 0x0000010A:
		return "ERRINFO_LICENSE_NO_REMOTE_CONNECTIONS: remote connections not allowed"
	case 0x00000400:
		return "ERRINFO_CB_DESTINATION_NOT_FOUND: connection broker destination not found"
	case 0x00000402:
		return "ERRINFO_CB_LOADING_DESTINATION: connection broker loading destination"
	case 0x00000404:
		return "ERRINFO_CB_REDIRECTING_TO_DESTINATION: connection broker redirection failed"
	case 0x00000405:
		return "ERRINFO_CB_SESSION_ONLINE_VM_WAKE: connection broker VM wake failed"
	case 0x00000406:
		return "ERRINFO_CB_SESSION_ONLINE_VM_BOOT: connection broker VM boot failed"
	case 0x00000407:
		return "ERRINFO_CB_SESSION_ONLINE_VM_NO_DNS: connection broker VM IP lookup failed"
	case 0x00000408:
		return "ERRINFO_CB_DESTINATION_POOL_NOT_FREE: connection broker destination pool not free"
	case 0x000010C9:
		return "ERRINFO_UNKNOWNPDUTYPE2: unknown Share Data Header pduType2"
	case 0x000010CA:
		return "ERRINFO_UNKNOWNPDUTYPE: unknown Share Control Header pduType"
	case 0x000010CB:
		return "ERRINFO_DATAPDUSEQUENCE: data PDU received out of sequence"
	case 0x000010CD:
		return "ERRINFO_CONTROLPDUSEQUENCE: control PDU received out of sequence"
	case 0x000010CE:
		return "ERRINFO_INVALIDCONTROLPDUACTION: invalid control PDU action"
	case 0x000010CF:
		return "ERRINFO_INVALIDINPUTPDUTYPE: invalid input PDU event type"
	case 0x000010D0:
		return "ERRINFO_INVALIDINPUTPDUMOUSE: invalid mouse input PDU"
	case 0x000010D1:
		return "ERRINFO_INVALIDREFRESHRECTPDU: invalid refresh rect PDU"
	case 0x000010D2:
		return "ERRINFO_CREATEUSERDATAFAILED: server failed to create user data"
	case 0x000010D3:
		return "ERRINFO_CONNECTFAILED: server connection failed"
	case 0x000010D4:
		return "ERRINFO_CONFIRMACTIVEHASWRONGSHAREID: confirm active PDU has wrong share ID"
	case 0x000010D5:
		return "ERRINFO_CONFIRMACTIVEWRONGORIGINATOR: confirm active PDU has wrong originator"
	case 0x0000112A:
		return "ERRINFO_VCDECOMPRESSEDREASSEMBLEFAILED: virtual channel decompression reassembly failed"
	case 0x0000112B:
		return "ERRINFO_VCDATATOOLONG: virtual channel data exceeds chunk size"
	case 0x0000112C:
		return "ERRINFO_BAD_FRAME_ACK_DATA: insufficient frame acknowledge data"
	case 0x0000112D:
		return "ERRINFO_GRAPHICSMODENOTSUPPORTED: requested graphics mode not supported"
	case 0x0000112E:
		return "ERRINFO_GRAPHICSSUBSYSTEMRESETFAILED: graphics subsystem reset failed"
	case 0x0000112F:
		return "ERRINFO_GRAPHICSSUBSYSTEMFAILED: graphics subsystem failed"
	case 0x00001192:
		return "ERRINFO_DECRYPT_FAILED: RDP decryption failed"
	default:
		return ""
	}
}
