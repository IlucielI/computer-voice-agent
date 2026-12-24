//go:build windows

package app

import (
	"github.com/IlucielI/computer-voice-agent/internal/input"
	"github.com/IlucielI/computer-voice-agent/internal/screen"
)

func newOSScreenAndInput() (screen.Capturer, screen.AccessibilityReader, input.Controller, input.PanicListener) {
	return screen.NewWindowsCapturer(),
		screen.NewWindowsAccessibilityReader(),
		input.NewWindowsController(),
		input.NewWindowsPanicListener()
}
