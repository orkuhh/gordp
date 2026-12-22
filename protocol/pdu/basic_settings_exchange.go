package pdu

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/orkuhh/gordp/codec"
)

const (
	rdpVersion5Plus             = 0x00080004
	keyboardTypeIBM101or102Keys = 0x00000004
	projectName                 = "go-rdp"
)

// earlyCapabilityFlags
const (
	ECFSupportErrInfoPDU        uint16 = 0x0001
	ECFWant32BPPSession         uint16 = 0x0002
	ECFSupportStatusInfoPDU     uint16 = 0x0004
	ECFStrongAsymmetricKeys     uint16 = 0x0008
	ECFUnused                   uint16 = 0x0010
	ECFValidConnectionType      uint16 = 0x0020
	ECFSupportMonitorLayoutPDU  uint16 = 0x0040
	ECFSupportNetCharAutodetect uint16 = 0x0080
	ECFSupportDynvcGFXProtocol  uint16 = 0x0100
	ECFSupportDynamicTimeZone   uint16 = 0x0200
	ECFSupportHeartbeatPDU      uint16 = 0x0400
	ECFSupportSkipChannelJoin   uint16 = 0x0800
)

// ClientCoreData contains client core settings sent during the Basic Settings Exchange phase.
// See MS-RDPBCGR section 2.2.1.3.2 for the Client Core Data (TS_UD_CS_CORE) structure.
type ClientCoreData struct {
	Version                uint32
	DesktopWidth           uint16
	DesktopHeight          uint16
	ColorDepth             uint16
	SASSequence            uint16
	KeyboardLayout         uint32
	ClientBuild            uint32
	ClientName             [32]byte
	KeyboardType           uint32
	KeyboardSubType        uint32
	KeyboardFunctionKey    uint32
	ImeFileName            [64]byte
	PostBeta2ColorDepth    uint16
	ClientProductId        uint16
	SerialNumber           uint32
	HighColorDepth         uint16
	SupportedColorDepths   uint16
	EarlyCapabilityFlags   uint16
	ClientDigProductId     [64]byte
	ConnectionType         uint8
	Pad1octet              uint8
	ServerSelectedProtocol uint32
	// Optional extended fields (MS-RDPBCGR 2.2.1.3.2)
	DesktopPhysicalWidth  uint32
	DesktopPhysicalHeight uint32
	DesktopOrientation    uint16
	DesktopScaleFactor    uint32
	DeviceScaleFactor     uint32
}

// Color depth constants from MS-RDPBCGR
const (
	// HighColorDepth values
	HighColor4BPP  uint16 = 0x0004
	HighColor8BPP  uint16 = 0x0008
	HighColor15BPP uint16 = 0x000F
	HighColor16BPP uint16 = 0x0010
	HighColor24BPP uint16 = 0x0018

	// SupportedColorDepths flags
	RNS_UD_24BPP_SUPPORT uint16 = 0x0001
	RNS_UD_16BPP_SUPPORT uint16 = 0x0002
	RNS_UD_15BPP_SUPPORT uint16 = 0x0004
	RNS_UD_32BPP_SUPPORT uint16 = 0x0008
)

func newClientCoreData(selectedProtocol uint32, desktopWidth, desktopHeight uint16, colorDepth int) *ClientCoreData {
	// Set color depth values based on requested depth
	var highColorDepth uint16
	var supportedColorDepths uint16
	earlyCapabilityFlags := ECFSupportErrInfoPDU

	switch colorDepth {
	case 32:
		highColorDepth = HighColor24BPP // 32-bit uses 24-bit high color + ECFWant32BPPSession flag
		supportedColorDepths = RNS_UD_32BPP_SUPPORT | RNS_UD_24BPP_SUPPORT | RNS_UD_16BPP_SUPPORT
		earlyCapabilityFlags |= ECFWant32BPPSession
	case 24:
		highColorDepth = HighColor24BPP
		supportedColorDepths = RNS_UD_24BPP_SUPPORT | RNS_UD_16BPP_SUPPORT
	case 15:
		highColorDepth = HighColor15BPP
		supportedColorDepths = RNS_UD_15BPP_SUPPORT | RNS_UD_16BPP_SUPPORT
	case 8:
		highColorDepth = HighColor8BPP
		supportedColorDepths = RNS_UD_16BPP_SUPPORT // Server may upgrade
	default: // 16-bit
		highColorDepth = HighColor16BPP
		supportedColorDepths = RNS_UD_16BPP_SUPPORT
	}

	data := ClientCoreData{
		Version:                rdpVersion5Plus,
		DesktopWidth:           desktopWidth,
		DesktopHeight:          desktopHeight,
		ColorDepth:             0xCA01,     // RNS_UD_COLOR_8BPP (ignored when HighColorDepth is set)
		SASSequence:            0xAA03,     // RNS_UD_SAS_DEL
		KeyboardLayout:         0x00000409, // US
		ClientBuild:            0xece,
		ClientName:             [32]byte{},
		KeyboardType:           keyboardTypeIBM101or102Keys,
		KeyboardSubType:        0x00000000,
		KeyboardFunctionKey:    12,
		ImeFileName:            [64]byte{},
		PostBeta2ColorDepth:    0xCA03, // RNS_UD_COLOR_16BPP_565 (ignored when HighColorDepth is set)
		ClientProductId:        0x0001,
		SerialNumber:           0x00000000,
		HighColorDepth:         highColorDepth,
		SupportedColorDepths:   supportedColorDepths,
		EarlyCapabilityFlags:   earlyCapabilityFlags,
		ClientDigProductId:     [64]byte{},
		ConnectionType:         0x00,
		Pad1octet:              0x00,
		ServerSelectedProtocol: selectedProtocol,
		// Physical dimensions (in millimeters) - assume standard 96 DPI monitor
		// desktopWidth pixels * 25.4mm/inch / 96 DPI
		DesktopPhysicalWidth:  uint32(float64(desktopWidth) * 25.4 / 96.0),
		DesktopPhysicalHeight: uint32(float64(desktopHeight) * 25.4 / 96.0),
		DesktopOrientation:    0,   // ORIENTATION_LANDSCAPE
		DesktopScaleFactor:    100, // 100% scaling
		DeviceScaleFactor:     100, // 100% scaling
	}

	copy(data.ClientName[:], codec.Encode(projectName))

	return &data
}

const (
	// EncryptionFlag40Bit corresponds to ENCRYPTION_FLAG_40BIT.
	//
	// Deprecated: Use EncryptionMethodFlag40Bit instead.
	EncryptionFlag40Bit uint32 = 0x00000001

	// EncryptionFlag128Bit corresponds to ENCRYPTION_FLAG_128BIT.
	//
	// Deprecated: Use EncryptionMethodFlag128Bit instead.
	EncryptionFlag128Bit uint32 = 0x00000002

	// EncryptionFlag56Bit corresponds to ENCRYPTION_FLAG_56BIT.
	//
	// Deprecated: Use EncryptionMethodFlag56Bit instead.
	EncryptionFlag56Bit uint32 = 0x00000008

	// FIPSEncryptionFlag corresponds to FIPS_ENCRYPTION_FLAG.
	//
	// Deprecated: Use EncryptionMethodFlagFIPS instead.
	FIPSEncryptionFlag uint32 = 0x00000010
)

// ClientSecurityData contains client security settings for encryption negotiation.
// See MS-RDPBCGR section 2.2.1.3.3 for the Client Security Data (TS_UD_CS_SEC) structure.
type ClientSecurityData struct {
	EncryptionMethods    uint32
	ExtEncryptionMethods uint32
}

func newClientSecurityData() *ClientSecurityData {
	data := ClientSecurityData{
		EncryptionMethods:    0,
		ExtEncryptionMethods: 0,
	}

	return &data
}

// ChannelDefinitionStructure defines a static virtual channel requested by the client.
// See MS-RDPBCGR section 2.2.1.3.4.1 for the Channel Definition Structure (CHANNEL_DEF).
type ChannelDefinitionStructure struct {
	Name    [8]byte // seven ANSI chars with null-termination char in the end
	Options uint32
}

// ClientNetworkData contains the list of static virtual channels requested by the client.
// See MS-RDPBCGR section 2.2.1.3.4 for the Client Network Data (TS_UD_CS_NET) structure.
type ClientNetworkData struct {
	ChannelCount    uint32
	ChannelDefArray []ChannelDefinitionStructure
}

// ClientClusterData contains client cluster settings for session redirection.
// See MS-RDPBCGR section 2.2.1.3.5 for the Client Cluster Data (TS_UD_CS_CLUSTER) structure.
type ClientClusterData struct {
	Flags               uint32
	RedirectedSessionID uint32
}

// MonitorDefPrimary marks the primary monitor in MonitorDef.Flags (MS-RDPBCGR 2.2.1.3.6.1).
const MonitorDefPrimary uint32 = 0x00000001

// MonitorDef represents a MONITOR_DEF structure (MS-RDPBCGR 2.2.1.3.6.1).
type MonitorDef struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
	Flags  uint32
}

// ClientMonitorData contains client monitor layout data (TS_UD_CS_MONITOR, CS_MONITOR 0xC005)
// as specified in MS-RDPBCGR section 2.2.1.3.6.
type ClientMonitorData struct {
	Flags    uint32
	Monitors []MonitorDef
}

// Serialize encodes the ClientMonitorData into its wire format with a CS_MONITOR header.
func (d ClientMonitorData) Serialize() []byte {
	const headerLen = 12 // type (2) + length (2) + flags (4) + monitorCount (4)
	totalLen := headerLen + len(d.Monitors)*20
	le := binary.LittleEndian
	out := make([]byte, 0, totalLen)
	out = le.AppendUint16(out, 0xC005)                  // header type CS_MONITOR
	out = le.AppendUint16(out, uint16(totalLen))        // #nosec G115
	out = le.AppendUint32(out, d.Flags)                 // flags (must be 0 per spec)
	out = le.AppendUint32(out, uint32(len(d.Monitors))) // #nosec G115
	for _, m := range d.Monitors {
		out = le.AppendUint32(out, uint32(m.Left))   // #nosec G115
		out = le.AppendUint32(out, uint32(m.Top))    // #nosec G115
		out = le.AppendUint32(out, uint32(m.Right))  // #nosec G115
		out = le.AppendUint32(out, uint32(m.Bottom)) // #nosec G115
		out = le.AppendUint32(out, m.Flags)
	}
	return out
}

// ClientUserDataSet aggregates all client GCC user data blocks sent to the server.
type ClientUserDataSet struct {
	ClientCoreData     *ClientCoreData
	ClientSecurityData *ClientSecurityData
	ClientNetworkData  *ClientNetworkData
	ClientClusterData  *ClientClusterData
	ClientMonitorData  *ClientMonitorData
}

// NewClientUserDataSet creates a new ClientUserDataSet with the specified connection parameters.
func NewClientUserDataSet(selectedProtocol uint32,
	desktopWidth, desktopHeight uint16,
	colorDepth int,
	channelNames []string) *ClientUserDataSet {
	return &ClientUserDataSet{
		ClientCoreData:     newClientCoreData(selectedProtocol, desktopWidth, desktopHeight, colorDepth),
		ClientSecurityData: newClientSecurityData(),
		ClientNetworkData:  newClientNetworkData(channelNames),
	}
}

// Serialize encodes the ClientCoreData into its wire format with a CS_CORE header.
func (data ClientCoreData) Serialize() []byte {
	// Base: 216 bytes (header + fields up to ServerSelectedProtocol)
	// + DesktopPhysicalWidth (4) + DesktopPhysicalHeight (4) + DesktopOrientation (2)
	// + DesktopScaleFactor (4) + DeviceScaleFactor (4) = 234 bytes.
	const dataLen uint16 = 234

	le := binary.LittleEndian
	out := make([]byte, 0, dataLen)

	out = le.AppendUint16(out, 0xC001) // header type CS_CORE
	out = le.AppendUint16(out, dataLen)
	out = le.AppendUint32(out, data.Version)
	out = le.AppendUint16(out, data.DesktopWidth)
	out = le.AppendUint16(out, data.DesktopHeight)
	out = le.AppendUint16(out, data.ColorDepth)
	out = le.AppendUint16(out, data.SASSequence)
	out = le.AppendUint32(out, data.KeyboardLayout)
	out = le.AppendUint32(out, data.ClientBuild)
	out = append(out, data.ClientName[:]...)
	out = le.AppendUint32(out, data.KeyboardType)
	out = le.AppendUint32(out, data.KeyboardSubType)
	out = le.AppendUint32(out, data.KeyboardFunctionKey)
	out = append(out, data.ImeFileName[:]...)
	out = le.AppendUint16(out, data.PostBeta2ColorDepth)
	out = le.AppendUint16(out, data.ClientProductId)
	out = le.AppendUint32(out, data.SerialNumber)
	out = le.AppendUint16(out, data.HighColorDepth)
	out = le.AppendUint16(out, data.SupportedColorDepths)
	out = le.AppendUint16(out, data.EarlyCapabilityFlags)
	out = append(out, data.ClientDigProductId[:]...)
	out = append(out, data.ConnectionType, data.Pad1octet)
	out = le.AppendUint32(out, data.ServerSelectedProtocol)
	// Optional extended fields (MS-RDPBCGR 2.2.1.3.2)
	out = le.AppendUint32(out, data.DesktopPhysicalWidth)
	out = le.AppendUint32(out, data.DesktopPhysicalHeight)
	out = le.AppendUint16(out, data.DesktopOrientation)
	out = le.AppendUint32(out, data.DesktopScaleFactor)
	out = le.AppendUint32(out, data.DeviceScaleFactor)

	return out
}

const (
	// EncryptionMethodFlag40Bit corresponds to 40BIT_ENCRYPTION_FLAG.
	EncryptionMethodFlag40Bit uint32 = 0x00000001

	// EncryptionMethodFlag56Bit corresponds to 56BIT_ENCRYPTION_FLAG.
	EncryptionMethodFlag56Bit uint32 = 0x00000008

	// EncryptionMethodFlag128Bit corresponds to 128BIT_ENCRYPTION_FLAG.
	EncryptionMethodFlag128Bit uint32 = 0x00000002

	// EncryptionMethodFlagFIPS corresponds to FIPS_ENCRYPTION_FLAG.
	EncryptionMethodFlagFIPS uint32 = 0x00000010
)

// Serialize encodes the ClientSecurityData into its wire format with a CS_SECURITY header.
func (data ClientSecurityData) Serialize() []byte {
	const dataLen uint16 = 12
	var out [dataLen]byte
	le := binary.LittleEndian
	le.PutUint16(out[0:2], 0xC002) // header type CS_SECURITY
	le.PutUint16(out[2:4], dataLen)
	le.PutUint32(out[4:8], data.EncryptionMethods)
	le.PutUint32(out[8:12], data.ExtEncryptionMethods)
	return out[:]
}

// Serialize encodes the ChannelDefinitionStructure into its wire format.
func (s ChannelDefinitionStructure) Serialize() []byte {
	var out [12]byte
	copy(out[0:8], s.Name[:])
	binary.LittleEndian.PutUint32(out[8:12], s.Options)
	return out[:]
}

// Static virtual channel options (MS-RDPBCGR 2.2.1.3.4.1).
const (
	channelOptionInitialized  = 0x80000000
	channelOptionEncryptRDP   = 0x40000000
	channelOptionCompressRDP  = 0x00800000
	channelOptionShowProtocol = 0x00200000
)

// ChannelOptions are the options the client opens a static channel with:
// as mstsc does, but not compressed, which the session's updates are.
func ChannelOptions(name string) uint32 { return channelOptions(name) }

// ShowsProtocol reports whether a channel opened with options shows its
// channel PDU headers to the server's endpoint, which then wants
// CHANNEL_FLAG_SHOW_PROTOCOL on every PDU the client sends on it.
func ShowsProtocol(options uint32) bool { return options&channelOptionShowProtocol != 0 }

func channelOptions(name string) uint32 {
	opts := uint32(channelOptionInitialized | channelOptionEncryptRDP)
	if name == "cliprdr" {
		opts |= channelOptionShowProtocol
	}
	return opts
}

func newClientNetworkData(channelNames []string) *ClientNetworkData {
	data := ClientNetworkData{
		ChannelCount: uint32(len(channelNames)), // #nosec G115
	}

	if data.ChannelCount == 0 {
		return &data
	}

	for _, channelName := range channelNames {
		channelDefinition := ChannelDefinitionStructure{}
		copy(channelDefinition.Name[:], channelName)
		channelDefinition.Options = channelOptions(channelName)

		data.ChannelDefArray = append(data.ChannelDefArray, channelDefinition)
	}

	return &data
}

// Serialize encodes the ClientNetworkData into its wire format with a CS_NET header.
func (data ClientNetworkData) Serialize() []byte {
	const headerLen = 8
	pktSize := headerLen + len(data.ChannelDefArray)*12
	le := binary.LittleEndian
	out := make([]byte, 0, pktSize)
	out = le.AppendUint16(out, 0xC003)                            // header type CS_NET
	out = le.AppendUint16(out, uint16(pktSize))                   // #nosec G115
	out = le.AppendUint32(out, uint32(len(data.ChannelDefArray))) // #nosec G115
	for _, channelDef := range data.ChannelDefArray {
		out = append(out, channelDef.Name[:]...)
		out = le.AppendUint32(out, channelDef.Options)
	}
	return out
}

// Serialize encodes the ClientClusterData into its wire format with a CS_CLUSTER header.
func (d ClientClusterData) Serialize() []byte {
	const dataLen uint16 = 12
	var out [dataLen]byte
	le := binary.LittleEndian
	le.PutUint16(out[0:2], 0xC004) // header type CS_CLUSTER
	le.PutUint16(out[2:4], dataLen)
	le.PutUint32(out[4:8], d.Flags)
	le.PutUint32(out[8:12], d.RedirectedSessionID)
	return out[:]
}

// Serialize encodes all client user data blocks into their combined wire format.
func (ud ClientUserDataSet) Serialize() []byte {
	buf := new(bytes.Buffer)

	if ud.ClientCoreData != nil {
		buf.Write(ud.ClientCoreData.Serialize())
	}

	if ud.ClientClusterData != nil {
		buf.Write(ud.ClientClusterData.Serialize())
	}

	if ud.ClientSecurityData != nil {
		buf.Write(ud.ClientSecurityData.Serialize())
	}

	if ud.ClientNetworkData != nil {
		buf.Write(ud.ClientNetworkData.Serialize())
	}

	if ud.ClientMonitorData != nil {
		buf.Write(ud.ClientMonitorData.Serialize())
	}

	return buf.Bytes()
}

// ServerCoreData contains server core settings received during the Basic Settings Exchange phase.
// See MS-RDPBCGR section 2.2.1.4.2 for the Server Core Data (TS_UD_SC_CORE) structure.
type ServerCoreData struct {
	Version                  uint32
	ClientRequestedProtocols uint32
	EarlyCapabilityFlags     uint32

	DataLen uint16
}

// Deserialize decodes the ServerCoreData from its wire format.
func (d *ServerCoreData) Deserialize(wire io.Reader) error {
	var err error

	if d.DataLen < 4 {
		return fmt.Errorf("invalid server core data length: %d", d.DataLen)
	}

	if err = binary.Read(wire, binary.LittleEndian, &d.Version); err != nil {
		return err
	}

	if d.DataLen < 8 {
		return nil
	}

	if err = binary.Read(wire, binary.LittleEndian, &d.ClientRequestedProtocols); err != nil {
		return err
	}

	if d.DataLen < 12 {
		return nil
	}

	if err = binary.Read(wire, binary.LittleEndian, &d.EarlyCapabilityFlags); err != nil {
		return err
	}

	return nil
}

// ServerNetworkData contains the MCS channel ID and virtual channel IDs assigned by the server.
// See MS-RDPBCGR section 2.2.1.4.4 for the Server Network Data (TS_UD_SC_NET) structure.
type ServerNetworkData struct {
	MCSChannelId   uint16
	ChannelCount   uint16
	ChannelIdArray []uint16
}

// Deserialize decodes the ServerNetworkData from its wire format.
func (d *ServerNetworkData) Deserialize(wire io.Reader) error {
	var err error

	if err = binary.Read(wire, binary.LittleEndian, &d.MCSChannelId); err != nil {
		return err
	}

	if err = binary.Read(wire, binary.LittleEndian, &d.ChannelCount); err != nil {
		return err
	}

	if d.ChannelCount == 0 {
		return nil
	}

	if r, ok := wire.(*bytes.Reader); ok && int(d.ChannelCount) > r.Len()/2 {
		return fmt.Errorf("server network data channel count %d exceeds remaining %d bytes", d.ChannelCount, r.Len())
	}

	d.ChannelIdArray = make([]uint16, d.ChannelCount)

	if err = binary.Read(wire, binary.LittleEndian, &d.ChannelIdArray); err != nil {
		return err
	}

	if d.ChannelCount%2 == 0 {
		return nil
	}

	padding := make([]byte, 2)

	if _, err = io.ReadFull(wire, padding); err != nil {
		return err
	}

	return nil
}

// ServerUserData aggregates all server GCC user data blocks received from the server.
type ServerUserData struct {
	ServerCoreData    *ServerCoreData
	ServerNetworkData *ServerNetworkData
}

// Deserialize decodes all server user data blocks from their combined wire format.
func (ud *ServerUserData) Deserialize(wire io.Reader) error {
	var (
		dataType uint16
		dataLen  uint16
		err      error
	)

	for {
		err = binary.Read(wire, binary.LittleEndian, &dataType)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}

		err = binary.Read(wire, binary.LittleEndian, &dataLen)
		if err != nil {
			return err
		}
		if dataLen < 4 {
			return fmt.Errorf("invalid GCC user data length: %d", dataLen)
		}
		dataLen -= 4 // exclude User Data Header

		switch dataType {
		case 0x0C01:
			block := make([]byte, dataLen)
			if _, err = io.ReadFull(wire, block); err != nil {
				return err
			}
			ud.ServerCoreData = &ServerCoreData{DataLen: dataLen}
			if err = ud.ServerCoreData.Deserialize(bytes.NewReader(block)); err != nil {
				return err
			}
		case 0x0C03:
			block := make([]byte, dataLen)
			if _, err = io.ReadFull(wire, block); err != nil {
				return err
			}
			ud.ServerNetworkData = &ServerNetworkData{}
			if err = ud.ServerNetworkData.Deserialize(bytes.NewReader(block)); err != nil {
				return err
			}
		default:
			if _, err = io.CopyN(io.Discard, wire, int64(dataLen)); err != nil {
				return err
			}
		}
	}
}
