//go:build wails

package app

import (
	"os/exec"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/ui"
)

func newDefaultHUD(_ config.Config, onToggleMute, onQuit func()) ui.HUD {
	return ui.NewWailsHUD(ui.WailsOptions{
		OnToggleMute: onToggleMute,
		OnOpenConfig: func() {
			if cfgPath, err := config.DefaultPath(); err == nil {
				_ = exec.Command("xdg-open", cfgPath).Start() // #nosec G204 -- opens user config path
			}
		},
		OnQuit: onQuit,
	})
}
