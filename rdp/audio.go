package rdp

import (
	"encoding/binary"
	"fmt"
	"sort"

	"github.com/orkuhh/gordp/logging"
	"github.com/orkuhh/gordp/protocol/audio"
)

const (
	MinRDPAudioSampleRate = 8000
	MaxAudioSampleRate    = 192000
)

// ValidPlayFormat validates PCM format parameters for playback buffers.
func ValidPlayFormat(sampleRate, channels, bitsPerSample int) bool {
	return sampleRate >= 1 && sampleRate <= MaxAudioSampleRate &&
		(channels == 1 || channels == 2) &&
		(bitsPerSample == 8 || bitsPerSample == 16)
}

// ValidRDPAudioFormat validates PCM format parameters offered or delivered over RDPSND.
func ValidRDPAudioFormat(sampleRate, channels, bitsPerSample int) bool {
	return sampleRate >= MinRDPAudioSampleRate && sampleRate <= MaxAudioSampleRate &&
		(channels == 1 || channels == 2) &&
		(bitsPerSample == 8 || bitsPerSample == 16)
}

// AudioCallback is called when audio data is available to send to the client
type AudioCallback func(data []byte, format *audio.AudioFormat, timestamp uint16)

// AudioHandler manages RDPSND protocol for audio output
type AudioHandler struct {
	client          *Client
	callback        AudioCallback
	enabled         bool
	preferPCM       bool // If true, strictly enforce PCM-only within ValidRDPAudioFormat bounds
	serverFormats   []audio.AudioFormat
	clientFormats   []audio.AudioFormat // formats we sent back to server (FormatNo indexes this)
	selectedFormat  int
	volumeLeft      uint16
	volumeRight     uint16
	defragmenter    audio.ChannelDefragmenter
	pendingWaveInfo *audio.WaveInfoPDU
	waveBuf         []byte
}

// NewAudioHandler creates a new audio handler
func NewAudioHandler(client *Client) *AudioHandler {
	return &AudioHandler{
		client:         client,
		selectedFormat: -1,
		volumeLeft:     0xFFFF,
		volumeRight:    0xFFFF,
	}
}

// SetCallback sets the function to call when audio data is available
func (h *AudioHandler) SetCallback(cb AudioCallback) {
	h.callback = cb
}

// SetPreferPCM sets whether to prefer PCM (best quality) over compressed formats (best bandwidth)
func (h *AudioHandler) SetPreferPCM(prefer bool) {
	h.preferPCM = prefer
}

// Enable enables audio redirection
func (h *AudioHandler) Enable() {
	h.enabled = true
}

// Disable disables audio redirection
func (h *AudioHandler) Disable() {
	h.enabled = false
}

// IsEnabled returns whether audio is enabled
func (h *AudioHandler) IsEnabled() bool {
	return h.enabled
}

// GetSelectedFormat returns the currently negotiated audio format
func (h *AudioHandler) GetSelectedFormat() *audio.AudioFormat {
	// Prefer clientFormats (correct for FormatNo lookup after format exchange)
	if h.selectedFormat >= 0 && h.selectedFormat < len(h.clientFormats) {
		return &h.clientFormats[h.selectedFormat]
	}
	// Fall back to serverFormats (before format exchange completes)
	if h.selectedFormat >= 0 && h.selectedFormat < len(h.serverFormats) {
		return &h.serverFormats[h.selectedFormat]
	}
	return nil
}

// HandleChannelData processes RDPSND channel data
func (h *AudioHandler) HandleChannelData(data []byte) error {
	if !h.enabled {
		return nil
	}
	if len(data) < 8 {
		return fmt.Errorf("channel data too short: %d bytes", len(data))
	}

	chunk := audio.ChannelChunk{
		Header: audio.ChannelPDUHeader{
			Length: binary.LittleEndian.Uint32(data[0:4]),
			Flags:  binary.LittleEndian.Uint32(data[4:8]),
		},
		Data: data[8:],
	}

	// Handle fragmentation
	completeData, complete := h.defragmenter.Process(&chunk)
	if !complete {
		return nil // Wait for more fragments
	}

	// The Wave PDU after a WaveInfo PDU has no header: its first four
	// bytes are padding, whose place the WaveInfo's four bytes of audio
	// take (MS-RDPSND 2.2.3.4).
	if w := h.pendingWaveInfo; w != nil {
		h.pendingWaveInfo = nil
		if len(completeData) < 4 {
			return nil
		}
		need := len(w.InitialData) + len(completeData) - 4
		if cap(h.waveBuf) < need {
			h.waveBuf = make([]byte, need)
		}
		pcm := h.waveBuf[:need]
		n := copy(pcm, w.InitialData)
		copy(pcm[n:], completeData[4:])
		h.deliver(pcm, w.FormatNo, w.Timestamp)
		return h.sendWaveConfirm(w.Timestamp, w.BlockNo)
	}

	// Parse RDPSND PDU header directly from slice (msgType:1, reserved:1, bodySize:2)
	if len(completeData) < 4 {
		return nil
	}
	msgType := completeData[0]
	body := completeData[4:]
	if debugPDUs {
		logging.Info("Audio debug: server sent message 0x%02x, %d bytes: % x", msgType, len(body), body[:min(len(body), 24)])
	}

	switch msgType {
	case audio.SND_FORMATS:
		return h.handleServerFormats(body)
	case audio.SND_TRAINING:
		return h.handleTraining(body)
	case audio.SND_SET_VOLUME:
		return h.handleSetVolume(body)
	case audio.SND_WAVE:
		return h.handleWave(body)
	case audio.SND_WAVE2:
		return h.handleWave2(body)
	case audio.SND_CLOSE:
		logging.Info("Audio: Server closed audio channel")
		return nil
	default:
		logging.Debug("Audio: Unknown RDPSND message type: 0x%02X", msgType)
	}

	return nil
}

// handleServerFormats processes SNDC_FORMATS from server
func (h *AudioHandler) handleServerFormats(body []byte) error {
	var serverFormats audio.ServerAudioFormats
	if err := serverFormats.Deserialize(body); err != nil {
		return err
	}

	logging.Info("Audio: Server offers %d formats (version %d)", serverFormats.NumFormats, serverFormats.Version)

	h.serverFormats = serverFormats.Formats

	// Find formats we support
	pcmIndex := -1
	pcmPreferredIndex := -1 // 16-bit stereo 44100 Hz
	aacIndex := -1
	mp3Index := -1

	for i, format := range serverFormats.Formats {
		logging.Debug("Audio:   Format %d: %s", i, format.String())
		if format.FormatTag == audio.WAVE_FORMAT_PCM &&
			ValidRDPAudioFormat(int(format.SamplesPerSec), int(format.Channels), int(format.BitsPerSample)) {
			if pcmIndex == -1 {
				pcmIndex = i
			}
			if format.BitsPerSample == 16 && format.Channels == 2 && format.SamplesPerSec == 44100 {
				pcmPreferredIndex = i
			}
		}
		if format.FormatTag == audio.WAVE_FORMAT_AAC {
			if aacIndex == -1 {
				aacIndex = i
			}
		}
		if format.FormatTag == audio.WAVE_FORMAT_MPEGLAYER3 {
			if mp3Index == -1 {
				mp3Index = i
			}
		}
	}

	// Select format based on preference
	selectedIndex := -1
	if h.preferPCM {
		// Strict PCM-only mode: never fall back to compressed formats.
		if pcmPreferredIndex != -1 {
			selectedIndex = pcmPreferredIndex
		} else if pcmIndex != -1 {
			selectedIndex = pcmIndex
		}
	} else {
		// Bandwidth mode: AAC -> MP3 -> PCM
		if aacIndex != -1 {
			selectedIndex = aacIndex
		} else if mp3Index != -1 {
			selectedIndex = mp3Index
		} else if pcmPreferredIndex != -1 {
			selectedIndex = pcmPreferredIndex
		} else if pcmIndex != -1 {
			selectedIndex = pcmIndex
		}
	}

	if selectedIndex == -1 {
		logging.Warn("Audio: No supported formats offered by server (need PCM/AAC/MP3); audio disabled")
		h.selectedFormat = -1
		h.serverFormats = nil
		h.Disable()
		return nil
	}

	// Log negotiated format for debugging
	logging.Info("Audio: Negotiated format: %s", serverFormats.Formats[selectedIndex].String())

	h.selectedFormat = selectedIndex
	logging.Info("Audio: Selected format %d: %s", selectedIndex, h.serverFormats[selectedIndex].String())

	// Send client response with supported formats
	return h.sendClientFormats(serverFormats.Formats, serverFormats.Version)
}

// sendClientFormats sends SNDC_FORMATS response to server
func (h *AudioHandler) sendClientFormats(formats []audio.AudioFormat, version uint16) error {
	// Echo back the formats we take: with PCM preferred, PCM alone, which
	// a client plays without a decoder, 16-bit stereo 44.1 kHz first; else
	// PCM, AAC and MP3.
	var supportedFormats []audio.AudioFormat
	for _, format := range formats {
		pcm := format.FormatTag == audio.WAVE_FORMAT_PCM &&
			ValidRDPAudioFormat(int(format.SamplesPerSec), int(format.Channels), int(format.BitsPerSample))
		if pcm || (!h.preferPCM && (format.FormatTag == audio.WAVE_FORMAT_AAC ||
			format.FormatTag == audio.WAVE_FORMAT_MPEGLAYER3)) {
			supportedFormats = append(supportedFormats, format)
		}
	}
	if h.preferPCM {
		sort.SliceStable(supportedFormats, func(i, j int) bool {
			cd := func(f audio.AudioFormat) bool {
				return f.BitsPerSample == 16 && f.Channels == 2 && f.SamplesPerSec == 44100
			}
			return cd(supportedFormats[i]) && !cd(supportedFormats[j])
		})
	}

	// If no supported formats, disable audio
	if len(supportedFormats) == 0 {
		logging.Warn("Audio: No supported formats to send (need PCM/AAC/MP3); audio disabled")
		h.Disable()
		return nil
	}

	// Store the client format list — Wave PDU FormatNo indexes into this list
	h.clientFormats = supportedFormats

	// Find selected format in the client list
	if h.selectedFormat >= 0 && h.selectedFormat < len(h.serverFormats) {
		selectedServerFmt := h.serverFormats[h.selectedFormat]
		for i, f := range h.clientFormats {
			if f.FormatTag == selectedServerFmt.FormatTag &&
				f.Channels == selectedServerFmt.Channels &&
				f.SamplesPerSec == selectedServerFmt.SamplesPerSec &&
				f.BitsPerSample == selectedServerFmt.BitsPerSample {
				h.selectedFormat = i
				break
			}
		}
	}

	clientFormats := audio.ClientAudioFormats{
		Flags:              audio.TSSNDCAPS_ALIVE | audio.TSSNDCAPS_VOLUME,
		Volume:             0xFFFFFFFF,
		Pitch:              0x00010000,
		DGramPort:          0,
		NumFormats:         uint16(len(supportedFormats)), // #nosec G115
		LastBlockConfirmed: 0,
		Version:            version,
		Pad:                0,
		Formats:            supportedFormats,
	}

	body := clientFormats.Serialize()
	pdu := audio.BuildChannelPDU(audio.SND_FORMATS, body)

	// Send on rdpsnd channel
	channelID, ok := h.client.channelIDMap[audio.ChannelRDPSND]
	if !ok {
		logging.Warn("Audio: rdpsnd channel not found")
		return nil
	}

	if err := h.sendOn(channelID, pdu); err != nil {
		return err
	}
	// From version 6 the client says the quality it wants next (MS-RDPEA
	// 2.2.2.3), as FreeRDP does; Windows sends no audio until it has.
	if version >= 6 {
		const highQuality = 0x0002
		quality := []byte{byte(highQuality), byte(highQuality >> 8), 0, 0}
		return h.sendOn(channelID, audio.BuildChannelPDU(audio.SND_QUALITYMODE, quality))
	}
	return nil
}

// handleTraining processes SNDC_TRAINING from server
func (h *AudioHandler) handleTraining(body []byte) error {
	var training audio.TrainingPDU
	if err := training.Deserialize(body); err != nil {
		return err
	}

	logging.Debug("Audio: Training packet timestamp=%d size=%d", training.Timestamp, training.PackSize)

	// Send confirmation
	confirm := audio.TrainingConfirmPDU{
		Timestamp: training.Timestamp,
		PackSize:  training.PackSize,
	}

	pdu := audio.BuildChannelPDU(audio.SND_TRAINING, confirm.Serialize())

	channelID, ok := h.client.channelIDMap[audio.ChannelRDPSND]
	if !ok {
		return nil
	}

	return h.sendOn(channelID, pdu)
}

// handleWave processes SNDC_WAVE from server (first part of audio)
func (h *AudioHandler) handleWave(body []byte) error {
	var waveInfo audio.WaveInfoPDU
	if err := waveInfo.Deserialize(body); err != nil {
		return err
	}

	// The audio comes in the Wave PDU next, which confirms it.
	h.pendingWaveInfo = &waveInfo
	return nil
}

// handleSetVolume processes SNDC_SETVOLUME from server (MS-RDPEA 2.2.3.5).
func (h *AudioHandler) handleSetVolume(body []byte) error {
	var vol audio.VolumePDU
	if err := vol.Deserialize(body); err != nil {
		return err
	}
	h.volumeLeft = vol.VolumeLeft
	h.volumeRight = vol.VolumeRight
	return nil
}

// Volume returns the current left/right channel gain (0x0000 muted .. 0xFFFF unity).
func (h *AudioHandler) Volume() (left, right uint16) {
	return h.volumeLeft, h.volumeRight
}

// ApplyPCMVolume applies RDPSND per-channel linear gain (0x0000 muted .. 0xFFFF unity)
// to 8-bit unsigned or 16-bit signed little-endian PCM bytes.
func ApplyPCMVolume(data []byte, channels, bitsPerSample int, volumeLeft, volumeRight uint16) []byte {
	if len(data) == 0 {
		return data
	}
	if channels <= 1 {
		if volumeLeft == 0xFFFF {
			return data
		}
	} else if volumeLeft == 0xFFFF && volumeRight == 0xFFFF {
		return data
	}

	out := make([]byte, len(data))
	copy(out, data)
	stereo := channels >= 2
	switch bitsPerSample {
	case 16:
		for idx := 0; idx+1 < len(out); idx += 2 {
			sampleIdx := idx / 2
			vol := volumeLeft
			if stereo && (sampleIdx&1) == 1 {
				vol = volumeRight
			}
			if vol == 0xFFFF {
				continue
			}
			s := int16(binary.LittleEndian.Uint16(out[idx:])) // #nosec G115
			var scaled int16
			if vol != 0 {
				v := (int64(s) * int64(vol)) / 0xFFFF
				if v < -32768 {
					v = -32768
				} else if v > 32767 {
					v = 32767
				}
				scaled = int16(v)
			}
			binary.LittleEndian.PutUint16(out[idx:], uint16(scaled)) // #nosec G115
		}
	case 8:
		for idx, sample := range out {
			vol := volumeLeft
			if stereo && (idx&1) == 1 {
				vol = volumeRight
			}
			if vol == 0xFFFF {
				continue
			}
			if vol == 0 {
				out[idx] = 128
				continue
			}
			centered := int64(sample) - 128
			v := (centered*int64(vol))/0xFFFF + 128
			if v < 0 {
				v = 0
			} else if v > 255 {
				v = 255
			}
			out[idx] = byte(v)
		}
	}
	return out
}

// deliver gives the callback audio in the client's format formatNo.
func (h *AudioHandler) deliver(data []byte, formatNo, timestamp uint16) {
	if h.callback == nil || len(data) == 0 {
		return
	}
	var format *audio.AudioFormat
	// FormatNo indexes the client's format list (our SNDC_FORMATS), or
	// the server's before the client sent one.
	if int(formatNo) < len(h.clientFormats) {
		format = &h.clientFormats[formatNo]
	} else if len(h.clientFormats) == 0 && int(formatNo) < len(h.serverFormats) {
		format = &h.serverFormats[formatNo]
	}
	if format == nil {
		return
	}
	if h.preferPCM && (format.FormatTag != audio.WAVE_FORMAT_PCM ||
		!ValidRDPAudioFormat(int(format.SamplesPerSec), int(format.Channels), int(format.BitsPerSample))) {
		return
	}
	out := ApplyPCMVolume(data, int(format.Channels), int(format.BitsPerSample), h.volumeLeft, h.volumeRight)
	h.callback(out, format, timestamp)
}

// handleWave2 processes SNDC_WAVE2 from server (simplified wave PDU)
func (h *AudioHandler) handleWave2(body []byte) error {
	var wave2 audio.Wave2PDU
	if err := wave2.Deserialize(body); err != nil {
		return err
	}

	h.deliver(wave2.Data, wave2.FormatNo, wave2.Timestamp)

	// Send wave confirm
	return h.sendWaveConfirm(wave2.Timestamp, wave2.BlockNo)
}

func (h *AudioHandler) rdpsndChannelID() (uint16, bool) {
	if id := h.client.rdpsndCh; id != 0 {
		return id, true
	}
	h.client.mu.RLock()
	id, ok := h.client.channelIDMap[audio.ChannelRDPSND]
	h.client.mu.RUnlock()
	if ok && id != 0 {
		h.client.rdpsndCh = id
		return id, true
	}
	return 0, false
}

// sendWaveConfirm sends SNDC_WAVECONFIRM to server
func (h *AudioHandler) sendWaveConfirm(timestamp uint16, blockNo uint8) error {
	channelID, ok := h.rdpsndChannelID()
	if !ok {
		return nil
	}
	// Static VC header (8) + RDPSND header (4) + WaveConfirm body (4) = 16 bytes
	var pdu [16]byte
	le := binary.LittleEndian
	le.PutUint32(pdu[0:4], 8)
	le.PutUint32(pdu[4:8], audio.ChannelFlagFirst|audio.ChannelFlagLast)
	pdu[8] = audio.SND_WAVE_CONFIRM
	pdu[9] = 0
	le.PutUint16(pdu[10:12], 4)
	le.PutUint16(pdu[12:14], timestamp)
	pdu[14] = blockNo
	pdu[15] = 0
	return h.sendOn(channelID, pdu[:])
}

// EnableAudio registers the rdpsnd channel for audio redirection
func (c *Client) EnableAudio() {
	if c.channels == nil {
		c.channels = []string{}
	}
	// Check if already added
	for _, ch := range c.channels {
		if ch == audio.ChannelRDPSND {
			return
		}
	}
	c.channels = append(c.channels, audio.ChannelRDPSND)
	// Create audio handler
	c.audioHandler = NewAudioHandler(c)
	c.audioHandler.Enable()
}

// GetAudioHandler returns the audio handler
func (c *Client) GetAudioHandler() *AudioHandler {
	return c.audioHandler
}

// sendOn sends an rdpsnd PDU, wrapped for the channel, on its channel.
func (h *AudioHandler) sendOn(channelID uint16, pdu []byte) error {
	if debugPDUs && len(pdu) >= 12 {
		logging.Info("Audio debug: client sends message 0x%02x: % x", pdu[8], pdu[8:min(len(pdu), 40)])
	}
	return h.client.sendChannelData(channelID, pdu)
}
