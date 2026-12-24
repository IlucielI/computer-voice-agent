// Package ui defines the floating HUD and system tray interface (backed by Wails).
package ui

import (
	"sync"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// HUD displays agent status and brief spoken/text feedback without stealing focus.
type HUD interface {
	SetState(state constants.AgentState, message string)
}

// MutedSetter optionally updates the HUD's microphone mute indicator.
type MutedSetter interface {
	SetMuted(muted bool)
}

// HUDStateSnapshot represents an immutable snapshot of the floating HUD state.
type HUDStateSnapshot struct {
	State     constants.AgentState `json:"state"`
	Message   string               `json:"message"`
	Visible   bool                 `json:"visible"`
	Muted     bool                 `json:"muted"`
	UpdatedAt time.Time            `json:"updatedAt"`
}

// StateHUD tracks HUD state transitions, auto-fade visibility, and mute status safely across goroutines.
type StateHUD struct {
	mu       sync.RWMutex
	snapshot HUDStateSnapshot
	onChange func(HUDStateSnapshot)
}

// NewStateHUD initializes a StateHUD in StateIdle (hidden).
func NewStateHUD(onChange ...func(HUDStateSnapshot)) *StateHUD {
	var cb func(HUDStateSnapshot)
	if len(onChange) > 0 {
		cb = onChange[0]
	}
	return &StateHUD{
		snapshot: HUDStateSnapshot{
			State:     constants.StateIdle,
			Visible:   false,
			UpdatedAt: time.Now().UTC(),
		},
		onChange: cb,
	}
}

// SetState updates the active agent state and auto-computes HUD visibility (false on StateIdle).
func (h *StateHUD) SetState(state constants.AgentState, message string) {
	if state == "" {
		state = constants.StateIdle
	}

	h.mu.Lock()
	h.snapshot.State = state
	h.snapshot.Message = message
	h.snapshot.Visible = state != constants.StateIdle
	h.snapshot.UpdatedAt = time.Now().UTC()
	snap := h.snapshot
	cb := h.onChange
	h.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// SetMuted updates the microphone mute indicator without altering the active agent state.
func (h *StateHUD) SetMuted(muted bool) {
	h.mu.Lock()
	h.snapshot.Muted = muted
	h.snapshot.UpdatedAt = time.Now().UTC()
	snap := h.snapshot
	cb := h.onChange
	h.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

// Snapshot returns the current HUDStateSnapshot.
func (h *StateHUD) Snapshot() HUDStateSnapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.snapshot
}
