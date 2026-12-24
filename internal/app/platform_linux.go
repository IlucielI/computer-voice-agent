//go:build linux

package app

import (
	"io"

	"github.com/IlucielI/computer-voice-agent/internal/audio"
	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/input"
	"github.com/IlucielI/computer-voice-agent/internal/screen"
)

func newPlatformIO(cfg config.Config, onToggleMute, onQuit func()) (*PlatformIO, error) {
	ctrl, err := input.NewX11Controller()
	if err != nil {
		return nil, err
	}

	vad, err := audio.NewWebRTCVAD(constants.AudioSampleRate, constants.DefaultVADMode)
	if err != nil {
		_ = ctrl.Close()
		return nil, err
	}

	return &PlatformIO{
		Screen:        screen.NewX11Capturer(),
		Accessibility: screen.NewATSPIReader(),
		Input:         ctrl,
		PanicListener: input.NewX11PanicListener(),
		Recorder:      audio.NewMalgoRecorder(),
		Player:        audio.NewMalgoPlayer(),
		VAD:           vad,
		HUD:           newDefaultHUD(cfg, onToggleMute, onQuit),
		Closers:       []io.Closer{vad, ctrl},
	}, nil
}
