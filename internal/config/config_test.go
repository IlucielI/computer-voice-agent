package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

func clearTestEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatalf("unset %s: %v", k, err)
		}
	}
}

func TestLoad_MissingFileReturnsDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	cfg, err := config.Load(filepath.Join(dir, "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.LLM.BaseURL != constants.DefaultLLMBaseURL {
		t.Errorf("expected default base_url %q, got %q", constants.DefaultLLMBaseURL, cfg.LLM.BaseURL)
	}
	if cfg.LLM.Model != constants.DefaultLLMModel {
		t.Errorf("expected default model %q, got %q", constants.DefaultLLMModel, cfg.LLM.Model)
	}
	if cfg.LLM.VisionModel != constants.DefaultVisionModel {
		t.Errorf("expected default vision_model %q, got %q", constants.DefaultVisionModel, cfg.LLM.VisionModel)
	}
	if cfg.LLM.TimeoutSeconds != constants.DefaultLLMTimeoutSeconds {
		t.Errorf("expected default timeout_seconds %d, got %d", constants.DefaultLLMTimeoutSeconds, cfg.LLM.TimeoutSeconds)
	}
	if cfg.LLM.EmbeddingModel != constants.DefaultEmbeddingModel {
		t.Errorf("expected default embedding_model %q, got %q", constants.DefaultEmbeddingModel, cfg.LLM.EmbeddingModel)
	}
	if cfg.LLM.EmbeddingDimension != constants.DefaultEmbeddingDimension {
		t.Errorf("expected default embedding_dimension %d, got %d", constants.DefaultEmbeddingDimension, cfg.LLM.EmbeddingDimension)
	}
	if cfg.LLM.MaxEmbeddingWorkers != constants.DefaultMaxEmbeddingWorkers {
		t.Errorf("expected default max_embedding_workers %d, got %d", constants.DefaultMaxEmbeddingWorkers, cfg.LLM.MaxEmbeddingWorkers)
	}
	if cfg.Audio.PanicHotkey != constants.DefaultPanicHotkey {
		t.Errorf("expected default panic_hotkey %q, got %q", constants.DefaultPanicHotkey, cfg.Audio.PanicHotkey)
	}
	if cfg.Audio.MuteHotkey != constants.DefaultMuteHotkey {
		t.Errorf("expected default mute_hotkey %q, got %q", constants.DefaultMuteHotkey, cfg.Audio.MuteHotkey)
	}
	if cfg.Audio.TTSFormat != constants.DefaultTTSFormat {
		t.Errorf("expected default tts_format %q, got %q", constants.DefaultTTSFormat, cfg.Audio.TTSFormat)
	}
	if cfg.Audio.BargeInMode != constants.BargeInSTTKeyword {
		t.Errorf("expected default barge_in_mode %q, got %q", constants.BargeInSTTKeyword, cfg.Audio.BargeInMode)
	}
	if cfg.Audio.FollowUpSeconds != constants.DefaultFollowUpSeconds {
		t.Errorf("expected default follow_up_seconds %d, got %d", constants.DefaultFollowUpSeconds, cfg.Audio.FollowUpSeconds)
	}
	if cfg.Agent.MaxSteps != constants.DefaultMaxSteps {
		t.Errorf("expected default max_steps %d, got %d", constants.DefaultMaxSteps, cfg.Agent.MaxSteps)
	}
	if cfg.Agent.SafetyMode != constants.SafetyModeFull {
		t.Errorf("expected default safety_mode %q, got %q", constants.SafetyModeFull, cfg.Agent.SafetyMode)
	}
	if cfg.Agent.DefaultWorkdir != constants.DefaultWorkdir {
		t.Errorf("expected default default_workdir %q, got %q", constants.DefaultWorkdir, cfg.Agent.DefaultWorkdir)
	}
	if cfg.Agent.ShellTimeoutSeconds != constants.DefaultShellTimeoutSeconds {
		t.Errorf("expected default shell_timeout_seconds %d, got %d", constants.DefaultShellTimeoutSeconds, cfg.Agent.ShellTimeoutSeconds)
	}
	if cfg.Agent.MemoryWindow != constants.DefaultMemoryWindow {
		t.Errorf("expected default memory_window %d, got %d", constants.DefaultMemoryWindow, cfg.Agent.MemoryWindow)
	}
	if cfg.Agent.Persona != constants.DefaultPersona {
		t.Errorf("expected default persona %q, got %q", constants.DefaultPersona, cfg.Agent.Persona)
	}
	if cfg.Scheduler.Enabled {
		t.Errorf("expected default scheduler.enabled false, got true")
	}
	if cfg.Scheduler.DBPath != constants.DefaultSchedulerDBPath {
		t.Errorf("expected default scheduler.db_path %q, got %q", constants.DefaultSchedulerDBPath, cfg.Scheduler.DBPath)
	}
	if cfg.Browser.CDPPort != constants.DefaultCDPPort {
		t.Errorf("expected default cdp_port %d, got %d", constants.DefaultCDPPort, cfg.Browser.CDPPort)
	}
	if cfg.Browser.Headless {
		t.Errorf("expected default headless false, got true")
	}
	if cfg.Memory.Enabled {
		t.Errorf("expected default memory.enabled false, got true")
	}
	if cfg.Memory.DBPath != constants.DefaultMemoryDBPath {
		t.Errorf("expected default memory.db_path %q, got %q", constants.DefaultMemoryDBPath, cfg.Memory.DBPath)
	}
	if cfg.Memory.TopK != constants.DefaultMemoryTopK {
		t.Errorf("expected default memory.top_k %d, got %d", constants.DefaultMemoryTopK, cfg.Memory.TopK)
	}
	if cfg.Memory.MaxDistance != constants.DefaultMemoryMaxDistance {
		t.Errorf("expected default memory.max_distance %v, got %v", constants.DefaultMemoryMaxDistance, cfg.Memory.MaxDistance)
	}
}

func TestLoad_CustomYAML(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	p := filepath.Join(dir, "config.yaml")
	content := []byte(`
llm:
  base_url: https://openrouter.ai/api/v1
  model: anthropic/claude-sonnet-4
  fallback_models:
    - gpt-4o-mini
    - qwen-2.5
  vision_model: gpt-4o
  vision_fallback_models:
    - claude-3-5-sonnet
  timeout_seconds: 90
audio:
  wake_word_aliases:
    - hey agent
    - hei agen
  ack_phrases:
    - Siap, sebentar
  barge_in_mode: vad_immediate
  follow_up_seconds: 12
agent:
  max_steps: 20
  safety_mode: tiered_confirm
  default_workdir: /tmp
  shell_timeout_seconds: 45
  memory_window: 16
browser:
  cdp_port: 9333
  headless: true
`)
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
	if !reflect.DeepEqual(cfg.LLM.FallbackModels, []string{"gpt-4o-mini", "qwen-2.5"}) {
		t.Errorf("unexpected fallback_models: %v", cfg.LLM.FallbackModels)
	}
	if !reflect.DeepEqual(cfg.LLM.VisionFallbackModels, []string{"claude-3-5-sonnet"}) {
		t.Errorf("unexpected vision_fallback_models: %v", cfg.LLM.VisionFallbackModels)
	}
	if cfg.LLM.TimeoutSeconds != 90 {
		t.Errorf("expected timeout_seconds 90, got %d", cfg.LLM.TimeoutSeconds)
	}
	if cfg.Audio.TTSVoice != constants.DefaultTTSVoice {
		t.Errorf("expected fallback default tts_voice %q, got %q", constants.DefaultTTSVoice, cfg.Audio.TTSVoice)
	}
	if cfg.Audio.BargeInMode != constants.BargeInVADImmediate {
		t.Errorf("expected barge_in_mode %q, got %q", constants.BargeInVADImmediate, cfg.Audio.BargeInMode)
	}
	if cfg.Audio.FollowUpSeconds != 12 {
		t.Errorf("expected follow_up_seconds 12, got %d", cfg.Audio.FollowUpSeconds)
	}
	if cfg.Agent.MaxSteps != 20 || cfg.Agent.SafetyMode != constants.SafetyModeTieredConfirm {
		t.Errorf("unexpected agent config: %+v", cfg.Agent)
	}
	if cfg.Agent.DefaultWorkdir != "/tmp" || cfg.Agent.ShellTimeoutSeconds != 45 || cfg.Agent.MemoryWindow != 16 {
		t.Errorf("unexpected agent execution config: %+v", cfg.Agent)
	}
	if cfg.Browser.CDPPort != 9333 || !cfg.Browser.Headless {
		t.Errorf("unexpected browser config: %+v", cfg.Browser)
	}
}

func TestLoad_DotEnvAndEnvOverrides(t *testing.T) {
	envKeys := []string{
		"LLM_BASE_URL",
		"LLM_API_KEY",
		"LLM_MODEL",
		"LLM_FALLBACK_MODELS",
		"LLM_VISION_MODEL",
		"LLM_VISION_FALLBACK_MODELS",
		"LLM_EMBEDDING_MODEL",
		"LLM_EMBEDDING_DIMENSION",
		"AUDIO_STT_MODEL",
		"AUDIO_STT_LANGUAGE",
		"AUDIO_TTS_MODEL",
		"AUDIO_TTS_VOICE",
		"AUDIO_TTS_FORMAT",
	}
	clearTestEnv(t, envKeys...)

	dir := t.TempDir()
	t.Chdir(dir)

	// Priority check: OS env > .env > YAML > default.
	t.Setenv("LLM_MODEL", "env-override-model")

	dotEnvContent := `
# Comment line should be ignored

LLM_BASE_URL="http://127.0.0.1:20128/v1"
LLM_API_KEY='secret-from-dotenv'
LLM_MODEL=should-not-overwrite-existing-env
LLM_FALLBACK_MODELS=gpt-4.1-mini, deepseek-chat ,
LLM_VISION_MODEL=qwen-vl-max
LLM_VISION_FALLBACK_MODELS=gpt-4o, gemini-2.5-flash
LLM_EMBEDDING_MODEL=text-embedding-3-large
LLM_EMBEDDING_DIMENSION=1536
AUDIO_STT_MODEL=whisper-large-v3
AUDIO_STT_LANGUAGE=id
AUDIO_TTS_MODEL=tts-1-hd
AUDIO_TTS_VOICE=nova
AUDIO_TTS_FORMAT=pcm
`
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(dotEnvContent), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	yamlContent := `
llm:
  base_url: http://yaml-should-be-overridden:8080/v1
  api_key: yaml-key
  model: yaml-model
  embedding_dimension: 512
audio:
  tts_voice: echo
`
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0o600); err != nil {
		t.Fatalf("write config.yaml: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.LLM.BaseURL != "http://127.0.0.1:20128/v1" {
		t.Errorf("expected .env base_url override, got %q", cfg.LLM.BaseURL)
	}
	if cfg.LLM.APIKey != "secret-from-dotenv" {
		t.Errorf("expected .env api_key override, got %q", cfg.LLM.APIKey)
	}
	if cfg.LLM.Model != "env-override-model" {
		t.Errorf("expected OS env model to win over .env and yaml, got %q", cfg.LLM.Model)
	}
	if !reflect.DeepEqual(cfg.LLM.FallbackModels, []string{"gpt-4.1-mini", "deepseek-chat"}) {
		t.Errorf("unexpected fallback_models: %v", cfg.LLM.FallbackModels)
	}
	if cfg.LLM.VisionModel != "qwen-vl-max" {
		t.Errorf("expected vision_model qwen-vl-max, got %q", cfg.LLM.VisionModel)
	}
	if !reflect.DeepEqual(cfg.LLM.VisionFallbackModels, []string{"gpt-4o", "gemini-2.5-flash"}) {
		t.Errorf("unexpected vision_fallback_models: %v", cfg.LLM.VisionFallbackModels)
	}
	if cfg.LLM.EmbeddingModel != "text-embedding-3-large" {
		t.Errorf("expected embedding_model text-embedding-3-large, got %q", cfg.LLM.EmbeddingModel)
	}
	if cfg.LLM.EmbeddingDimension != 1536 {
		t.Errorf("expected embedding_dimension 1536, got %d", cfg.LLM.EmbeddingDimension)
	}
	if cfg.Audio.STTModel != "whisper-large-v3" {
		t.Errorf("expected stt_model whisper-large-v3, got %q", cfg.Audio.STTModel)
	}
	if cfg.Audio.STTLanguage != "id" {
		t.Errorf("expected stt_language id, got %q", cfg.Audio.STTLanguage)
	}
	if cfg.Audio.TTSModel != "tts-1-hd" {
		t.Errorf("expected tts_model tts-1-hd, got %q", cfg.Audio.TTSModel)
	}
	if cfg.Audio.TTSVoice != "nova" {
		t.Errorf("expected tts_voice nova, got %q", cfg.Audio.TTSVoice)
	}
	if cfg.Audio.TTSFormat != "pcm" {
		t.Errorf("expected tts_format pcm, got %q", cfg.Audio.TTSFormat)
	}
}

func TestLoad_InvalidIntEnvIgnored(t *testing.T) {
	clearTestEnv(t, "LLM_EMBEDDING_DIMENSION")
	t.Setenv("LLM_EMBEDDING_DIMENSION", "not-a-number")

	dir := t.TempDir()
	t.Chdir(dir)

	cfg, err := config.Load(filepath.Join(dir, "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.LLM.EmbeddingDimension != constants.DefaultEmbeddingDimension {
		t.Errorf("expected default embedding_dimension %d when env is invalid, got %d",
			constants.DefaultEmbeddingDimension, cfg.LLM.EmbeddingDimension)
	}
}

func TestLoad_MemoryEnvOverrides(t *testing.T) {
	clearTestEnv(t, "MEMORY_ENABLED", "MEMORY_DB_PATH", "MEMORY_TOP_K", "MEMORY_MAX_DISTANCE")
	t.Setenv("MEMORY_ENABLED", "true")
	t.Setenv("MEMORY_DB_PATH", "/tmp/custom-memory.db")
	t.Setenv("MEMORY_TOP_K", "8")
	t.Setenv("MEMORY_MAX_DISTANCE", "0.35")

	dir := t.TempDir()
	t.Chdir(dir)

	cfg, err := config.Load(filepath.Join(dir, "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.Memory.Enabled {
		t.Errorf("expected memory.enabled true, got false")
	}
	if cfg.Memory.DBPath != "/tmp/custom-memory.db" {
		t.Errorf("expected memory.db_path /tmp/custom-memory.db, got %q", cfg.Memory.DBPath)
	}
	if cfg.Memory.TopK != 8 {
		t.Errorf("expected memory.top_k 8, got %d", cfg.Memory.TopK)
	}
	if cfg.Memory.MaxDistance != 0.35 {
		t.Errorf("expected memory.max_distance 0.35, got %v", cfg.Memory.MaxDistance)
	}
}
