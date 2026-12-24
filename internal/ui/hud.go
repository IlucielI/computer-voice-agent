// Package ui defines the floating HUD and system tray interface (backed by Wails).
package ui

import "github.com/IlucielI/computer-voice-agent/internal/constants"

// HUD displays agent status and brief spoken/text feedback without stealing focus.
type HUD interface {
	SetState(state constants.AgentState, message string)
}
