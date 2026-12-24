// Package config loads and validates local configuration for computer-voice-agent.
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// ProviderConfig holds OpenAI-compatible endpoint settings.
type ProviderConfig struct {
	BaseURL string `yaml:"base_url"`
	APIKey  string `yaml:"api_key"`
	Model   string `yaml:"model"`
}

// AudioConfig holds local VAD, STT, and TTS settings.
type AudioConfig struct {
	WakeWord    string `yaml:"wake_word"`
	PanicHotkey string `yaml:"panic_hotkey"`
	TTSVoice    string `yaml:"tts_voice"`
	STTModel    string `yaml:"stt_model"`
	TTSModel    string `yaml:"tts_model"`
}

// Config is the root local configuration loaded from ~/.config/computer-voice-agent/config.yaml.
type Config struct {
	LLM   ProviderConfig `yaml:"llm"`
	Audio AudioConfig    `yaml:"audio"`
}

// Default returns sensible baseline defaults for local execution.
func Default() Config {
	return Config{
		LLM: ProviderConfig{
			BaseURL: "https://api.openai.com/v1",
			Model:   "gpt-4o",
		},
		Audio: AudioConfig{
			WakeWord:    "hey agent",
			PanicHotkey: "Escape",
			TTSVoice:    "alloy",
			STTModel:    "whisper-1",
			TTSModel:    "gpt-4o-mini-tts",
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

// Load reads YAML config from path, falling back to defaults when the file does not exist.
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path) // #nosec G304 -- path is the user's explicit config file location
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	applyDefaults(&cfg)
	return cfg, nil
}

func applyDefaults(cfg *Config) {
	def := Default()
	if cfg.LLM.BaseURL == "" {
		cfg.LLM.BaseURL = def.LLM.BaseURL
	}
	if cfg.LLM.Model == "" {
		cfg.LLM.Model = def.LLM.Model
	}
	if cfg.Audio.PanicHotkey == "" {
		cfg.Audio.PanicHotkey = def.Audio.PanicHotkey
	}
	if cfg.Audio.TTSVoice == "" {
		cfg.Audio.TTSVoice = def.Audio.TTSVoice
	}
	if cfg.Audio.STTModel == "" {
		cfg.Audio.STTModel = def.Audio.STTModel
	}
	if cfg.Audio.TTSModel == "" {
		cfg.Audio.TTSModel = def.Audio.TTSModel
	}
}
