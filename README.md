# computer-voice-agent

Lightweight, cross-platform standalone voice and computer-use desktop agent written in Go (Linux X11 MVP first).

## Architecture Overview

- **Single-Binary Desktop Agent** (`cmd/agent/main.go`) — no external database or message-broker stack required.
- **OpenAI-Compatible AI Client** (`internal/llm/`) — configurable `base_url`, `api_key`, and `model` for LLM/VLM planning, STT, and **TTS voice feedback**.
- **Full-Access Modular Tools**:
  - `internal/shell/`: Local terminal & command execution with `context.Context` cancellation.
  - `internal/browser/`: Chrome DevTools Protocol (CDP) fast-path for web automation.
  - `internal/screen/` & `internal/input/`: Hybrid OS Accessibility Tree + on-demand vision/screenshot + mouse/keyboard control & global panic hotkey.
  - `internal/audio/`: Local VAD + microphone capture + interruptible TTS playback.
  - `internal/ui/`: System tray & transparent click-through floating HUD (Wails).
- **Embedded Prompts & Schemas** (`internal/templates/`): `//go:embed` prompt templates (`*.tmpl`) and structured-output JSON schemas (`*.json`).

## Local Configuration

Default path: `~/.config/computer-voice-agent/config.yaml`

```yaml
llm:
  base_url: https://api.openai.com/v1
  api_key: your-api-key
  model: gpt-4o

audio:
  wake_word: "hey agent"
  panic_hotkey: "Escape"
  tts_voice: "alloy"
  stt_model: "whisper-1"
  tts_model: "gpt-4o-mini-tts"
```

## Development Commands

```bash
make check   # Run golangci-lint, unit tests, and build binary
make test    # Run unit tests
make lint    # Run golangci-lint
make build   # Build bin/computer-voice-agent
```
