package rdp

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"slices"
	"sync"

	"github.com/orkuhh/gordp/protocol/audio"
	"github.com/orkuhh/gordp/protocol/mcs"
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

// AudioCallback is called when audio data is available to send to the client.
// The data slice is only valid for the duration of the callback; callers that
// retain it must copy it.
type AudioCallback func(data []byte, format *audio.AudioFormat, timestamp uint16)

// AudioHandler manages RDPSND protocol for audio output
type AudioHandler struct {
	mu                 sync.RWMutex
	procMu             sync.Mutex // serializes HandleChannelData so defragmenter/waveBuf stay safe without holding mu during callbacks or sends
	client             *Client
	callback           AudioCallback
	enabled            bool
	preferPCM          bool // If true, strictly enforce PCM-only within ValidRDPAudioFormat bounds
	serverFormats      []audio.AudioFormat
	clientFormats      []audio.AudioFormat // formats we sent back to server (FormatNo indexes this)
	selectedFormat     int
	volumeLeft         uint16
	volumeRight        uint16
	defragmenter       audio.ChannelDefragmenter
	pendingWaveInfo    audio.WaveInfoPDU
	pendingWaveInit    [4]byte
	hasPendingWaveInfo bool
	waveBuf            []byte
	volBuf             []byte // reused under procMu during HandleChannelData delivery (capped at 64 KiB)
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
	h.mu.Lock()
	h.callback = cb
	h.mu.Unlock()
}

// SetPreferPCM sets whether to prefer PCM (best quality) over compressed formats (best bandwidth)
func (h *AudioHandler) SetPreferPCM(prefer bool) {
	h.mu.Lock()
	h.preferPCM = prefer
	h.mu.Unlock()
}

// Enable enables audio redirection
func (h *AudioHandler) Enable() {
	h.mu.Lock()
	h.enabled = true
	h.mu.Unlock()
}

// Disable disables audio redirection
func (h *AudioHandler) Disable() {
	h.mu.Lock()
	h.enabled = false
	h.mu.Unlock()
}

// IsEnabled returns whether audio is enabled
func (h *AudioHandler) IsEnabled() bool {
	h.mu.RLock()
	enabled := h.enabled
	h.mu.RUnlock()
	return enabled
}

// SelectedFormat returns a copy of the currently negotiated audio format,
// or nil if no format is selected.
func (h *AudioHandler) SelectedFormat() *audio.AudioFormat {
	h.mu.RLock()
	defer h.mu.RUnlock()
	// Prefer clientFormats (correct for FormatNo lookup after format exchange)
	if h.selectedFormat >= 0 && h.selectedFormat < len(h.clientFormats) {
		f := h.clientFormats[h.selectedFormat]
		f.ExtraData = slices.Clone(f.ExtraData)
		return &f
	}
	// Fall back to serverFormats (before format exchange completes)
	if h.selectedFormat >= 0 && h.selectedFormat < len(h.serverFormats) {
		f := h.serverFormats[h.selectedFormat]
		f.ExtraData = slices.Clone(f.ExtraData)
		return &f
	}
	return nil
}

// GetSelectedFormat returns a copy of the currently negotiated audio format,
// or nil if no format is selected.
//
// Deprecated: Use SelectedFormat instead.
func (h *AudioHandler) GetSelectedFormat() *audio.AudioFormat {
	return h.SelectedFormat()
}

// HandleChannelData processes RDPSND channel data
func (h *AudioHandler) HandleChannelData(data []byte) error {
	h.procMu.Lock()
	defer h.procMu.Unlock()

	if !h.IsEnabled() {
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
	h.mu.Lock()
	hasWave := h.hasPendingWaveInfo
	var (
		w    audio.WaveInfoPDU
		init [4]byte
	)
	if hasWave {
		w = h.pendingWaveInfo
		init = h.pendingWaveInit
		h.hasPendingWaveInfo = false
	}
	h.mu.Unlock()
	if hasWave {
		if len(completeData) < 4 {
			return nil
		}
		need := len(init) + len(completeData) - 4
		if cap(h.waveBuf) < need {
			h.waveBuf = make([]byte, need)
		}
		pcm := h.waveBuf[:need]
		n := copy(pcm, init[:])
		copy(pcm[n:], completeData[4:])
		h.deliverWithBuf(pcm, w.FormatNo, w.Timestamp, true)
		if cap(h.waveBuf) > 64<<10 {
			h.waveBuf = nil
		} else {
			h.waveBuf = h.waveBuf[:0]
		}
		return h.sendWaveConfirm(w.Timestamp, w.BlockNo)
	}

	// Parse RDPSND PDU header directly from slice (msgType:1, reserved:1, bodySize:2)
	if len(completeData) < 4 {
		return nil
	}
	msgType := completeData[0]
	body := completeData[4:]
	if h.client.debugEnabled() {
		h.client.logDebug("Audio debug: server sent message 0x%02x, %d bytes: % x", msgType, len(body), body[:min(len(body), 24)])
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
		h.client.logInfo("Audio: Server closed audio channel")
		return nil
	default:
		h.client.logDebug("Audio: Unknown RDPSND message type: 0x%02X", msgType)
	}

	return nil
}

// handleServerFormats processes SNDC_FORMATS from server
func (h *AudioHandler) handleServerFormats(body []byte) error {
	var serverFormats audio.ServerAudioFormats
	if err := serverFormats.Deserialize(body); err != nil {
		return err
	}

	h.client.logInfo("Audio: Server offers %d formats (version %d)", serverFormats.NumFormats, serverFormats.Version)

	h.mu.Lock()
	h.serverFormats = serverFormats.Formats
	preferPCM := h.preferPCM
	h.mu.Unlock()

	// Find formats we support
	pcmIndex := -1
	pcmPreferredIndex := -1 // 16-bit stereo 44100 Hz
	aacIndex := -1
	mp3Index := -1

	for i, format := range serverFormats.Formats {
		h.client.logDebug("Audio:   Format %d: %s", i, format.String())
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
	if preferPCM {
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
		h.client.logWarn("Audio: No supported formats offered by server (need PCM/AAC/MP3); audio disabled")
		h.mu.Lock()
		h.selectedFormat = -1
		h.serverFormats = nil
		h.enabled = false
		h.mu.Unlock()
		return nil
	}

	// Log negotiated format for debugging
	h.client.logInfo("Audio: Negotiated format: %s", serverFormats.Formats[selectedIndex].String())

	h.mu.Lock()
	h.selectedFormat = selectedIndex
	h.mu.Unlock()
	h.client.logInfo("Audio: Selected format %d: %s", selectedIndex, serverFormats.Formats[selectedIndex].String())

	// Send client response with supported formats
	return h.sendClientFormats(serverFormats.Formats, serverFormats.Version, preferPCM)
}

// sendClientFormats sends SNDC_FORMATS response to server
func (h *AudioHandler) sendClientFormats(formats []audio.AudioFormat, version uint16, preferPCM bool) error {

	// Echo back the formats we take: with PCM preferred, PCM alone, which
	// a client plays without a decoder, 16-bit stereo 44.1 kHz first; else
	// PCM, AAC and MP3.
	var supportedFormats []audio.AudioFormat
	for _, format := range formats {
		pcm := format.FormatTag == audio.WAVE_FORMAT_PCM &&
			ValidRDPAudioFormat(int(format.SamplesPerSec), int(format.Channels), int(format.BitsPerSample))
		if pcm || (!preferPCM && (format.FormatTag == audio.WAVE_FORMAT_AAC ||
			format.FormatTag == audio.WAVE_FORMAT_MPEGLAYER3)) {
			supportedFormats = append(supportedFormats, format)
		}
	}
	if preferPCM {
		rank := func(f audio.AudioFormat) int {
			if f.BitsPerSample == 16 && f.Channels == 2 && f.SamplesPerSec == 44100 {
				return 0
			}
			return 1
		}
		slices.SortStableFunc(supportedFormats, func(a, b audio.AudioFormat) int {
			return cmp.Compare(rank(a), rank(b))
		})
	}

	// If no supported formats, disable audio
	if len(supportedFormats) == 0 {
		h.client.logWarn("Audio: No supported formats to send (need PCM/AAC/MP3); audio disabled")
		h.Disable()
		return nil
	}

	// Store the client format list — Wave PDU FormatNo indexes into this list
	h.mu.Lock()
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
	h.mu.Unlock()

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
	channelID, ok := h.rdpsndChannelID()
	if !ok {
		h.client.logWarn("Audio: rdpsnd channel not found")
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

	h.client.logDebug("Audio: Training packet timestamp=%d size=%d", training.Timestamp, training.PackSize)

	// Send confirmation
	confirm := audio.TrainingConfirmPDU{
		Timestamp: training.Timestamp,
		PackSize:  training.PackSize,
	}

	pdu := audio.BuildChannelPDU(audio.SND_TRAINING, confirm.Serialize())

	channelID, ok := h.rdpsndChannelID()
	if !ok {
		return nil
	}

	return h.sendOn(channelID, pdu)
}

// handleWave processes SNDC_WAVE from server (first part of audio)
func (h *AudioHandler) handleWave(body []byte) error {
	if len(body) < 12 {
		return fmt.Errorf("wave info too short")
	}
	_ = body[11]

	// The audio comes in the Wave PDU next, which confirms it.
	h.mu.Lock()
	h.pendingWaveInfo.Timestamp = binary.LittleEndian.Uint16(body[0:2])
	h.pendingWaveInfo.FormatNo = binary.LittleEndian.Uint16(body[2:4])
	h.pendingWaveInfo.BlockNo = body[4]
	copy(h.pendingWaveInfo.Padding[:], body[5:8])
	copy(h.pendingWaveInit[:], body[8:12])
	h.pendingWaveInfo.InitialData = h.pendingWaveInit[:]
	h.hasPendingWaveInfo = true
	h.mu.Unlock()
	return nil
}

// handleSetVolume processes SNDC_SETVOLUME from server (MS-RDPEA 2.2.3.5).
func (h *AudioHandler) handleSetVolume(body []byte) error {
	var vol audio.VolumePDU
	if err := vol.Deserialize(body); err != nil {
		return err
	}
	h.mu.Lock()
	h.volumeLeft = vol.VolumeLeft
	h.volumeRight = vol.VolumeRight
	h.mu.Unlock()
	return nil
}

// Volume returns the current left/right channel gain (0x0000 muted .. 0xFFFF unity).
func (h *AudioHandler) Volume() (left, right uint16) {
	h.mu.RLock()
	left, right = h.volumeLeft, h.volumeRight
	h.mu.RUnlock()
	return left, right
}

// ApplyPCMVolumeInto applies RDPSND per-channel linear gain (vol packs left
// gain in the low 16 bits and right gain in the high 16 bits; 0x0000 muted ..
// 0xFFFF unity) to 8-bit unsigned or 16-bit signed little-endian PCM bytes,
// reusing dst when scaling is needed and cap(dst) >= len(data). When no
// scaling is needed or bitsPerSample is unsupported, data is returned as-is.
func ApplyPCMVolumeInto(dst, data []byte, bitsPerSample, channels uint16, vol uint32) []byte {
	if len(data) == 0 || (bitsPerSample != 8 && bitsPerSample != 16) {
		return data
	}
	volumeLeft := uint16(vol)        // #nosec G115 -- low 16 bits
	volumeRight := uint16(vol >> 16) // #nosec G115 -- high 16 bits
	if channels <= 1 {
		if volumeLeft == 0xFFFF {
			return data
		}
	} else if volumeLeft == 0xFFFF && volumeRight == 0xFFFF {
		return data
	}

	if cap(dst) >= len(data) {
		dst = dst[:len(data)]
	} else {
		dst = make([]byte, len(data))
	}
	copy(dst, data)
	stereo := channels >= 2
	switch bitsPerSample {
	case 16:
		n := len(dst) &^ 1
		if stereo {
			for idx := 0; idx < n; idx += 2 {
				vgain := volumeLeft
				if (idx & 2) != 0 {
					vgain = volumeRight
				}
				if vgain == 0xFFFF {
					continue
				}
				var scaled int16
				if vgain != 0 {
					s := int32(int16(binary.LittleEndian.Uint16(dst[idx:]))) // #nosec G115
					mask := s >> 31
					absS := uint32((s ^ mask) - mask)     // #nosec G115 -- abs in [0, 32768]
					p := absS * uint32(vgain)             // #nosec G115
					q := int32((p + 1 + (p >> 16)) >> 16) // #nosec G115 -- exact floor(p / 0xFFFF)
					scaled = int16((q ^ mask) - mask)     // #nosec G115 -- truncates toward zero
				}
				binary.LittleEndian.PutUint16(dst[idx:], uint16(scaled)) // #nosec G115
			}
		} else if volumeLeft == 0 {
			clear(dst[:n])
		} else {
			gain := uint32(volumeLeft)
			for idx := 0; idx < n; idx += 2 {
				s := int32(int16(binary.LittleEndian.Uint16(dst[idx:]))) // #nosec G115
				mask := s >> 31
				absS := uint32((s ^ mask) - mask)                        // #nosec G115
				p := absS * gain                                         // #nosec G115
				q := int32((p + 1 + (p >> 16)) >> 16)                    // #nosec G115
				scaled := int16((q ^ mask) - mask)                       // #nosec G115
				binary.LittleEndian.PutUint16(dst[idx:], uint16(scaled)) // #nosec G115
			}
		}
	case 8:
		for idx, sample := range dst {
			vgain := volumeLeft
			if stereo && (idx&1) == 1 {
				vgain = volumeRight
			}
			if vgain == 0xFFFF {
				continue
			}
			if vgain == 0 {
				dst[idx] = 128
				continue
			}
			centered := int32(sample) - 128
			mask := centered >> 31
			absC := uint32((centered ^ mask) - mask) // #nosec G115 -- abs in [0, 128]
			p := absC * uint32(vgain)                // #nosec G115
			q := int32((p + 1 + (p >> 16)) >> 16)    // #nosec G115
			dst[idx] = byte((q ^ mask) - mask + 128) // #nosec G115 -- always in [0, 255]
		}
	}
	return dst
}

// ApplyPCMVolume applies RDPSND per-channel linear gain (0x0000 muted .. 0xFFFF unity)
// to 8-bit unsigned or 16-bit signed little-endian PCM bytes.
func ApplyPCMVolume(data []byte, channels, bitsPerSample int, volumeLeft, volumeRight uint16) []byte {
	if bitsPerSample != 8 && bitsPerSample != 16 {
		return data
	}
	if channels < 0 {
		channels = 0
	} else if channels > 2 {
		channels = 2
	}
	vol := uint32(volumeLeft) | uint32(volumeRight)<<16
	return ApplyPCMVolumeInto(nil, data, uint16(bitsPerSample), uint16(channels), vol) // #nosec G115 -- bitsPerSample is 8 or 16; channels clamped to [0, 2]
}

// deliver gives the callback audio in the client's format formatNo.
func (h *AudioHandler) deliver(data []byte, formatNo, timestamp uint16) {
	h.deliverWithBuf(data, formatNo, timestamp, false)
}

func (h *AudioHandler) deliverWithBuf(data []byte, formatNo, timestamp uint16, useVolBuf bool) {
	if len(data) == 0 {
		return
	}
	h.mu.RLock()
	cb := h.callback
	if cb == nil {
		h.mu.RUnlock()
		return
	}
	var (
		format audio.AudioFormat
		found  bool
	)
	// FormatNo indexes the client's format list (our SNDC_FORMATS), or
	// the server's before the client sent one.
	if int(formatNo) < len(h.clientFormats) {
		format = h.clientFormats[formatNo]
		found = true
	} else if len(h.clientFormats) == 0 && int(formatNo) < len(h.serverFormats) {
		format = h.serverFormats[formatNo]
		found = true
	}
	preferPCM := h.preferPCM
	volLeft, volRight := h.volumeLeft, h.volumeRight
	h.mu.RUnlock()

	if !found {
		return
	}
	if preferPCM && (format.FormatTag != audio.WAVE_FORMAT_PCM ||
		!ValidRDPAudioFormat(int(format.SamplesPerSec), int(format.Channels), int(format.BitsPerSample))) {
		return
	}
	out := data
	if format.FormatTag == audio.WAVE_FORMAT_PCM {
		vol := uint32(volLeft) | uint32(volRight)<<16
		var dst []byte
		if useVolBuf {
			dst = h.volBuf[:0]
		}
		out = ApplyPCMVolumeInto(dst, data, format.BitsPerSample, format.Channels, vol)
		if useVolBuf && cap(out) > 0 && cap(out) <= 64<<10 && (len(data) == 0 || &out[0] != &data[0]) {
			h.volBuf = out[:0]
		}
	}
	cb(out, &format, timestamp)
}

// handleWave2 processes SNDC_WAVE2 from server (simplified wave PDU)
func (h *AudioHandler) handleWave2(body []byte) error {
	if len(body) < 12 {
		return fmt.Errorf("wave2 PDU too short")
	}
	timestamp := binary.LittleEndian.Uint16(body[0:2])
	formatNo := binary.LittleEndian.Uint16(body[2:4])
	blockNo := body[4]
	// AudioCallback documents that data is only valid for the duration of the callback.
	h.deliverWithBuf(body[12:], formatNo, timestamp, true)

	// Send wave confirm
	return h.sendWaveConfirm(timestamp, blockNo)
}

func (h *AudioHandler) rdpsndChannelID() (uint16, bool) {
	if h.client == nil {
		return 0, false
	}
	if id := h.client.rdpsndCh.Load(); id != 0 {
		return uint16(id), true // #nosec G115 -- MCS channel IDs are uint16
	}
	h.client.mu.RLock()
	id, ok := h.client.channelIDMap[audio.ChannelRDPSND]
	h.client.mu.RUnlock()
	if ok && id != 0 {
		h.client.rdpsndCh.Store(uint32(id))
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
	if mp, ok := h.client.mcsLayer.(*mcs.Protocol); ok && !h.client.debugEnabled() {
		// RDPSND header (4) + WaveConfirm body (4) = 8 bytes
		var prefix [10]byte
		prefix[0] = audio.SND_WAVE_CONFIRM
		prefix[1] = 0
		binary.LittleEndian.PutUint16(prefix[2:4], 4)
		binary.LittleEndian.PutUint16(prefix[4:6], timestamp)
		prefix[6] = blockNo
		prefix[7] = 0
		h.client.mu.RLock()
		userID := h.client.userID
		h.client.mu.RUnlock()
		return mp.SendSVCChunk(userID, channelID, 8, audio.ChannelFlagFirst|audio.ChannelFlagLast, prefix, 8, nil)
	}
	return h.sendWaveConfirmFallback(channelID, timestamp, blockNo)
}

//go:noinline
func (h *AudioHandler) sendWaveConfirmFallback(channelID, timestamp uint16, blockNo uint8) error {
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
	c.mu.Lock()
	defer c.mu.Unlock()
	found := false
	for _, ch := range c.channels {
		if ch == audio.ChannelRDPSND {
			found = true
			break
		}
	}
	if !found {
		c.channels = append(c.channels, audio.ChannelRDPSND)
	}
	if c.audioHandler == nil {
		c.audioHandler = NewAudioHandler(c)
	}
	c.audioHandler.Enable()
}

// AudioHandler returns the audio handler, or nil if audio is not enabled.
func (c *Client) AudioHandler() *AudioHandler {
	c.mu.RLock()
	h := c.audioHandler
	c.mu.RUnlock()
	return h
}

// GetAudioHandler returns the audio handler.
//
// Deprecated: Use AudioHandler instead.
func (c *Client) GetAudioHandler() *AudioHandler {
	return c.AudioHandler()
}

// sendOn sends an rdpsnd PDU, wrapped for the channel, on its channel.
func (h *AudioHandler) sendOn(channelID uint16, pdu []byte) error {
	if h.client.debugEnabled() && len(pdu) >= 12 {
		h.client.logDebug("Audio debug: client sends message 0x%02x: % x", pdu[8], pdu[8:min(len(pdu), 40)])
	}
	return h.client.sendChannelData(channelID, pdu)
}
