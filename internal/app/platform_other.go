//go:build !linux

package app

import (
	"io"

	"github.com/IlucielI/computer-voice-agent/internal/audio"
	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

func newPlatformIO(cfg config.Config, onToggleMute, onQuit func()) (*PlatformIO, error) {
	vad, err := audio.NewWebRTCVAD(constants.AudioSampleRate, constants.DefaultVADMode)
	if err != nil {
		return nil, err
	}

	scr, a11y, ctrl, panicListener := newOSScreenAndInput()
	return &PlatformIO{
		Screen:        scr,
		Accessibility: a11y,
		Input:         ctrl,
		PanicListener: panicListener,
		Recorder:      audio.NewMalgoRecorder(),
		Player:        audio.NewMalgoPlayer(),
		VAD:           vad,
		HUD:           newDefaultHUD(cfg, onToggleMute, onQuit),
		Closers:       []io.Closer{vad},
	}, nil
}
