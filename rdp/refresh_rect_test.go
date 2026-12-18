package rdp

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"github.com/orkuhh/gordp/protocol/mcs"
	"github.com/orkuhh/gordp/protocol/pdu"
	"github.com/orkuhh/gordp/protocol/tpkt"
	"github.com/orkuhh/gordp/protocol/x224"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildShareDataHeader(t *testing.T) {
	tests := []struct {
		name      string
		shareID   uint32
		userID    uint16
		pduType2  uint8
		data      []byte
		checkFunc func(t *testing.T, result []byte)
	}{
		{
			name:     "basic header with empty data",
			shareID:  0x12345678,
			userID:   1001,
			pduType2: 0x21, // PDUTYPE2_REFRESH_RECT
			data:     []byte{},
			checkFunc: func(t *testing.T, result []byte) {
				require.Len(t, result, 12) // 4+1+1+2+1+1+2+0 = 12 bytes

				// Check shareID
				assert.Equal(t, uint32(0x12345678), binary.LittleEndian.Uint32(result[0:4]))
				// Check pad1
				assert.Equal(t, uint8(0), result[4])
				// Check streamId (STREAM_LOW = 1)
				assert.Equal(t, uint8(1), result[5])
				// Check uncompressedLength (4 + 0 = 4)
				assert.Equal(t, uint16(4), binary.LittleEndian.Uint16(result[6:8]))
				// Check pduType2
				assert.Equal(t, uint8(0x21), result[8])
				// Check compressedType
				assert.Equal(t, uint8(0), result[9])
				// Check compressedLength
				assert.Equal(t, uint16(0), binary.LittleEndian.Uint16(result[10:12]))
			},
		},
		{
			name:     "header with data",
			shareID:  0xABCDEF01,
			userID:   2000,
			pduType2: 0x33,
			data:     []byte{0x01, 0x02, 0x03, 0x04, 0x05},
			checkFunc: func(t *testing.T, result []byte) {
				require.Len(t, result, 17) // 12 + 5 bytes of data

				// Check shareID
				assert.Equal(t, uint32(0xABCDEF01), binary.LittleEndian.Uint32(result[0:4]))
				// Check uncompressedLength (4 + 5 = 9)
				assert.Equal(t, uint16(9), binary.LittleEndian.Uint16(result[6:8]))
				// Check pduType2
				assert.Equal(t, uint8(0x33), result[8])
				// Check data
				assert.Equal(t, []byte{0x01, 0x02, 0x03, 0x04, 0x05}, result[12:17])
			},
		},
		{
			name:     "zero shareID",
			shareID:  0,
			userID:   0,
			pduType2: 0x00,
			data:     []byte{0xFF},
			checkFunc: func(t *testing.T, result []byte) {
				require.Len(t, result, 13)
				assert.Equal(t, uint32(0), binary.LittleEndian.Uint32(result[0:4]))
				assert.Equal(t, []byte{0xFF}, result[12:13])
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := buildShareDataHeader(tt.shareID, tt.userID, tt.pduType2, tt.data)
			tt.checkFunc(t, result)
		})
	}
}

func TestBuildShareControlHeader(t *testing.T) {
	tests := []struct {
		name      string
		pduType   uint16
		pduSource uint16
		data      []byte
		checkFunc func(t *testing.T, result []byte)
	}{
		{
			name:      "basic header with empty data",
			pduType:   0x0007, // PDUTYPE_DATAPDU
			pduSource: 1001,
			data:      []byte{},
			checkFunc: func(t *testing.T, result []byte) {
				require.Len(t, result, 6) // 2+2+2+0 = 6 bytes

				// Check totalLength (6 + 0 = 6)
				assert.Equal(t, uint16(6), binary.LittleEndian.Uint16(result[0:2]))
				// Check pduType with version (0x0007 | (1 << 4) = 0x0017)
				assert.Equal(t, uint16(0x0017), binary.LittleEndian.Uint16(result[2:4]))
				// Check pduSource
				assert.Equal(t, uint16(1001), binary.LittleEndian.Uint16(result[4:6]))
			},
		},
		{
			name:      "header with data",
			pduType:   0x0001,
			pduSource: 2000,
			data:      []byte{0xAA, 0xBB, 0xCC, 0xDD},
			checkFunc: func(t *testing.T, result []byte) {
				require.Len(t, result, 10) // 6 + 4 bytes of data

				// Check totalLength (6 + 4 = 10)
				assert.Equal(t, uint16(10), binary.LittleEndian.Uint16(result[0:2]))
				// Check pduType with version (0x0001 | (1 << 4) = 0x0011)
				assert.Equal(t, uint16(0x0011), binary.LittleEndian.Uint16(result[2:4]))
				// Check pduSource
				assert.Equal(t, uint16(2000), binary.LittleEndian.Uint16(result[4:6]))
				// Check data
				assert.Equal(t, []byte{0xAA, 0xBB, 0xCC, 0xDD}, result[6:10])
			},
		},
		{
			name:      "zero values",
			pduType:   0x0000,
			pduSource: 0,
			data:      []byte{},
			checkFunc: func(t *testing.T, result []byte) {
				require.Len(t, result, 6)
				assert.Equal(t, uint16(6), binary.LittleEndian.Uint16(result[0:2]))
				// pduType 0 | (1 << 4) = 0x0010
				assert.Equal(t, uint16(0x0010), binary.LittleEndian.Uint16(result[2:4]))
				assert.Equal(t, uint16(0), binary.LittleEndian.Uint16(result[4:6]))
			},
		},
		{
			name:      "large data",
			pduType:   0x0007,
			pduSource: 65535,
			data:      make([]byte, 100),
			checkFunc: func(t *testing.T, result []byte) {
				require.Len(t, result, 106)
				// Check totalLength (6 + 100 = 106)
				assert.Equal(t, uint16(106), binary.LittleEndian.Uint16(result[0:2]))
				// Check pduSource
				assert.Equal(t, uint16(65535), binary.LittleEndian.Uint16(result[4:6]))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := buildShareControlHeader(tt.pduType, tt.pduSource, tt.data)
			tt.checkFunc(t, result)
		})
	}
}

func TestBuildShareDataHeader_UserIDIgnored(t *testing.T) {
	// The userID parameter is unused in buildShareDataHeader (it's in the signature but ignored)
	result1 := buildShareDataHeader(0x1234, 1000, 0x21, []byte{0x01})
	result2 := buildShareDataHeader(0x1234, 2000, 0x21, []byte{0x01})

	assert.Equal(t, result1, result2, "userID should be ignored in buildShareDataHeader")
}

func TestSuppressOutput(t *testing.T) {
	var sent [][]byte
	c := &Client{
		userID:        1001,
		shareID:       0x12345678,
		desktopWidth:  1280,
		desktopHeight: 720,
		channelIDMap:  map[string]uint16{"global": 1003},
		mcsLayer: &MockMCSLayer{
			SendFunc: func(userID, ch uint16, data []byte) error {
				assert.Equal(t, uint16(1001), userID)
				assert.Equal(t, uint16(1003), ch)
				sent = append(sent, append([]byte(nil), data...))
				return nil
			},
		},
	}

	// Server without SuppressOutputSupport -> no-op.
	require.NoError(t, c.SuppressOutput(false, 0, 0))
	assert.Empty(t, sent)

	// Enable server SuppressOutputSupport.
	c.serverCapabilitySets = []pdu.CapabilitySet{{
		CapabilitySetType: pdu.CapabilitySetTypeGeneral,
		GeneralCapabilitySet: &pdu.GeneralCapabilitySet{
			SuppressOutputSupport: 1,
		},
	}}

	// Pause display updates (4-byte payload, no rect).
	require.NoError(t, c.SuppressOutput(false, 0, 0))
	require.Len(t, sent, 1)
	pkt := sent[0]
	require.Len(t, pkt, 6+12+4)
	assert.Equal(t, uint16(0x0017), binary.LittleEndian.Uint16(pkt[2:4]))
	assert.Equal(t, uint8(0x23), pkt[14])
	assert.Equal(t, []byte{0, 0, 0, 0}, pkt[18:22])

	// Resume display updates with explicit size.
	require.NoError(t, c.SuppressOutput(true, 1920, 1080))
	require.Len(t, sent, 2)
	pkt = sent[1]
	require.Len(t, pkt, 6+12+12)
	assert.Equal(t, uint8(0x23), pkt[14])
	assert.Equal(t, []byte{1, 0, 0, 0, 0, 0, 0, 0, 0x7f, 0x07, 0x37, 0x04}, pkt[18:30])

	// Zero width/height falls back to c.desktopWidth x c.desktopHeight.
	require.NoError(t, c.SuppressOutput(true, 0, 0))
	require.Len(t, sent, 3)
	pkt = sent[2]
	assert.Equal(t, []byte{1, 0, 0, 0, 0, 0, 0, 0, 0xff, 0x04, 0xcf, 0x02}, pkt[18:30])
}

func TestRefreshRectAndSize(t *testing.T) {
	var sent [][]byte
	c := &Client{
		userID:        1001,
		shareID:       0x12345678,
		desktopWidth:  1280,
		desktopHeight: 720,
		channelIDMap:  map[string]uint16{"global": 1003},
		mcsLayer: &MockMCSLayer{
			SendFunc: func(userID, ch uint16, data []byte) error {
				assert.Equal(t, uint16(1001), userID)
				assert.Equal(t, uint16(1003), ch)
				sent = append(sent, append([]byte(nil), data...))
				return nil
			},
		},
	}

	// Default RefreshRect uses negotiated desktop size (0,0)-(1279,719).
	require.NoError(t, c.RefreshRect())
	require.Len(t, sent, 1)
	pkt := sent[0]
	require.Len(t, pkt, 6+12+12)
	assert.Equal(t, uint16(0x0017), binary.LittleEndian.Uint16(pkt[2:4]))
	assert.Equal(t, uint8(0x21), pkt[14])
	assert.Equal(t, []byte{1, 0, 0, 0, 0, 0, 0, 0, 0xff, 0x04, 0xcf, 0x02}, pkt[18:30])

	// Explicit RefreshRectSize covers dynamically resized desktop (0,0)-(1919,1079).
	require.NoError(t, c.RefreshRectSize(1920, 1080))
	require.Len(t, sent, 2)
	pkt = sent[1]
	assert.Equal(t, uint8(0x21), pkt[14])
	assert.Equal(t, []byte{1, 0, 0, 0, 0, 0, 0, 0, 0x7f, 0x07, 0x37, 0x04}, pkt[18:30])

	// Server explicitly advertising RefreshRectSupport=0 suppresses sending.
	c.serverCapabilitySets = []pdu.CapabilitySet{{
		CapabilitySetType: pdu.CapabilitySetTypeGeneral,
		GeneralCapabilitySet: &pdu.GeneralCapabilitySet{
			RefreshRectSupport: 0,
		},
	}}
	require.NoError(t, c.RefreshRect())
	assert.Len(t, sent, 2)

	// Server advertising RefreshRectSupport=1 resumes sending.
	c.serverCapabilitySets[0].GeneralCapabilitySet.RefreshRectSupport = 1
	require.NoError(t, c.RefreshRect())
	assert.Len(t, sent, 3)
}

func buildServerDemandActiveWire(shareID uint32, caps []pdu.CapabilitySet) []byte {
	var capBytes bytes.Buffer
	for i := range caps {
		capBytes.Write(caps[i].Serialize())
	}
	srcDesc := []byte("RDP\x00")
	combinedLen := uint16(4 + capBytes.Len())
	totalLen := uint16(6 + 4 + 2 + 2 + len(srcDesc) + int(combinedLen) + 4)

	hdr := pdu.ShareControlHeader{
		TotalLength: totalLen,
		PDUType:     pdu.TypeDemandActive,
		PDUSource:   1002,
	}
	var buf bytes.Buffer
	buf.Write(hdr.Serialize())
	_ = binary.Write(&buf, binary.LittleEndian, shareID)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(srcDesc)))
	_ = binary.Write(&buf, binary.LittleEndian, combinedLen)
	buf.Write(srcDesc)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(caps)))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // pad2Octets
	buf.Write(capBytes.Bytes())
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0)) // SessionId
	return buf.Bytes()
}

func TestCapabilitiesExchangeServerCapsAndConfirmActive(t *testing.T) {
	runExchange := func(vcChunk uint32, suppress uint8) (*Client, []byte) {
		genCap := pdu.NewGeneralCapabilitySet()
		genCap.GeneralCapabilitySet.SuppressOutputSupport = suppress
		vcCap := pdu.CapabilitySet{
			CapabilitySetType: pdu.CapabilitySetTypeVirtualChannel,
			VirtualChannelCapabilitySet: &pdu.VirtualChannelCapabilitySet{
				Flags:       0x00000000,
				VCChunkSize: vcChunk,
			},
		}
		bmpCap := pdu.NewBitmapCapabilitySet(1920, 1080)
		// Include an unparsed cap set in between to ensure stream stays aligned.
		soundCap := pdu.NewSoundCapabilitySet()

		demandWire := buildServerDemandActiveWire(0x000103EA, []pdu.CapabilitySet{
			genCap, soundCap, bmpCap, vcCap,
		})

		var confirmWire []byte
		mockMCS := &MockMCSLayer{
			ReceiveFunc: func() (uint16, io.Reader, error) {
				return 1003, bytes.NewReader(demandWire), nil
			},
			SendFunc: func(_, _ uint16, data []byte) error {
				confirmWire = append([]byte(nil), data...)
				return nil
			},
		}
		c := &Client{
			userID:       1007,
			channelIDMap: map[string]uint16{"global": 1003, "cliprdr": 1004},
			mcsLayer:     mockMCS,
		}
		require.NoError(t, c.capabilitiesExchange())
		return c, confirmWire
	}

	// 1. Server advertises SuppressOutputSupport=1 and VCChunkSize=16256.
	c, confirmWire := runExchange(16256, 1)
	assert.Equal(t, uint16(1920), c.desktopWidth)
	assert.Equal(t, uint16(1080), c.desktopHeight)
	assert.Equal(t, 16256, c.serverVCChunkSize)
	assert.Equal(t, 16256, c.vcChunkSize())

	// SuppressOutput must emit a PDU after real ServerDemandActive deserialization.
	var suppressSent [][]byte
	c.mcsLayer.(*MockMCSLayer).SendFunc = func(_, _ uint16, data []byte) error {
		suppressSent = append(suppressSent, append([]byte(nil), data...))
		return nil
	}
	require.NoError(t, c.SuppressOutput(false, 0, 0))
	require.Len(t, suppressSent, 1, "SuppressOutputSupport from GeneralCapabilitySet must be parsed")

	// SendChannel must chunk at negotiated 16256 bytes (2 frames for 32512 bytes, not 21).
	fc := &framingConn{}
	c.conn = fc
	c.tpktLayer = tpkt.New(c)
	c.x224Layer = x224.New(c.tpktLayer)
	c.mcsLayer = mcs.New(c.x224Layer)
	require.NoError(t, c.SendChannel("cliprdr", make([]byte, 32512)))
	assert.Len(t, fc.frames, 2, "32512-byte upload with 16256-byte VCChunkSize should use 2 chunks")

	// Verify ClientConfirmActive wire payload advertises PointerCache=100 and LargePointer (96|384).
	require.Greater(t, len(confirmWire), 20)
	le := binary.LittleEndian
	srcLen := int(le.Uint16(confirmWire[12:14]))
	off := 16 + srcLen
	numCaps := int(le.Uint16(confirmWire[off : off+2]))
	off += 4
	var sawPointer, sawLargePointer bool
	for range numCaps {
		require.LessOrEqual(t, off+4, len(confirmWire))
		capType := pdu.CapabilitySetType(le.Uint16(confirmWire[off : off+2]))
		capLen := int(le.Uint16(confirmWire[off+2 : off+4]))
		require.GreaterOrEqual(t, capLen, 4)
		body := confirmWire[off+4 : off+capLen]
		switch capType {
		case pdu.CapabilitySetTypePointer:
			require.GreaterOrEqual(t, len(body), 6)
			assert.Equal(t, uint16(100), le.Uint16(body[2:4]), "ColorPointerCacheSize")
			assert.Equal(t, uint16(100), le.Uint16(body[4:6]), "PointerCacheSize")
			sawPointer = true
		case pdu.CapabilitySetTypeLargePointer:
			require.GreaterOrEqual(t, len(body), 2)
			assert.Equal(t, uint16(pdu.LargePointerFlag96x96|pdu.LargePointerFlag384x384), le.Uint16(body[0:2]))
			sawLargePointer = true
		}
		off += capLen
	}
	assert.True(t, sawPointer, "ClientConfirmActive must include PointerCapabilitySet")
	assert.True(t, sawLargePointer, "ClientConfirmActive must include LargePointerCapabilitySet")

	// 2. Oversized server VCChunkSize clamps to pdu.MaxVCChunkSize; undersized falls back to 1600.
	cBig, _ := runExchange(65535, 0)
	assert.Equal(t, pdu.MaxVCChunkSize, cBig.vcChunkSize())

	cSmall, _ := runExchange(800, 0)
	assert.Equal(t, channelChunkLength, cSmall.vcChunkSize())

	cZero, _ := runExchange(0, 0)
	assert.Equal(t, channelChunkLength, cZero.vcChunkSize())
}

func buildServerUserDataWire(earlyCaps uint32) []byte {
	var buf bytes.Buffer
	// SC_CORE (0x0C01), len=16: Version(4) + ClientRequestedProtocols(4) + EarlyCapabilityFlags(4)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0x0C01))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0x00080004))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(2))
	_ = binary.Write(&buf, binary.LittleEndian, earlyCaps)
	// SC_NET (0x0C03), len=12: MCSChannelId(2) + ChannelCount(2) + ChannelId[0](2) + pad(2)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0x0C03))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(12))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1003))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1004))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	return buf.Bytes()
}

func TestSkipChannelJoinNegotiation(t *testing.T) {
	for _, tc := range []struct {
		name           string
		serverCaps     uint32
		expectSkipJoin bool
	}{
		{"server supports skip channel join", 0x00000008, true},
		{"server lacks skip channel join", 0x00000001, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sentUserData []byte
			mockMCS := &MockMCSLayer{
				ConnectFunc: func(userData []byte) (io.Reader, error) {
					sentUserData = append([]byte(nil), userData...)
					return bytes.NewReader(buildServerUserDataWire(tc.serverCaps)), nil
				},
				AttachUserFunc: func() (uint16, error) { return 1007, nil },
			}
			c := &Client{
				desktopWidth:     1280,
				desktopHeight:    720,
				colorDepth:       32,
				selectedProtocol: pdu.NegotiationProtocolSSL,
				channels:         []string{"cliprdr"},
				mcsLayer:         mockMCS,
			}

			require.NoError(t, c.basicSettingsExchange())
			// ClientCoreData starts with CS_CORE header (4B); EarlyCapabilityFlags sits at byte offset 144..146
			// (before ClientDigProductId[64], ConnectionType[1], Pad1octet[1], ServerSelectedProtocol[4]).
			require.GreaterOrEqual(t, len(sentUserData), 146)
			clientECF := binary.LittleEndian.Uint16(sentUserData[144:146])
			assert.NotZero(t, clientECF&pdu.ECFSupportSkipChannelJoin, "client must advertise ECFSupportSkipChannelJoin")
			assert.Equal(t, tc.expectSkipJoin, c.skipChannelJoin)

			require.NoError(t, c.channelConnection())
			if tc.expectSkipJoin {
				assert.Empty(t, mockMCS.JoinChannelsCalls, "MCS ChannelJoin must be skipped when negotiated")
			} else {
				assert.Len(t, mockMCS.JoinChannelsCalls, 1, "MCS ChannelJoin must run when server lacks support")
			}
		})
	}
}
