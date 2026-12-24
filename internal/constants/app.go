// Package constants defines centralized application constants and enumerations.
package constants

const (
	AppName           = "computer-voice-agent"
	DefaultConfigFile = "config.yaml"
	DefaultEnvFile    = ".env"
	DefaultLockFile   = "agent.lock"
)

// Floating HUD layout, event, and tray defaults.
const (
	DefaultHUDWidth        = 420
	DefaultHUDHeight       = 64
	DefaultHUDBottomMargin = 36
	HUDEventState          = "hud:state"
	HUDStatusListening     = "Listening..."
	TrayPauseListening     = "Pause Listening"
	TrayResumeListening    = "Resume Listening"
	TrayOpenConfig         = "Open Config"
	TrayQuit               = "Quit"
)

// Centralized configuration defaults.
const (
	DefaultLLMBaseURL               = "http://localhost:20128/v1"
	DefaultLLMModel                 = "gpt-4o-mini"
	DefaultVisionModel              = "gpt-4o"
	DefaultLLMTimeoutSeconds        = 60
	DefaultWakeWord                 = "hey agent"
	DefaultPanicHotkey              = "Escape"
	DefaultMuteHotkey               = "Ctrl+Shift+M"
	DefaultSTTModel                 = "whisper-1"
	DefaultTTSModel                 = "gpt-4o-mini-tts"
	DefaultTTSVoice                 = "alloy"
	DefaultTTSFormat                = "wav"
	DefaultFollowUpSeconds          = 8
	DefaultMaxSteps                 = 15
	DefaultWorkdir                  = "~"
	DefaultShellTimeoutSeconds      = 30
	DefaultMemoryWindow             = 12
	DefaultUISettleTimeoutMS        = 300
	DefaultUISettlePollMS           = 50
	DefaultWaitActionMS             = 500
	DefaultCDPPort                  = 9222
	DefaultCDPHost                  = "127.0.0.1"
	CDPVersionPath                  = "/json/version"
	DefaultCDPProbeTimeoutMs        = 1500
	DefaultEmbeddingModel           = "cf/@cf/baai/bge-m3"
	DefaultEmbeddingDimension       = 1024
	DefaultMaxEmbeddingWorkers      = 4
	DefaultEmbeddingBatchSize       = 50
	DefaultMemoryDBPath             = "~/.local/share/computer-voice-agent/memory.db"
	DefaultMemoryTopK               = 5
	DefaultMemoryMaxDistance        = 0.45
	DefaultMemorySaveTimeoutSeconds = 15

	DefaultLogLevel      = "info"
	DefaultLogDir        = "~/.local/share/computer-voice-agent/logs"
	DefaultLogFile       = "agent.log"
	DefaultLogMaxBytes   = 10 * 1024 * 1024
	DefaultLogMaxBackups = 3
	DefaultLogTailLines  = 50

	LogLevelDebug = "debug"
	LogLevelInfo  = "info"
	LogLevelWarn  = "warn"
	LogLevelError = "error"
)

// RiskLevel classifies the safety risk of a planned agent action.
type RiskLevel string

const (
	RiskSafe            RiskLevel = "safe"
	RiskConfirmRequired RiskLevel = "confirm_required"
	RiskBlocked         RiskLevel = "blocked"
)

// Observability telemetry stage names.
const (
	StageVAD  = "vad"
	StageSTT  = "stt"
	StagePlan = "plan"
	StageAct  = "act"
	StageTTS  = "tts"
)

// Doctor check status values.
const (
	CheckStatusPass = "PASS"
	CheckStatusWarn = "WARN"
	CheckStatusFail = "FAIL"
)

// BargeInMode defines how voice interruption during TTS playback is triggered.
type BargeInMode string

const (
	BargeInSTTKeyword   BargeInMode = "stt_keyword"
	BargeInVADImmediate BargeInMode = "vad_immediate"
	BargeInHotkeyOnly   BargeInMode = "hotkey_only"
)

// SafetyMode defines how high-risk actions are gated before execution.
type SafetyMode string

const (
	SafetyModeFull          SafetyMode = "full"
	SafetyModeTieredConfirm SafetyMode = "tiered_confirm"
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

// BackgroundTaskStatus represents the lifecycle state of a non-blocking background task.
type BackgroundTaskStatus string

const (
	BackgroundStatusRunning   BackgroundTaskStatus = "running"
	BackgroundStatusCompleted BackgroundTaskStatus = "completed"
	BackgroundStatusFailed    BackgroundTaskStatus = "failed"
	BackgroundStatusCanceled  BackgroundTaskStatus = "canceled"
)

// ActionType defines supported desktop, browser, and shell action types.
type ActionType string

const (
	ActionClick         ActionType = "click"
	ActionTypeText      ActionType = "type"
	ActionHotkey        ActionType = "hotkey"
	ActionScroll        ActionType = "scroll"
	ActionShell         ActionType = "shell"
	ActionBrowserOpen   ActionType = "browser_open"
	ActionBrowserClick  ActionType = "browser_click"
	ActionBrowserType   ActionType = "browser_type"
	ActionObserveScreen ActionType = "observe_screen"
	ActionMCPTool       ActionType = "mcp_tool"
	ActionWait          ActionType = "wait"
	ActionRespond       ActionType = "respond"
	ActionDone          ActionType = "done"
)

// Audio capture, VAD, and earcon defaults.
const (
	AudioSampleRate          = 16000
	AudioChannels            = 1
	AudioBitsPerSample       = 16
	AudioFrameDurationMs     = 20
	AudioFrameBytes          = 640
	DefaultVADMode           = 3
	DefaultVADHangoverFrames = 15
	DefaultMaxSpeechBytes    = 256000 // 8s @ 16kHz mono S16LE
	DefaultMinSpeechRMS      = 1600.0
	DefaultEchoGuardMs       = 450
	DefaultTTSCacheDir       = "tts"
	DefaultSpeakerThreshold  = 0.60
	DefaultVoiceprintsFile   = "voiceprints.json"
)

// EarconKind identifies synthesized local feedback chimes.
type EarconKind string

const (
	EarconListening EarconKind = "listening"
	EarconAck       EarconKind = "ack"
	EarconError     EarconKind = "error"
)
