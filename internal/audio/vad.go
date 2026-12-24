package audio

import (
	"fmt"
	"sync"

	"github.com/baabaaox/go-webrtcvad"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// WebRTCVAD wraps CGo WebRTC VAD for local speech activity detection.
type WebRTCVAD struct {
	mu         sync.Mutex
	inst       webrtcvad.VadInst
	sampleRate int
	mode       int
}

// NewWebRTCVAD initializes a WebRTC VAD instance at the given sample rate and aggressiveness mode (0-3).
func NewWebRTCVAD(sampleRate, mode int) (*WebRTCVAD, error) {
	if sampleRate <= 0 {
		sampleRate = constants.AudioSampleRate
	}
	if mode < 0 || mode > 3 {
		mode = constants.DefaultVADMode
	}

	inst := webrtcvad.Create()
	if inst == nil {
		return nil, fmt.Errorf("create webrtcvad instance failed")
	}
	if err := webrtcvad.Init(inst); err != nil {
		webrtcvad.Free(inst)
		return nil, fmt.Errorf("init webrtcvad: %w", err)
	}
	if err := webrtcvad.SetMode(inst, mode); err != nil {
		webrtcvad.Free(inst)
		return nil, fmt.Errorf("set webrtcvad mode %d: %w", mode, err)
	}

	return &WebRTCVAD{
		inst:       inst,
		sampleRate: sampleRate,
		mode:       mode,
	}, nil
}

// IsSpeech reports whether the 16-bit mono PCM frame (10ms, 20ms, or 30ms) contains speech.
func (v *WebRTCVAD) IsSpeech(pcmFrame []byte) bool {
	if len(pcmFrame) < 2 || len(pcmFrame)%2 != 0 {
		return false
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if v.inst == nil {
		return false
	}

	frameSamples := len(pcmFrame) / 2
	if !webrtcvad.ValidRateAndFrameLength(v.sampleRate, frameSamples) {
		return false
	}

	active, err := webrtcvad.Process(v.inst, v.sampleRate, pcmFrame, frameSamples)
	if err != nil {
		return false
	}
	return active
}

// Close releases the underlying CGo WebRTC VAD resources.
func (v *WebRTCVAD) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.inst != nil {
		webrtcvad.Free(v.inst)
		v.inst = nil
	}
	return nil
}
