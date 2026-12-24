# AGENTS.md — AI Developer Guide for `computer-voice-agent`

This document defines the architectural invariants, clean code conventions, and workflows for AI coding assistants working in `computer-voice-agent`.

---

## 1. Tech Stack & Project Identity

- **Language**: Go 1.25+
- **Form Factor**: Lightweight standalone single-binary desktop agent (cross-platform via Go build tags `_linux.go`, `_darwin.go`, `_windows.go`; **Linux X11** is the primary MVP target).
- **AI Backend**: OpenAI-compatible APIs (`base_url`, `api_key`, `model`) for LLM/VLM planning, STT, and TTS feedback (`internal/llm/`).
- **Audio**: `malgo` (`miniaudio`) + local VAD (`internal/audio/`).
- **Desktop & Browser Control**:
  - Local Shell & File System (`internal/shell/`)
  - Browser CDP fast-path (`internal/browser/`)
  - Hybrid OS Accessibility Tree + on-demand screen capture & input control (`internal/screen/`, `internal/input/`)
- **UI**: Wails System Tray + transparent click-through floating HUD (`internal/ui/`).
- **Linter & Quality**: `golangci-lint` (`.golangci.yml`).

---

## 2. Architectural Invariants

1. **Decoupled Interfaces**: `internal/agent/` orchestrates domain logic strictly through package interfaces (`llm.Client`, `audio.Recorder`, `audio.Player`, `audio.VAD`, `screen.Capturer`, `screen.AccessibilityReader`, `input.Controller`, `input.PanicListener`, `browser.Driver`, `shell.Executor`, `ui.HUD`). Platform-specific OS implementations live behind build-tagged files (`_linux.go`, `_darwin.go`, `_windows.go`).
2. **Instant Cancellation (Barge-In & Panic Hotkey)**: Every long-running action, shell command, LLM call, and TTS playback MUST accept `context.Context` and abort immediately when canceled.
3. **Token & Latency Efficiency**: Prefer Shell/CDP/Accessibility Tree tools before falling back to compressed on-demand screenshots.
4. **Constants Discipline**: Define all state names, action types, and config defaults in `internal/constants/` — never scatter magic strings.
5. **Templates & Prompts (`internal/templates/`)**:
   - Never embed multi-line LLM prompts or JSON schemas as Go string literals.
   - Store prompts under `internal/templates/prompts/*.tmpl` and structured-output schemas under `internal/templates/schemas/*.json`, loaded via `//go:embed`.
6. **Clean Code & AI Engine Discipline**:
   - **Anti-Pyramid of Doom**: Never nest `if` statements deeper than 2 levels; use early-return guard clauses.
   - **DRY Multi-Provider Handling**: Unify shared OpenAI-compatible request/response and adapter flows into shared helpers.
   - **Anti-Heuristic Guessing**: Never hardcode language-specific keyword dictionaries or phrase heuristics in Go processing code; keep core logic language-agnostic and place semantic intelligence in `internal/templates/prompts/`.

---

## 3. Git Workflow & Quality Checks

1. **Never push directly to `main`**: Work on dedicated branches (`feat/...`, `fix/...`, `chore/...`, `refactor/...`) and open PRs (merge only on explicit user approval).
2. **Pre-Commit Verification**: Always run `make check` (`make lint`, `make test`, `make build`) before committing.
3. **Atomic Commits**: Follow Conventional Commits (`feat(...)`, `fix(...)`, `chore(...)`, `refactor(...)`, `test(...)`).
