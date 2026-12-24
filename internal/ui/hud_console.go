//go:build !wails

package ui

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// ConsoleHUD implements HUD for headless/CLI builds without Wails or webkit2gtk dependencies.
type ConsoleHUD struct {
	state *StateHUD
	mu    sync.Mutex
	out   io.Writer
}

// NewConsoleHUD creates a ConsoleHUD writing optional status lines to out (may be nil).
func NewConsoleHUD(out io.Writer) *ConsoleHUD {
	h := &ConsoleHUD{out: out}
	h.state = NewStateHUD(h.writeSnapshot)
	return h
}

// SetState updates the HUD state and auto-fade visibility.
func (h *ConsoleHUD) SetState(state constants.AgentState, message string) {
	h.state.SetState(state, message)
}

// SetMuted updates the microphone mute indicator.
func (h *ConsoleHUD) SetMuted(muted bool) {
	h.state.SetMuted(muted)
}

// Snapshot returns the current HUDStateSnapshot.
func (h *ConsoleHUD) Snapshot() HUDStateSnapshot {
	return h.state.Snapshot()
}

// Run blocks until ctx is canceled.
func (h *ConsoleHUD) Run(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

func (h *ConsoleHUD) writeSnapshot(snap HUDStateSnapshot) {
	if h.out == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if snap.Muted {
		_, _ = fmt.Fprintf(h.out, "[hud] state=%s visible=%t muted=true msg=%q\n", snap.State, snap.Visible, snap.Message)
		return
	}
	_, _ = fmt.Fprintf(h.out, "[hud] state=%s visible=%t msg=%q\n", snap.State, snap.Visible, snap.Message)
}
