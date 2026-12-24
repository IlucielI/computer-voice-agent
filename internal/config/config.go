// Package config loads and validates local configuration for computer-voice-agent.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

const (
	envLLMBaseURL              = "LLM_BASE_URL"
	envLLMAPIKey               = "LLM_API_KEY"
	envLLMModel                = "LLM_MODEL"
	envLLMFallbackModels       = "LLM_FALLBACK_MODELS"
	envLLMVisionModel          = "LLM_VISION_MODEL"
	envLLMVisionFallbackModels = "LLM_VISION_FALLBACK_MODELS"
	envLLMEmbeddingModel       = "LLM_EMBEDDING_MODEL"
	envLLMEmbeddingDim         = "LLM_EMBEDDING_DIMENSION"
	envAudioSTTModel           = "AUDIO_STT_MODEL"
	envAudioSTTLanguage        = "AUDIO_STT_LANGUAGE"
	envAudioTTSModel           = "AUDIO_TTS_MODEL"
	envAudioTTSVoice           = "AUDIO_TTS_VOICE"
	envAudioTTSFormat          = "AUDIO_TTS_FORMAT"
	envObservabilityLogLevel   = "OBS_LOG_LEVEL"
	envObservabilityLogDir     = "OBS_LOG_DIR"
	envMemoryEnabled           = "MEMORY_ENABLED"
	envMemoryDBPath            = "MEMORY_DB_PATH"
	envMemoryTopK              = "MEMORY_TOP_K"
	envMemoryMaxDistance       = "MEMORY_MAX_DISTANCE"
)

// ProviderConfig holds OpenAI-compatible endpoint settings.
type ProviderConfig struct {
	BaseURL              string   `yaml:"base_url"`
	APIKey               string   `yaml:"api_key"`
	Model                string   `yaml:"model"`
	FallbackModels       []string `yaml:"fallback_models"`
	VisionModel          string   `yaml:"vision_model"`
	VisionFallbackModels []string `yaml:"vision_fallback_models"`
	TimeoutSeconds       int      `yaml:"timeout_seconds"`
	EmbeddingModel       string   `yaml:"embedding_model"`
	EmbeddingDimension   int      `yaml:"embedding_dimension"`
	MaxEmbeddingWorkers  int      `yaml:"max_embedding_workers"`
}

// AudioConfig holds local VAD, STT, and TTS settings.
type AudioConfig struct {
	WakeWord            string                    `yaml:"wake_word"`
	WakeWordAliases     []string                  `yaml:"wake_word_aliases"`
	STTLanguage         string                    `yaml:"stt_language"`
	AckPhrases          []string                  `yaml:"ack_phrases"`
	PanicHotkey         string                    `yaml:"panic_hotkey"`
	MuteHotkey          string                    `yaml:"mute_hotkey"`
	STTModel            string                    `yaml:"stt_model"`
	TTSModel            string                    `yaml:"tts_model"`
	TTSVoice            string                    `yaml:"tts_voice"`
	TTSFormat           string                    `yaml:"tts_format"`
	BargeInMode         constants.BargeInMode     `yaml:"barge_in_mode"`
	FollowUpSeconds     int                       `yaml:"follow_up_seconds"`
	SpeakerVerification SpeakerVerificationConfig `yaml:"speaker_verification"`
}

// SpeakerVerificationConfig holds local voiceprint verification settings.
type SpeakerVerificationConfig struct {
	Enabled         bool    `yaml:"enabled"`
	Threshold       float64 `yaml:"threshold"`
	VoiceprintsPath string  `yaml:"voiceprints_path"`
}

// AgentConfig holds ReAct orchestrator and shell execution settings.
type AgentConfig struct {
	MaxSteps            int                  `yaml:"max_steps"`
	SafetyMode          constants.SafetyMode `yaml:"safety_mode"`
	DefaultWorkdir      string               `yaml:"default_workdir"`
	ShellTimeoutSeconds int                  `yaml:"shell_timeout_seconds"`
	MemoryWindow        int                  `yaml:"memory_window"`
	Persona             string               `yaml:"persona"`
}

// BrowserConfig holds Chrome DevTools Protocol driver settings.
type BrowserConfig struct {
	CDPPort  int  `yaml:"cdp_port"`
	Headless bool `yaml:"headless"`
}

// ObservabilityConfig holds structured logging and telemetry settings.
type ObservabilityConfig struct {
	LogLevel string `yaml:"log_level"`
	LogDir   string `yaml:"log_dir"`
}

// MemoryConfig holds local SQLite vector and episodic memory settings.
type MemoryConfig struct {
	Enabled     bool    `yaml:"enabled"`
	DBPath      string  `yaml:"db_path"`
	TopK        int     `yaml:"top_k"`
	MaxDistance float64 `yaml:"max_distance"`
}

// SchedulerConfig holds proactive timer and cron job scheduler settings.
type SchedulerConfig struct {
	Enabled bool   `yaml:"enabled"`
	DBPath  string `yaml:"db_path"`
}

// MCPServerConfig configures an external MCP server connection.
type MCPServerConfig struct {
	Name    string            `yaml:"name"`
	Command string            `yaml:"command"`
	Args    []string          `yaml:"args"`
	Env     map[string]string `yaml:"env"`
	URL     string            `yaml:"url"`
	Enabled bool              `yaml:"enabled"`
}

// Config is the root local configuration loaded from ~/.config/computer-voice-agent/config.yaml.
type Config struct {
	LLM           ProviderConfig      `yaml:"llm"`
	Audio         AudioConfig         `yaml:"audio"`
	Agent         AgentConfig         `yaml:"agent"`
	Browser       BrowserConfig       `yaml:"browser"`
	Observability ObservabilityConfig `yaml:"observability"`
	Memory        MemoryConfig        `yaml:"memory"`
	Scheduler     SchedulerConfig     `yaml:"scheduler"`
	MCPServers    []MCPServerConfig   `yaml:"mcp_servers"`
}

// Default returns sensible baseline defaults for local execution.
func Default() Config {
	return Config{
		LLM: ProviderConfig{
			BaseURL:             constants.DefaultLLMBaseURL,
			Model:               constants.DefaultLLMModel,
			VisionModel:         constants.DefaultVisionModel,
			TimeoutSeconds:      constants.DefaultLLMTimeoutSeconds,
			EmbeddingModel:      constants.DefaultEmbeddingModel,
			EmbeddingDimension:  constants.DefaultEmbeddingDimension,
			MaxEmbeddingWorkers: constants.DefaultMaxEmbeddingWorkers,
		},
		Audio: AudioConfig{
			WakeWord:        constants.DefaultWakeWord,
			PanicHotkey:     constants.DefaultPanicHotkey,
			MuteHotkey:      constants.DefaultMuteHotkey,
			STTModel:        constants.DefaultSTTModel,
			TTSModel:        constants.DefaultTTSModel,
			TTSVoice:        constants.DefaultTTSVoice,
			TTSFormat:       constants.DefaultTTSFormat,
			BargeInMode:     constants.BargeInSTTKeyword,
			FollowUpSeconds: constants.DefaultFollowUpSeconds,
			SpeakerVerification: SpeakerVerificationConfig{
				Enabled:         false,
				Threshold:       constants.DefaultSpeakerThreshold,
				VoiceprintsPath: "~/.config/" + constants.AppName + "/" + constants.DefaultVoiceprintsFile,
			},
		},
		Agent: AgentConfig{
			MaxSteps:            constants.DefaultMaxSteps,
			SafetyMode:          constants.SafetyModeFull,
			DefaultWorkdir:      constants.DefaultWorkdir,
			ShellTimeoutSeconds: constants.DefaultShellTimeoutSeconds,
			MemoryWindow:        constants.DefaultMemoryWindow,
			Persona:             constants.DefaultPersona,
		},
		Browser: BrowserConfig{
			CDPPort:  constants.DefaultCDPPort,
			Headless: false,
		},
		Observability: ObservabilityConfig{
			LogLevel: constants.DefaultLogLevel,
			LogDir:   constants.DefaultLogDir,
		},
		Memory: MemoryConfig{
			Enabled:     false,
			DBPath:      constants.DefaultMemoryDBPath,
			TopK:        constants.DefaultMemoryTopK,
			MaxDistance: constants.DefaultMemoryMaxDistance,
		},
		Scheduler: SchedulerConfig{
			Enabled: false,
			DBPath:  constants.DefaultSchedulerDBPath,
		},
	}
}

// DefaultPath returns ~/.config/computer-voice-agent/config.yaml.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(dir, constants.AppName, constants.DefaultConfigFile), nil
}

// LoadDotEnv parses a KEY=VALUE file and sets environment variables that are not already defined.
func LoadDotEnv(path string) error {
	data, err := os.ReadFile(path) // #nosec G304 -- path is an explicit .env config file location
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "export ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "export "))
		}
		key, val, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		val = stripQuotes(strings.TrimSpace(val))
		if err := os.Setenv(key, val); err != nil {
			return fmt.Errorf("set env %s: %w", key, err)
		}
	}
	return nil
}

// Load reads YAML config from path, loads optional .env files, applies environment overrides,
// and fills any remaining zero-value fields with defaults (priority: env > yaml > default).
func Load(path string) (Config, error) {
	cfg := Default()
	if err := loadDotEnvIfPresent(constants.DefaultEnvFile); err != nil {
		return cfg, err
	}
	if dirEnv := filepath.Join(filepath.Dir(path), constants.DefaultEnvFile); dirEnv != constants.DefaultEnvFile {
		if err := loadDotEnvIfPresent(dirEnv); err != nil {
			return cfg, err
		}
	}
	if err := readYAMLConfig(path, &cfg); err != nil {
		return cfg, err
	}
	applyEnvOverrides(&cfg)
	applyDefaults(&cfg)
	return cfg, nil
}

func loadDotEnvIfPresent(path string) error {
	err := LoadDotEnv(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func readYAMLConfig(path string, cfg *Config) error {
	data, err := os.ReadFile(path) // #nosec G304 -- path is the user's explicit config file location
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read config %s: %w", path, err)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return fmt.Errorf("parse config %s: %w", path, err)
	}
	return nil
}

func stripQuotes(val string) string {
	if len(val) < 2 {
		return val
	}
	first, last := val[0], val[len(val)-1]
	if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
		return val[1 : len(val)-1]
	}
	return val
}

func parseCSVEnv(envKey string) []string {
	raw := strings.TrimSpace(os.Getenv(envKey))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if item := strings.TrimSpace(part); item != "" {
			result = append(result, item)
		}
	}
	return result
}

func applyEnvOverrides(cfg *Config) {
	stringOverrides := []struct {
		envKey string
		target *string
	}{
		{envLLMBaseURL, &cfg.LLM.BaseURL},
		{envLLMAPIKey, &cfg.LLM.APIKey},
		{envLLMModel, &cfg.LLM.Model},
		{envLLMVisionModel, &cfg.LLM.VisionModel},
		{envLLMEmbeddingModel, &cfg.LLM.EmbeddingModel},
		{envAudioSTTModel, &cfg.Audio.STTModel},
		{envAudioSTTLanguage, &cfg.Audio.STTLanguage},
		{envAudioTTSModel, &cfg.Audio.TTSModel},
		{envAudioTTSVoice, &cfg.Audio.TTSVoice},
		{envAudioTTSFormat, &cfg.Audio.TTSFormat},
		{envObservabilityLogLevel, &cfg.Observability.LogLevel},
		{envObservabilityLogDir, &cfg.Observability.LogDir},
		{envMemoryDBPath, &cfg.Memory.DBPath},
	}
	for _, item := range stringOverrides {
		if val := strings.TrimSpace(os.Getenv(item.envKey)); val != "" {
			*item.target = val
		}
	}

	csvOverrides := []struct {
		envKey string
		target *[]string
	}{
		{envLLMFallbackModels, &cfg.LLM.FallbackModels},
		{envLLMVisionFallbackModels, &cfg.LLM.VisionFallbackModels},
	}
	for _, item := range csvOverrides {
		if items := parseCSVEnv(item.envKey); len(items) > 0 {
			*item.target = items
		}
	}

	if raw := strings.TrimSpace(os.Getenv(envLLMEmbeddingDim)); raw != "" {
		if dim, err := strconv.Atoi(raw); err == nil && dim > 0 {
			cfg.LLM.EmbeddingDimension = dim
		}
	}
	if raw := strings.TrimSpace(os.Getenv(envMemoryEnabled)); raw != "" {
		if enabled, err := strconv.ParseBool(raw); err == nil {
			cfg.Memory.Enabled = enabled
		}
	}
	if raw := strings.TrimSpace(os.Getenv(envMemoryTopK)); raw != "" {
		if topK, err := strconv.Atoi(raw); err == nil && topK > 0 {
			cfg.Memory.TopK = topK
		}
	}
	if raw := strings.TrimSpace(os.Getenv(envMemoryMaxDistance)); raw != "" {
		if dist, err := strconv.ParseFloat(raw, 64); err == nil && dist > 0 {
			cfg.Memory.MaxDistance = dist
		}
	}
}

func applyDefaults(cfg *Config) {
	def := Default()
	applyLLMDefaults(&cfg.LLM, def.LLM)
	applyAudioDefaults(&cfg.Audio, def.Audio)
	applyAgentDefaults(&cfg.Agent, def.Agent)
	applyMemoryDefaults(&cfg.Memory, def.Memory)
	applySchedulerDefaults(&cfg.Scheduler, def.Scheduler)
	if cfg.Browser.CDPPort <= 0 {
		cfg.Browser.CDPPort = def.Browser.CDPPort
	}
	applyObservabilityDefaults(&cfg.Observability, def.Observability)
}

func applyMemoryDefaults(mem *MemoryConfig, def MemoryConfig) {
	if mem.DBPath == "" {
		mem.DBPath = def.DBPath
	}
	if mem.TopK <= 0 {
		mem.TopK = def.TopK
	}
	if mem.MaxDistance <= 0 {
		mem.MaxDistance = def.MaxDistance
	}
}

func applyLLMDefaults(llm *ProviderConfig, def ProviderConfig) {
	if llm.BaseURL == "" {
		llm.BaseURL = def.BaseURL
	}
	if llm.Model == "" {
		llm.Model = def.Model
	}
	if llm.VisionModel == "" {
		llm.VisionModel = def.VisionModel
	}
	if llm.TimeoutSeconds <= 0 {
		llm.TimeoutSeconds = def.TimeoutSeconds
	}
	if llm.EmbeddingModel == "" {
		llm.EmbeddingModel = def.EmbeddingModel
	}
	if llm.EmbeddingDimension <= 0 {
		llm.EmbeddingDimension = def.EmbeddingDimension
	}
	if llm.MaxEmbeddingWorkers <= 0 {
		llm.MaxEmbeddingWorkers = def.MaxEmbeddingWorkers
	}
}

func applyAudioDefaults(audio *AudioConfig, def AudioConfig) {
	if audio.WakeWord == "" {
		audio.WakeWord = def.WakeWord
	}
	if audio.PanicHotkey == "" {
		audio.PanicHotkey = def.PanicHotkey
	}
	if audio.MuteHotkey == "" {
		audio.MuteHotkey = def.MuteHotkey
	}
	if audio.STTModel == "" {
		audio.STTModel = def.STTModel
	}
	if audio.TTSModel == "" {
		audio.TTSModel = def.TTSModel
	}
	if audio.TTSVoice == "" {
		audio.TTSVoice = def.TTSVoice
	}
	if audio.TTSFormat == "" {
		audio.TTSFormat = def.TTSFormat
	}
	if audio.BargeInMode == "" {
		audio.BargeInMode = def.BargeInMode
	}
	if audio.FollowUpSeconds <= 0 {
		audio.FollowUpSeconds = def.FollowUpSeconds
	}
	if audio.SpeakerVerification.Threshold <= 0 {
		audio.SpeakerVerification.Threshold = def.SpeakerVerification.Threshold
	}
	if audio.SpeakerVerification.VoiceprintsPath == "" {
		audio.SpeakerVerification.VoiceprintsPath = def.SpeakerVerification.VoiceprintsPath
	}
}

func applyAgentDefaults(agent *AgentConfig, def AgentConfig) {
	if agent.MaxSteps <= 0 {
		agent.MaxSteps = def.MaxSteps
	}
	if agent.SafetyMode == "" {
		agent.SafetyMode = def.SafetyMode
	}
	if agent.DefaultWorkdir == "" {
		agent.DefaultWorkdir = def.DefaultWorkdir
	}
	if agent.ShellTimeoutSeconds <= 0 {
		agent.ShellTimeoutSeconds = def.ShellTimeoutSeconds
	}
	if agent.MemoryWindow <= 0 {
		agent.MemoryWindow = def.MemoryWindow
	}
	if agent.Persona == "" {
		agent.Persona = def.Persona
	}
}

func applySchedulerDefaults(sched *SchedulerConfig, def SchedulerConfig) {
	if sched.DBPath == "" {
		sched.DBPath = def.DBPath
	}
}

func applyObservabilityDefaults(obs *ObservabilityConfig, def ObservabilityConfig) {
	if obs.LogLevel == "" {
		obs.LogLevel = def.LogLevel
	}
	if obs.LogDir == "" {
		obs.LogDir = def.LogDir
	}
}
