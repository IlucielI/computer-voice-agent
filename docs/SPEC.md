# `computer-voice-agent` — Production-Ready Architecture & Task Specification

> **Status**: Approved Specification  
> **Primary MVP Target**: Linux X11 (Standalone Single-Binary Go Desktop Agent)  
> **Full Production Target**: Cross-Platform (Linux X11/Wayland, macOS, Windows), Persistent Vector Memory, Tiered Safety, Observability, and MCP Server Mode.

---

## 1. System Identity & Core Invariants

1. **Single-Binary Standalone Architecture**: Zero external server dependencies (no Postgres, Redis, or RabbitMQ). All local state, audio caches, logs, and vector memory live on the local filesystem.
2. **Decoupled Interface Boundaries (`internal/agent/`)**: `Orchestrator` interacts strictly through package interfaces (`llm.Client`, `llm.Embedder`, `audio.Recorder`, `audio.Player`, `audio.VAD`, `screen.Capturer`, `screen.AccessibilityReader`, `input.Controller`, `input.PanicListener`, `browser.Driver`, `shell.Executor`, `memory.Store`, `ui.HUD`).
3. **Instant Hard-Interrupt (`context.Context`)**: Every LLM call, STT/TTS request, shell command, input action, and audio playback MUST honor `context.Context` cancellation immediately via Global Panic Hotkey (`Escape`) or Voice Barge-In.
4. **Token & Latency Efficiency**:
   - **Lazy Vision**: Prioritize Shell, Browser CDP, and OS Accessibility Tree (`AT-SPI`) before capturing/sending compressed screenshots to `vision_model`.
   - **Immediate Response (0ms Perceived Latency)**: Play local synthesized chime + pre-cached short acknowledgement TTS immediately when VAD/wake-word completes while Cloud STT + LLM `Plan` execute.
   - **Latest-Wins Progress Speech**: Asynchronous non-blocking progress narration (`status`, 3–6 words) per ReAct step; any new step or final `respond` immediately cancels previous progress TTS.
5. **Templates & Constants Discipline**:
   - Prompts live in `internal/templates/prompts/*.tmpl` and JSON schemas in `internal/templates/schemas/*.json` (`//go:embed`).
   - All state names, action types, risk tiers, and defaults live in `internal/constants/`.
   - Language-agnostic Go core: never hardcode language-specific keyword dictionaries in Go processing code; semantic intelligence lives in prompts.

---

## 2. Configuration Schema (`~/.config/computer-voice-agent/config.yaml` & `.env`)

Follows the **OmniRoute** unified OpenAI-compatible gateway pattern (aligned with `youten-ai-core-api`). Supports `.env` loading (`.env.example` provided in repo, `.env` gitignored) and environment variable overrides (`LLM_BASE_URL`, `LLM_API_KEY`, etc.) on top of `config.yaml`:

```yaml
llm:
  base_url: "http://localhost:20128/v1" # [MVP] Unified OpenAI-compatible gateway
  api_key: ""                           # [MVP] Bearer token
  model: "gpt-4o-mini"                  # [MVP] Primary text/planning model
  fallback_models: []                   # [MVP] Ordered fallback text models
  vision_model: "gpt-4o"                # [MVP] Dedicated multimodal vision model (falls back to model)
  vision_fallback_models: []            # [MVP] Ordered fallback vision models
  embedding_model: "cf/@cf/baai/bge-m3" # [Production] OpenAI-compatible /embeddings model (aligned with youten-ai-core-api)
  embedding_dimension: 1024             # [Production] Vector dimension for bge-m3
  max_embedding_workers: 4              # [Production] Elastic batch worker pool size
  timeout_seconds: 60                   # [MVP] HTTP request timeout

audio:
  wake_word: "hey agent"                # [MVP] Wake-word prefix
  wake_word_aliases: ["hey agent", "hei agen"] # [MVP] STT transcription aliases for wake-word
  stt_language: ""                      # [MVP] Empty = auto-detect (supports ID+EN code-switching)
  ack_phrases: ["Siap, sebentar", "Oke"] # [MVP] Pre-cached immediate ack phrases (falls back to chime offline)
  panic_hotkey: "Escape"                # [MVP] Global hard-interrupt hotkey
  mute_hotkey: "Ctrl+Shift+M"           # [MVP] Toggle mic mute / privacy mode
  stt_model: "whisper-1"                # [MVP] /audio/transcriptions model
  tts_model: "gpt-4o-mini-tts"          # [MVP] /audio/speech model
  tts_voice: "alloy"                    # [MVP] TTS voice
  tts_format: "wav"                     # [MVP] "wav" or "pcm" for zero-decoder malgo playback
  barge_in_mode: "stt_keyword"          # [MVP] "stt_keyword" (echo-safe) | "vad_immediate" (headset) | "hotkey_only"
  follow_up_seconds: 8                  # [MVP] Window after wake-word where follow-up needs no wake-word
  speaker_verification:
    enabled: false                      # [Production] Gate every VAD segment against enrolled voiceprints
    threshold: 0.60                     # [Production] Cosine similarity threshold (0..1)
    voiceprints_path: "~/.config/computer-voice-agent/voiceprints.json" # [Production]

agent:
  max_steps: 15                         # [MVP] Max ReAct observe-think-act iterations per instruction
  safety_mode: "full"                   # [MVP] "full" | [Production] "tiered_confirm"
  default_workdir: "~"                  # [MVP] Initial shell cwd (persisted across steps in a session)
  shell_timeout_seconds: 30             # [MVP] Per-command synchronous shell timeout guard
  memory_window: 12                     # [MVP] In-memory recent turns

browser:
  cdp_port: 9222                        # [MVP] Attach to existing Chrome debug port first, else launch
  headless: false                       # [MVP] Visible browser by default

memory:
  enabled: false                        # [Production] Enable SQLite + vector recall
  db_path: "~/.local/share/computer-voice-agent/memory.db" # [Production]
  top_k: 5                              # [Production] Top-K episodic memories recalled per instruction
  max_distance: 0.45                    # [Production] Cosine distance threshold (0..2, aligned with youten)

observability:
  log_level: "info"                     # [Production] debug | info | warn | error
  log_dir: "~/.local/share/computer-voice-agent/logs" # [Production]
```

---

## 3. Core Subsystem Architecture

### 3.1 `internal/llm/` — Unified AI Client
- **[MVP]** `Plan(ctx, req) (PlanResponse, error)`:
  - Supports multimodal user content (`text` + base64 `image/png` via `image_url`) when `IncludeScreenshot` is true, routing to `vision_model` + `vision_fallback_models` or `model` + `fallback_models`.
  - Enforces structured JSON output via `response_format` (`json_schema` from `internal/templates/schemas/agent_action.json`).
  - Automatic model fallback chain on retryable errors / rate limits.
- **[MVP]** `Transcribe(ctx, wavAudio, model) (string, error)`:
  - Multipart `POST /audio/transcriptions` with `file` (`audio.wav`) and `model`.
- **[MVP]** `Speak(ctx, text, model, voice, format) ([]byte, error)`:
  - `POST /audio/speech` requesting `wav` or `pcm` for direct `malgo` playback.
- **[Production]** `CreateEmbeddings(ctx, texts) ([][]float32, error)`:
  - `POST /embeddings` (batch size 50 + elastic worker pool up to `max_embedding_workers`, aligned with `youten-ai-core-api`'s `OmniRouteEmbedding`).
- **[Production]** Exponential backoff + jitter retry policy on HTTP `429` / `5xx`.

### 3.2 `internal/agent/` — Multi-Step ReAct Orchestrator
- **[MVP]** Multi-step `Observe -> Think -> Act` loop up to `max_steps`:
  1. **Immediate Ack**: Trigger local chime + pre-cached ack phrase (`~/.cache/computer-voice-agent/tts/`) asynchronously upon instruction receipt.
  2. **Observe (Lazy Vision)**: Gather active OS accessibility elements (`AT-SPI`) + recent tool execution history. Capture & attach screenshot **only** when `AT-SPI` is empty/unhelpful or when the LLM explicitly emits `observe_screen`.
  3. **Think**: Render `agent_system.tmpl` + step history, call `llm.Plan(...)`.
  4. **Progress Feedback (Latest-Wins)**: Synchronously update `HUD.SetState(StateActing, act.Status)` (0ms). Asynchronously speak `act.Status` (3–6 words) via `speakProgress` (canceling any prior unfinished progress TTS).
  5. **Act**: Dispatch `shell`, `browser_*`, `click`, `type`, `hotkey`, `scroll`, `observe_screen`, `wait`, or `respond` (final spoken answer).
  6. **Smart UI Settle (`[MVP]`)**: After `click` or `browser_open` / app launch, wait briefly for screen (`HasChanged`) or AT-SPI tree stabilization before the next `Observe` step.
- **[Production]** **Async Background Tasks**: Spawn long-running tasks (*"jalankan test & kabari kalau selesai"*) in a background worker goroutine, returning the agent to `StateIdle` immediately and speaking a notification upon completion.
- **[MVP]** In-memory sliding window conversation history across consecutive voice instructions.
  - **ReAct Self-Correction & Spoken Error Recovery (`[MVP]`)**: Tool errors (e.g. non-zero shell exit code, selector not found) are fed back to the LLM as an observation so it can self-correct; fatal errors (auth/network failure) speak a concise error notice via TTS + HUD alert.
  - **Shell Secret Masking (`[MVP]`)**: Automatically redact common credential patterns (`API_KEY=...`, `Bearer ...`, `sk-...`) from shell outputs before appending to LLM step history or `slog` logs.
- **[MVP]** **Single-Instance Lock**: Lockfile (`~/.cache/computer-voice-agent/agent.lock`) prevents duplicate instances from competing for mic capture and `XGrabKey(Escape)`.
- **[Production]** **Tiered Safety Policy**: Classify actions (`safe`, `confirm_required`, `blocked`). High-risk shell/input actions (e.g., `rm -rf`, `sudo`, `mkfs`, `dd`, credential/payment prompts) pause for explicit voice confirmation (`"Ya"` / `"Lanjut"`) before execution.
- **[Production]** **Vector Recall Hook**: Before step 1, query `memory.Store.Search(ctx, instruction, topK)` and inject relevant episodic summaries/user preferences into the system context; after completion, store a concise episodic summary asynchronously.

### 3.3 `internal/audio/` — Capture, VAD, Wake-Word & Playback
- **[MVP]** `malgo` (`miniaudio`) Recorder (16kHz mono PCM frames) & Player (direct `wav`/`pcm` playback with instant `ctx.Done()` abort).
- **[MVP]** Local **WebRTC VAD (CGo)** gating: audio is buffered only during active speech + hangover frames, preventing idle cloud STT calls.
- **[MVP]** **Hybrid 1-Breath & 2-Breath Wake-Word**:
  - Speech segment -> Cloud STT -> if transcript starts with `wake_word` + command, strip wake-word and execute immediately.
  - If transcript is `wake_word` only, play listening chime, enter `StateListening`, and accept the next utterance without wake-word within `follow_up_seconds`.
  - **Post-Response Follow-Up Window (`[MVP]`)**: After `respond` finishes speaking, automatically open `StateListening` for `follow_up_seconds` so the user can continue the conversation without repeating the wake-word.
- **[MVP]** **Voice Barge-In**:
  - `stt_keyword` (default): VAD detects speech during TTS -> short STT check -> if stop/cancel/new command, call `Orchestrator.Interrupt()`.
  - `vad_immediate`: immediate cancel on VAD trigger (for headset users).
- **[MVP]** Local Earcon Synthesizer + Disk TTS Cache (`~/.cache/computer-voice-agent/tts/`) for 0ms immediate acknowledgement.
- **[MVP]** `audio.SpeakerVerifier` interface hook in the VAD -> STT pipeline (no-op pass-through by default).
- **[Production]** **Local Speaker Verification (Voiceprint Gating)**:
  - Offline speaker embedding (`sherpa-onnx` / ONNX `Wespeaker`/`ECAPA-TDNN`) compares every VAD speech segment (including follow-ups) against enrolled voiceprints before hitting Cloud STT, silently ignoring unregistered voices/TV/background speakers.
  - CLI enrollment: `computer-voice-agent voice enroll <name>` (records 3–5 samples), `voice list`, `voice remove <name>`.
- **[Production]** **Streaming / Sentence-Chunked TTS**: Pipeline long responses by sentence so `malgo` begins playback (~300ms) while subsequent sentences are synthesized.
- **[Production]** Automatic audio device hot-plug / reconnect recovery when mic or output device changes.

### 3.4 `internal/screen/` & `internal/input/` — OS Control
- **[MVP] Linux X11 (`_linux.go`)**:
  - `screen_linux.go`: `godbus/dbus` AT-SPI (`org.a11y.Bus` / `org.a11y.atspi.Accessible`) for `FocusedElements`; `kbinani/screenshot` (active monitor only, downscaled to max width `1280px`) + perceptual diff (`HasChanged`) for on-demand compressed PNG capture. Screenshots are strictly **in-memory** (`[]byte`) and discarded immediately after `Plan` (never persisted to disk outside explicit debug mode).
  - **Visual Grounding / Set-of-Mark (SoM) Overlay (`[MVP]`/`[Production]`)**: Optionally draw numbered bounding boxes (from AT-SPI/DOM) and a lightweight coordinate grid onto the in-memory screenshot before sending to `vision_model` for high-precision clicking.
  - **Clipboard & Active Window Awareness (`[MVP]`)**: Read X11 `_NET_ACTIVE_WINDOW` (app name + window title) and `CLIPBOARD`/`PRIMARY` selection so the agent understands references like *"translate what I just copied"* or *"explain the error on this window"* without taking a screenshot.
  - `input_linux.go`: Pure-Go `jezek/xgb` + `XTest` (`Click`, `TypeText`, `Hotkey`, `Scroll`) and `XGrabKey` global Panic Hotkey (`Escape`).
- **[Production] Cross-Platform**:
  - Linux Wayland (`_linux.go` runtime Wayland detection: XDG Desktop Portal ScreenCast + `ydotool`/`wtype`).
  - macOS (`_darwin.go`: `AXUIElement`, `screencapture` / CoreGraphics, `CGEvent`).
  - Windows (`_windows.go`: `UIAutomation`, DXGI/GDI capture, `SendInput`).

### 3.5 `internal/browser/` — Browser CDP Fast-Path
- **[MVP]** `go-rod` (or `chromedp`) driver implementing `Open`, `Click`, `Type`, plus `Eval`/`ExtractText` for token-efficient DOM reading.
- **[MVP]** Attach to existing Chrome on `cdp_port` (`9222`) first; launch managed Chrome instance if not running.
- **[Production]** Auto-reconnect if browser tab/session closes unexpectedly.

### 3.6 `internal/memory/` — Local Vector & Episodic Memory `[Production]`
- **[Production]** Single-binary `modernc.org/sqlite` database (`~/.local/share/computer-voice-agent/memory.db`) storing:
  - `sessions` & `turns` (persistent conversation history)
  - `episodic_memories` (`id`, `summary`, `tags`, `embedding` BLOB `[]float32` 1024-dim, `created_at`)
  - Pure-Go cosine distance (`1 - cosine_similarity`) search with `top_k` + `max_distance` threshold filtering (matching `youten-ai-core-api` pgvector retrieval semantics) over embeddings from `llm.CreateEmbeddings(...)`.
  - **Privacy**: Automatic secret/token scrubbing before indexing into SQLite, plus `memory clear` / voice forget support.

### 3.7 `internal/ui/` — Floating HUD & System Tray
- **[MVP]** **Wails v2** transparent, frameless, always-on-top, click-through floating pill HUD at the **bottom-center of the active monitor** (auto-fades when `StateIdle`, immediately surfaces on `StateListening`/`StateThinking`/`StateActing`/`StateSpeaking`) showing live step status text and audio level indicator.
- **[MVP]** System Tray (`systray`) with Pause/Resume Listening, Open Config, and Quit.
- **[Production]** Interactive HUD quick-settings drawer, live transcript/action log viewer, and desktop autostart (`.desktop` / `systemd --user`).

### 3.8 CLI Subcommands, Observability & MCP Mode
- **[MVP]** Default command: launches desktop voice agent.
- **[Production]** `computer-voice-agent init`: interactive/non-interactive config generator (`~/.config/computer-voice-agent/config.yaml`).
- **[Production]** `computer-voice-agent doctor`: verifies OmniRoute/LLM reachability, STT/TTS/Embeddings endpoints, audio capture/playback devices, X11/Wayland/AT-SPI permissions, and Chrome CDP availability.
- **[Production]** `computer-voice-agent mcp`: exposes `shell`, `screen`, `input`, `browser`, and `memory_recall` as an MCP server over stdio/SSE.
- **[Production]** Rotating structured `slog` logs + per-stage latency telemetry (`vad_ms`, `stt_ms`, `plan_ms`, `act_ms`, `tts_ms`).

### 3.9 Autonomous Skills, MCP Client, Scheduler & System Audio `[Production]`
- **`internal/skills/` — Hermes-Style Auto-Skill Creation (`[Production]`)**:
  - **Hybrid Auto-Distill + Explicit**: Automatically distills complex workflows (`>= 4` steps or recovered from an error) into reusable `~/.config/computer-voice-agent/skills/<slug>/SKILL.md` files (YAML frontmatter + Markdown procedural steps + optional helper script), or on explicit voice command (*"simpan jadi skill..."*).
  - **Semantic Skill Recall**: Every `SKILL.md` is embedded via `llm.CreateEmbeddings` (`cf/@cf/baai/bge-m3`) into SQLite Vector Memory so future similar voice instructions automatically retrieve and follow the matching skill.
  - **Community Skill Import & Personas (`[Production]`)**: `computer-voice-agent skill add <git-url/path>` to import external `SKILL.md` packs, plus configurable agent personas/profiles (`coding`, `work`, `casual`).
- **`internal/mcpclient/` — External MCP Client Mode (`[Production]`)**:
  - Connects to configured external MCP servers (`mcp_servers` in `config.yaml`, stdio/SSE) such as GitHub, Google Calendar, Notion, or Linear, exposing their tools directly to the ReAct Orchestrator by voice.
- **`internal/scheduler/` — Proactive Voice Scheduler / Cron (`[Production]`)**:
  - SQLite-backed timers and cron jobs (*"ingatkan saya jam 3"*, *"tiap jam 9 pagi cek PR dan bacakan"*), triggering `Orchestrator.ExecuteInstruction` + spoken TTS notifications.
- **`internal/audio/` Loopback — System Audio / Meeting Capture (`[Production]`)**:
  - Optional PulseAudio/PipeWire monitor-source capture via `malgo` alongside mic capture, feeding VAD -> STT -> summary/Q&A and indexing meeting notes into Vector Memory.

---

## 4. Phased Implementation Roadmap (Micro-Task / Micro-PR BMAD DAG)

> **Execution Policy**: Each task runs in an isolated `.worktrees/<task-slug>` worktree (max 3 concurrent workers), follows micro-commits, passes `make check` (`golangci-lint`, `go test`, `go build`) + local BMAD Adversarial Code Review (`0 Critical, 0 High`), and is merged (`gh pr merge --squash --delete-branch`) before dependent waves start.

### Phase 1: MVP (Linux X11) — Micro-PR DAG

#### Wave 0 (Foundation — Sequential)
| ID | Slug | Branch | Type | Depends On | Scope |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **T0** | `production-spec` | `docs/production-spec` | `independent` | — | `docs/SPEC.md`, `.env.example`, `.gitignore` check |

#### Wave 1 (Core Primitives — Parallel, Max 3 Workers)
| ID | Slug | Branch | Type | Depends On | Scope |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **T1** | `config-env-omniroute` | `feat/config-env-omniroute` | `independent` | `T0` | `internal/constants/`, `internal/config/` (OmniRoute fields, `.env` + env override, `shell_timeout`, `mute_hotkey`) |
| **T2** | `templates-react-schema` | `feat/templates-react-schema` | `independent` | `T0` | `internal/templates/` (`agent_system.tmpl`, `agent_action.json` with `status`, `observe_screen`, `done`) |
| **T3** | `llm-multimodal-stt-tts` | `feat/llm-multimodal-stt-tts` | `dependent` | `T1` | `internal/llm/` (`Plan` multimodal + JSON schema + fallback chain, multipart `Transcribe`, `Speak` `wav`/`pcm`) |

#### Wave 2 (Subsystems — Parallel, Max 3 Workers)
| ID | Slug | Branch | Type | Depends On | Scope |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **T4** | `agent-react-loop` | `feat/agent-react-loop` | `dependent` | `T1, T2, T3` | `internal/agent/`, `internal/shell/` (Multi-step ReAct, Lazy Vision, Latest-Wins async `speakProgress`, Smart UI Settle, self-correction, secret masking, persistent `cwd` + timeout) |
| **T5** | `audio-malgo-vad` | `feat/audio-malgo-vad` | `dependent` | `T1` | `internal/audio/` (`malgo` Recorder/Player, WebRTC VAD CGo, 0ms chime + disk TTS ack cache, Hybrid wake-word + aliases, `stt_keyword`/`vad_immediate` barge-in) |
| **T6** | `x11-screen-input` | `feat/x11-screen-input` | `dependent` | `T1` | `internal/screen/screen_linux.go` (AT-SPI D-Bus, 1280px active-monitor screenshot diff, SoM overlay, clipboard/active window) & `internal/input/input_linux.go` (`xgb` XTest + `XGrabKey` `Escape`/`Ctrl+Shift+M`) |

#### Wave 3 (Browser, UI & App Wiring)
| ID | Slug | Branch | Type | Depends On | Scope |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **T7** | `browser-cdp-driver` | `feat/browser-cdp-driver` | `independent` | `T1` | `internal/browser/` (`go-rod` / `chromedp` attach-or-launch CDP driver) |
| **T8** | `wails-hud-and-wiring` | `feat/wails-hud-and-wiring` | `dependent` | `T4, T5, T6, T7` | `internal/ui/` (Wails v2 bottom-center click-through HUD + `systray`), single-instance lock, and full wiring in `cmd/agent/main.go` |

### Phase 2: Production Hardening (Post-MVP — Manual Review Gate First)
- [ ] **PR #P1 (`feat/safety-resilience-observability`) `[Production]`**: Tiered Safety Policy (`tiered_confirm`), retry/backoff `429`/`5xx`, auto-reconnect audio/CDP, rotating `slog`, telemetry, `init` & `doctor`.
- [ ] **PR #P2 (`feat/vector-memory-sqlite`) `[Production]`**: `llm.CreateEmbeddings` (`cf/@cf/baai/bge-m3`, `1024`-dim, batch worker pool) + `internal/memory` (`modernc.org/sqlite` cosine distance `top_k` + `max_distance` + secret scrubbing).
- [ ] **PR #P3 (`feat/mcp-server-and-client`) `[Production]`**: `computer-voice-agent mcp` server mode + `internal/mcpclient` for calling external MCP servers by voice.
- [ ] **PR #P4 (`feat/auto-skills-and-scheduler`) `[Production]`**: `internal/skills` (Hermes-style auto-distill `SKILL.md` + `skill add` + personas + `bge-m3` recall) and `internal/scheduler` (SQLite cron/timers).
- [ ] **PR #P5 (`feat/system-audio-and-cross-platform`) `[Production]`**: Local Speaker Verification (`sherpa-onnx` + `voice enroll`), system audio loopback capture, streaming sentence-chunked TTS, async background tasks, Linux Wayland, macOS (`_darwin.go`), Windows (`_windows.go`), `systemd`/`.desktop` autostart, and GoReleaser.

