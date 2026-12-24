package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/IlucielI/computer-voice-agent/internal/config"
)

func TestLoad_MissingFileReturnsDefaults(t *testing.T) {
	cfg, err := config.Load(filepath.Join(t.TempDir(), "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.LLM.BaseURL != "https://api.openai.com/v1" {
		t.Errorf("expected default base_url, got %q", cfg.LLM.BaseURL)
	}
	if cfg.Audio.PanicHotkey != "Escape" {
		t.Errorf("expected default panic_hotkey Escape, got %q", cfg.Audio.PanicHotkey)
	}
}

func TestLoad_CustomYAML(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte("llm:\n  base_url: https://openrouter.ai/api/v1\n  model: anthropic/claude-sonnet-4\n")
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.LLM.BaseURL != "https://openrouter.ai/api/v1" {
		t.Errorf("expected custom base_url, got %q", cfg.LLM.BaseURL)
	}
	if cfg.Audio.TTSVoice != "alloy" {
		t.Errorf("expected fallback default tts_voice, got %q", cfg.Audio.TTSVoice)
	}
}
