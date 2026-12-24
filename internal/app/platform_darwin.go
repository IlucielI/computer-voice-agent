//go:build darwin

package app

import (
	"github.com/IlucielI/computer-voice-agent/internal/input"
	"github.com/IlucielI/computer-voice-agent/internal/screen"
)

func newOSScreenAndInput() (screen.Capturer, screen.AccessibilityReader, input.Controller, input.PanicListener) {
	return screen.NewDarwinCapturer(),
		screen.NewDarwinAccessibilityReader(),
		input.NewDarwinController(),
		input.NewDarwinPanicListener()
}
