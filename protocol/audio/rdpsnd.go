// Package audio implements RDP audio virtual channel protocols.
// MS-RDPEA: Remote Desktop Protocol Audio Output Virtual Channel Extension
// MS-RDPEAI: Remote Desktop Protocol Audio Input Virtual Channel Extension
package audio

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

// Channel names for audio
const (
	ChannelRDPSND = "rdpsnd" // Audio output (server -> client)
	ChannelAUDIN  = "audin"  // Audio input (client -> server) - dynamic virtual channel
)

// RDPSND message types (MS-RDPEA 2.2.2).
const (
	MsgClose       uint8 = 0x01
	MsgWave        uint8 = 0x02
	MsgSetVolume   uint8 = 0x03
	MsgSetPitch    uint8 = 0x04
	MsgWaveConfirm uint8 = 0x05
	MsgTraining    uint8 = 0x06
	MsgFormats     uint8 = 0x07
	MsgCryptKey    uint8 = 0x08
	MsgWaveEncrypt uint8 = 0x09
	MsgUDPWave     uint8 = 0x0A
	MsgUDPWaveLast uint8 = 0x0B
	MsgQualityMode uint8 = 0x0C
	MsgWave2       uint8 = 0x0D
)

// Deprecated RDPSND message type aliases. Use Msg* constants instead.
const (
	// Deprecated: Use MsgClose instead.
	SND_CLOSE = MsgClose
	// Deprecated: Use MsgWave instead.
	SND_WAVE = MsgWave
	// Deprecated: Use MsgSetVolume instead.
	SND_SET_VOLUME = MsgSetVolume
	// Deprecated: Use MsgSetPitch instead.
	SND_SET_PITCH = MsgSetPitch
	// Deprecated: Use MsgWaveConfirm instead.
	SND_WAVE_CONFIRM = MsgWaveConfirm
	// Deprecated: Use MsgTraining instead.
	SND_TRAINING = MsgTraining
	// Deprecated: Use MsgFormats instead.
	SND_FORMATS = MsgFormats
	// Deprecated: Use MsgCryptKey instead.
	SND_CRYPT_KEY = MsgCryptKey
	// Deprecated: Use MsgWaveEncrypt instead.
	SND_WAVE_ENCRYPT = MsgWaveEncrypt
	// Deprecated: Use MsgUDPWave instead.
	SND_UDP_WAVE = MsgUDPWave
	// Deprecated: Use MsgUDPWaveLast instead.
	SND_UDP_WAVE_LAST = MsgUDPWaveLast
	// Deprecated: Use MsgQualityMode instead.
	SND_QUALITYMODE = MsgQualityMode
	// Deprecated: Use MsgWave2 instead.
	SND_WAVE2 = MsgWave2
)

// Audio format tags (WAVE format identifiers).
const (
	FormatPCM    uint16 = 0x0001
	FormatADPCM  uint16 = 0x0002
	FormatALaw   uint16 = 0x0006
	FormatMuLaw  uint16 = 0x0007
	FormatGSM610 uint16 = 0x0031
	FormatMP3    uint16 = 0x0055
	FormatAAC    uint16 = 0x00FF
)

// Deprecated WAVE format tag aliases. Use Format* constants instead.
const (
	// Deprecated: Use FormatPCM instead.
	WAVE_FORMAT_PCM = FormatPCM
	// Deprecated: Use FormatADPCM instead.
	WAVE_FORMAT_ADPCM = FormatADPCM
	// Deprecated: Use FormatALaw instead.
	WAVE_FORMAT_ALAW = FormatALaw
	// Deprecated: Use FormatMuLaw instead.
	WAVE_FORMAT_MULAW = FormatMuLaw
	// Deprecated: Use FormatGSM610 instead.
	WAVE_FORMAT_GSM610 = FormatGSM610
	// Deprecated: Use FormatAAC instead.
	WAVE_FORMAT_AAC = FormatAAC
	// Deprecated: Use FormatMP3 instead.
	WAVE_FORMAT_MPEGLAYER3 = FormatMP3
)

// Client capability flags (MS-RDPEA)
const (
	TSSNDCAPS_ALIVE  uint32 = 0x00000001
	TSSNDCAPS_VOLUME uint32 = 0x00000002
	TSSNDCAPS_PITCH  uint32 = 0x00000004
)

// PDUHeader represents the RDPSND PDU header
type PDUHeader struct {
	MsgType  uint8
	Reserved uint8
	BodySize uint16
}

// Serialize encodes the PDU header to wire format.
func (h *PDUHeader) Serialize() []byte {
	buf := make([]byte, 4)
	buf[0] = h.MsgType
	buf[1] = h.Reserved
	binary.LittleEndian.PutUint16(buf[2:4], h.BodySize)
	return buf
}

// Deserialize decodes the PDU header from wire format.
func (h *PDUHeader) Deserialize(r io.Reader) error {
	return binary.Read(r, binary.LittleEndian, h)
}

// AudioFormat represents an audio format descriptor
type AudioFormat struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	ExtraDataSize  uint16
	ExtraData      []byte
}

// Serialize encodes the audio format descriptor to wire format.
func (f *AudioFormat) Serialize() []byte {
	extraLen := min(len(f.ExtraData), math.MaxUint16)
	size := 18 + extraLen
	buf := make([]byte, size)
	binary.LittleEndian.PutUint16(buf[0:2], f.FormatTag)
	binary.LittleEndian.PutUint16(buf[2:4], f.Channels)
	binary.LittleEndian.PutUint32(buf[4:8], f.SamplesPerSec)
	binary.LittleEndian.PutUint32(buf[8:12], f.AvgBytesPerSec)
	binary.LittleEndian.PutUint16(buf[12:14], f.BlockAlign)
	binary.LittleEndian.PutUint16(buf[14:16], f.BitsPerSample)
	binary.LittleEndian.PutUint16(buf[16:18], uint16(extraLen)) // #nosec G115 -- clamped above
	if extraLen > 0 {
		copy(buf[18:], f.ExtraData[:extraLen])
	}
	return buf
}

// Deserialize decodes an audio format descriptor from wire format.
func (f *AudioFormat) Deserialize(r io.Reader) error {
	if err := binary.Read(r, binary.LittleEndian, &f.FormatTag); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &f.Channels); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &f.SamplesPerSec); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &f.AvgBytesPerSec); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &f.BlockAlign); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &f.BitsPerSample); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &f.ExtraDataSize); err != nil {
		return err
	}
	if f.ExtraDataSize > 0 {
		if br, ok := r.(*bytes.Reader); ok && int(f.ExtraDataSize) > br.Len() {
			return fmt.Errorf("audio format extra data size %d exceeds remaining %d bytes", f.ExtraDataSize, br.Len())
		}
		f.ExtraData = make([]byte, f.ExtraDataSize)
		if _, err := io.ReadFull(r, f.ExtraData); err != nil {
			return err
		}
	}
	return nil
}

// String returns a human-readable format description.
func (f *AudioFormat) String() string {
	var formatName string
	switch f.FormatTag {
	case FormatPCM:
		formatName = "PCM"
	case FormatADPCM:
		formatName = "ADPCM"
	case FormatALaw:
		formatName = "A-Law"
	case FormatMuLaw:
		formatName = "µ-Law"
	case FormatGSM610:
		formatName = "GSM 6.10"
	case FormatAAC:
		formatName = "AAC"
	case FormatMP3:
		formatName = "MP3"
	default:
		formatName = fmt.Sprintf("0x%04X", f.FormatTag)
	}
	return fmt.Sprintf("%s %dHz %dch %dbit", formatName, f.SamplesPerSec, f.Channels, f.BitsPerSample)
}

// ServerAudioFormats represents the server's audio format list (SNDC_FORMATS)
type ServerAudioFormats struct {
	Flags              uint32
	Volume             uint32
	Pitch              uint32
	DGramPort          uint16
	NumFormats         uint16
	LastBlockConfirmed uint8
	Version            uint16
	Pad                uint8
	Formats            []AudioFormat
}

// Deserialize decodes the server audio format list from wire format.
func (s *ServerAudioFormats) Deserialize(data []byte) error {
	if len(data) < 20 {
		return fmt.Errorf("server audio formats too short: %d", len(data))
	}
	r := bytes.NewReader(data)

	if err := binary.Read(r, binary.LittleEndian, &s.Flags); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &s.Volume); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &s.Pitch); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &s.DGramPort); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &s.NumFormats); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &s.LastBlockConfirmed); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &s.Version); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &s.Pad); err != nil {
		return err
	}

	if int(s.NumFormats) > r.Len()/18 {
		return fmt.Errorf("server audio formats count %d exceeds remaining %d bytes", s.NumFormats, r.Len())
	}

	s.Formats = make([]AudioFormat, s.NumFormats)
	for i := uint16(0); i < s.NumFormats; i++ {
		if err := s.Formats[i].Deserialize(r); err != nil {
			return fmt.Errorf("format %d: %w", i, err)
		}
	}

	return nil
}

// ClientAudioFormats represents the client's response with supported formats
type ClientAudioFormats struct {
	Flags              uint32
	Volume             uint32
	Pitch              uint32
	DGramPort          uint16
	NumFormats         uint16
	LastBlockConfirmed uint8
	Version            uint16
	Pad                uint8
	Formats            []AudioFormat
}

// Serialize encodes the client audio format list to wire format.
func (c *ClientAudioFormats) Serialize() []byte {
	numFormats := min(len(c.Formats), math.MaxUint16)
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, c.Flags)
	_ = binary.Write(&buf, binary.LittleEndian, c.Volume)
	_ = binary.Write(&buf, binary.LittleEndian, c.Pitch)
	_ = binary.Write(&buf, binary.LittleEndian, c.DGramPort)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(numFormats)) // #nosec G115 -- clamped above
	_ = binary.Write(&buf, binary.LittleEndian, c.LastBlockConfirmed)
	_ = binary.Write(&buf, binary.LittleEndian, c.Version)
	_ = binary.Write(&buf, binary.LittleEndian, c.Pad)

	for _, format := range c.Formats[:numFormats] {
		buf.Write(format.Serialize())
	}

	return buf.Bytes()
}

// TrainingPDU represents SNDC_TRAINING
type TrainingPDU struct {
	Timestamp uint16
	PackSize  uint16
	Data      []byte
}

// Deserialize decodes a training PDU from wire format.
func (t *TrainingPDU) Deserialize(data []byte) error {
	if len(data) < 4 {
		return fmt.Errorf("training PDU too short")
	}
	r := bytes.NewReader(data)
	if err := binary.Read(r, binary.LittleEndian, &t.Timestamp); err != nil {
		return err
	}
	if err := binary.Read(r, binary.LittleEndian, &t.PackSize); err != nil {
		return err
	}
	// wPackSize counts the whole PDU, its 4-byte header too (MS-RDPEA
	// 2.2.3.1): the data is whatever follows, which the client only
	// echoes the size of.
	t.Data = data[4:]
	return nil
}

// TrainingConfirmPDU represents SNDC_TRAINING_CONFIRM (client response)
type TrainingConfirmPDU struct {
	Timestamp uint16
	PackSize  uint16
}

// Serialize encodes the training confirmation PDU to wire format.
func (t *TrainingConfirmPDU) Serialize() []byte {
	buf := make([]byte, 4)
	binary.LittleEndian.PutUint16(buf[0:2], t.Timestamp)
	binary.LittleEndian.PutUint16(buf[2:4], t.PackSize)
	return buf
}

// WaveInfoPDU represents SNDC_WAVE (first part of audio data)
type WaveInfoPDU struct {
	Timestamp   uint16
	FormatNo    uint16
	BlockNo     uint8
	Padding     [3]byte
	InitialData []byte // First 4 bytes of audio data
}

// Deserialize decodes a wave info PDU from wire format.
func (w *WaveInfoPDU) Deserialize(data []byte) error {
	if len(data) < 12 {
		return fmt.Errorf("wave info too short")
	}
	_ = data[11]
	w.Timestamp = binary.LittleEndian.Uint16(data[0:2])
	w.FormatNo = binary.LittleEndian.Uint16(data[2:4])
	w.BlockNo = data[4]
	copy(w.Padding[:], data[5:8])
	if cap(w.InitialData) >= 4 {
		w.InitialData = w.InitialData[:4]
	} else {
		w.InitialData = make([]byte, 4)
	}
	copy(w.InitialData, data[8:12])
	return nil
}

// Wave2PDU represents SNDC_WAVE2 (simplified wave PDU).
// Per MS-RDPEA, bytes 8..12 on the wire carry dwAudioTimeStamp (milliseconds
// elapsed since system startup), not a payload length; DataSize keeps its
// pre-existing exported name for compatibility.
type Wave2PDU struct {
	Timestamp uint16
	FormatNo  uint16
	BlockNo   uint8
	Padding   [3]byte
	DataSize  uint32 // wire field dwAudioTimeStamp (MS-RDPEA), not payload length
	Data      []byte
}

// Deserialize decodes a wave2 PDU from wire format.
func (w *Wave2PDU) Deserialize(data []byte) error {
	if len(data) < 12 {
		return fmt.Errorf("wave2 PDU too short")
	}
	_ = data[11]
	w.Timestamp = binary.LittleEndian.Uint16(data[0:2])
	w.FormatNo = binary.LittleEndian.Uint16(data[2:4])
	w.BlockNo = data[4]
	copy(w.Padding[:], data[5:8])
	w.DataSize = binary.LittleEndian.Uint32(data[8:12])

	remaining := len(data) - 12
	if remaining > 0 {
		w.Data = make([]byte, remaining)
		copy(w.Data, data[12:])
		return nil
	}
	w.Data = nil
	return nil
}

// WaveConfirmPDU represents SNDC_WAVECONFIRM (client acknowledgment)
type WaveConfirmPDU struct {
	Timestamp      uint16
	ConfirmedBlock uint8
	Padding        uint8
}

// Serialize encodes the wave confirmation PDU to wire format.
func (w *WaveConfirmPDU) Serialize() []byte {
	buf := make([]byte, 4)
	binary.LittleEndian.PutUint16(buf[0:2], w.Timestamp)
	buf[2] = w.ConfirmedBlock
	buf[3] = w.Padding
	return buf
}

// ClosePDU represents SNDC_CLOSE
type ClosePDU struct {
}

// VolumePDU represents SNDC_SETVOLUME (MS-RDPEA 2.2.3.5)
type VolumePDU struct {
	VolumeLeft  uint16
	VolumeRight uint16
}

// Deserialize decodes a volume PDU from wire format.
func (v *VolumePDU) Deserialize(data []byte) error {
	if len(data) < 4 {
		return fmt.Errorf("volume PDU too short: %d", len(data))
	}
	v.VolumeLeft = binary.LittleEndian.Uint16(data[0:2])
	v.VolumeRight = binary.LittleEndian.Uint16(data[2:4])
	return nil
}

// QualityModePDU represents SNDC_QUALITYMODE
type QualityModePDU struct {
	QualityMode uint16
}

// Serialize encodes the quality mode PDU to wire format.
func (q *QualityModePDU) Serialize() []byte {
	buf := make([]byte, 2)
	binary.LittleEndian.PutUint16(buf[0:2], q.QualityMode)
	return buf
}

// Quality mode constants
const (
	QualityModeDynamic = 0x0000
	QualityModeMedium  = 0x0001
	QualityModeHigh    = 0x0002
)
