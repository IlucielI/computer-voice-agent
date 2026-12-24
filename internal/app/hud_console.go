//go:build !wails

package app

import (
	"os"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/ui"
)

func newDefaultHUD(_ config.Config, _, _ func()) ui.HUD {
	return ui.NewConsoleHUD(os.Stdout)
}
