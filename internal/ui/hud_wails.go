//go:build wails

package ui

import (
	"context"
	goruntime "runtime"
	"sync"

	"github.com/getlantern/systray"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// WailsOptions configures callbacks for the Wails floating HUD and system tray.
type WailsOptions struct {
	OnToggleMute func()
	OnOpenConfig func()
	OnQuit       func()
}

// WailsHUD implements the frameless transparent always-on-top Wails v2 HUD and system tray.
type WailsHUD struct {
	state        *StateHUD
	opts         WailsOptions
	mu           sync.RWMutex
	appCtx       context.Context
	muteMenuItem *systray.MenuItem
}

// NewWailsHUD constructs a WailsHUD instance.
func NewWailsHUD(opts WailsOptions) *WailsHUD {
	h := &WailsHUD{opts: opts}
	h.state = NewStateHUD(h.emitSnapshot)
	return h
}

// SetState updates the HUD state and pushes the snapshot to the embedded frontend.
func (h *WailsHUD) SetState(state constants.AgentState, message string) {
	h.state.SetState(state, message)
}

// SetMuted updates the HUD mute state and system tray label.
func (h *WailsHUD) SetMuted(muted bool) {
	h.state.SetMuted(muted)

	h.mu.RLock()
	item := h.muteMenuItem
	h.mu.RUnlock()
	if item == nil {
		return
	}
	if muted {
		item.SetTitle(constants.TrayResumeListening)
		return
	}
	item.SetTitle(constants.TrayPauseListening)
}

// Snapshot returns the current HUDStateSnapshot (also bound to the Wails frontend).
func (h *WailsHUD) Snapshot() HUDStateSnapshot {
	return h.state.Snapshot()
}

// Run starts the Wails floating HUD window (and system tray on non-Linux) until ctx is canceled.
func (h *WailsHUD) Run(ctx context.Context) error {
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()

	done := make(chan struct{})
	defer close(done)

	useTray := goruntime.GOOS != "linux"
	if useTray {
		defer systray.Quit()
		go systray.Run(func() { h.onTrayReady(ctx) }, func() {})
	}

	go func() {
		select {
		case <-ctx.Done():
			h.mu.RLock()
			appCtx := h.appCtx
			h.mu.RUnlock()
			if appCtx != nil {
				runtime.Quit(appCtx)
			}
			if useTray {
				systray.Quit()
			}
		case <-done:
		}
	}()

	return wails.Run(&options.App{
		Title:         constants.AppName,
		Width:         constants.DefaultHUDWidth,
		Height:        constants.DefaultHUDHeight,
		Frameless:     true,
		AlwaysOnTop:   true,
		DisableResize: true,
		AssetServer: &assetserver.Options{
			Assets: Assets,
		},
		BackgroundColour: &options.RGBA{R: 0, G: 0, B: 0, A: 0},
		Linux: &linux.Options{
			WindowIsTranslucent: true,
		},
		Bind: []interface{}{
			h,
		},
		OnStartup: func(appCtx context.Context) {
			h.mu.Lock()
			h.appCtx = appCtx
			h.mu.Unlock()
			if ctx.Err() != nil {
				runtime.Quit(appCtx)
				return
			}
			h.positionBottomCenter(appCtx)
			h.emitSnapshot(h.Snapshot())
		},
	})
}

func (h *WailsHUD) positionBottomCenter(appCtx context.Context) {
	screens, err := runtime.ScreenGetAll(appCtx)
	if err != nil || len(screens) == 0 {
		return
	}
	target := screens[0]
	for _, sc := range screens {
		if sc.IsCurrent || sc.IsPrimary {
			target = sc
			break
		}
	}
	x := (target.Size.Width - constants.DefaultHUDWidth) / 2
	y := target.Size.Height - constants.DefaultHUDHeight - constants.DefaultHUDBottomMargin
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	runtime.WindowSetPosition(appCtx, x, y)
}

func (h *WailsHUD) emitSnapshot(snap HUDStateSnapshot) {
	h.mu.RLock()
	appCtx := h.appCtx
	h.mu.RUnlock()
	if appCtx != nil {
		runtime.EventsEmit(appCtx, constants.HUDEventState, snap)
	}
}

func (h *WailsHUD) onTrayReady(ctx context.Context) {
	systray.SetTitle(constants.AppName)
	systray.SetTooltip(constants.AppName)

	muteItem := systray.AddMenuItem(constants.TrayPauseListening, "Toggle microphone mute")
	openCfgItem := systray.AddMenuItem(constants.TrayOpenConfig, "Open configuration file")
	systray.AddSeparator()
	quitItem := systray.AddMenuItem(constants.TrayQuit, "Exit computer-voice-agent")

	h.mu.Lock()
	h.muteMenuItem = muteItem
	h.mu.Unlock()

	for {
		select {
		case <-ctx.Done():
			return
		case <-muteItem.ClickedCh:
			if h.opts.OnToggleMute != nil {
				h.opts.OnToggleMute()
			}
		case <-openCfgItem.ClickedCh:
			if h.opts.OnOpenConfig != nil {
				h.opts.OnOpenConfig()
			}
		case <-quitItem.ClickedCh:
			if h.opts.OnQuit != nil {
				h.opts.OnQuit()
			}
			systray.Quit()
			return
		}
	}
}
