// Package constants defines centralized application constants and enumerations.
package constants

const (
	AppName           = "computer-voice-agent"
	DefaultConfigFile = "config.yaml"
)

// AgentState represents the current lifecycle state shown on the floating HUD.
type AgentState string

const (
	StateIdle      AgentState = "idle"
	StateListening AgentState = "listening"
	StateThinking  AgentState = "thinking"
	StateActing    AgentState = "acting"
	StateSpeaking  AgentState = "speaking"
)

// ActionType defines supported desktop, browser, and shell action types.
type ActionType string

const (
	ActionClick        ActionType = "click"
	ActionTypeText     ActionType = "type"
	ActionHotkey       ActionType = "hotkey"
	ActionScroll       ActionType = "scroll"
	ActionShell        ActionType = "shell"
	ActionBrowserOpen  ActionType = "browser_open"
	ActionBrowserClick ActionType = "browser_click"
	ActionBrowserType  ActionType = "browser_type"
	ActionWait         ActionType = "wait"
	ActionRespond      ActionType = "respond"
)
