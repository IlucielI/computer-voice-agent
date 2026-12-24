// Package agent coordinates voice input, screen/accessibility observation, action execution, and TTS feedback.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"sync"

	"github.com/IlucielI/computer-voice-agent/internal/audio"
	"github.com/IlucielI/computer-voice-agent/internal/browser"
	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/input"
	"github.com/IlucielI/computer-voice-agent/internal/llm"
	"github.com/IlucielI/computer-voice-agent/internal/screen"
	"github.com/IlucielI/computer-voice-agent/internal/shell"
	"github.com/IlucielI/computer-voice-agent/internal/templates"
	"github.com/IlucielI/computer-voice-agent/internal/ui"
)

// Action represents a structured decision returned by the planner LLM.
type Action struct {
	Thought  string               `json:"thought"`
	Action   constants.ActionType `json:"action"`
	X        int                  `json:"x,omitempty"`
	Y        int                  `json:"y,omitempty"`
	Text     string               `json:"text,omitempty"`
	Command  string               `json:"command,omitempty"`
	URL      string               `json:"url,omitempty"`
	Selector string               `json:"selector,omitempty"`
}

// Deps bundles the modular interfaces required by Orchestrator.
type Deps struct {
	Config  config.Config
	LLM     llm.Client
	Player  audio.Player
	Screen  screen.Capturer
	Input   input.Controller
	Browser browser.Driver
	Shell   shell.Executor
	HUD     ui.HUD
}

// Orchestrator executes user tasks and supports instant hard-interrupt cancellation.
type Orchestrator struct {
	deps   Deps
	mu     sync.Mutex
	cancel context.CancelFunc
}

// NewOrchestrator creates an Orchestrator with the given dependencies.
func NewOrchestrator(deps Deps) *Orchestrator {
	return &Orchestrator{deps: deps}
}

// Interrupt immediately cancels any active action execution or TTS playback.
func (o *Orchestrator) Interrupt() {
	o.mu.Lock()
	cancel := o.cancel
	o.cancel = nil
	o.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	o.setHUD(constants.StateIdle, "Stopped")
}

// ExecuteInstruction runs a single instruction cycle with cancellation support.
func (o *Orchestrator) ExecuteInstruction(parent context.Context, instruction string) error {
	o.Interrupt()

	ctx, cancel := context.WithCancel(parent)
	o.mu.Lock()
	o.cancel = cancel
	o.mu.Unlock()
	defer cancel()

	o.setHUD(constants.StateThinking, instruction)

	sysPrompt, err := templates.RenderAgentSystemPrompt(templates.AgentSystemData{OS: runtime.GOOS})
	if err != nil {
		return fmt.Errorf("render system prompt: %w", err)
	}

	raw, err := o.deps.LLM.Plan(ctx, sysPrompt, instruction, nil)
	if err != nil {
		return fmt.Errorf("plan action: %w", err)
	}

	var act Action
	if err := json.Unmarshal([]byte(raw), &act); err != nil {
		return fmt.Errorf("decode action: %w", err)
	}
	return o.dispatch(ctx, act)
}

func (o *Orchestrator) dispatch(ctx context.Context, act Action) error {
	o.setHUD(constants.StateActing, string(act.Action))

	switch act.Action {
	case constants.ActionShell:
		if o.deps.Shell == nil {
			return fmt.Errorf("shell executor not configured")
		}
		_, err := o.deps.Shell.Run(ctx, act.Command)
		return err
	case constants.ActionBrowserOpen:
		if o.deps.Browser == nil {
			return fmt.Errorf("browser driver not configured")
		}
		return o.deps.Browser.Open(ctx, act.URL)
	case constants.ActionRespond:
		return o.speak(ctx, act.Text)
	default:
		return fmt.Errorf("action %q handler not yet wired", act.Action)
	}
}

func (o *Orchestrator) speak(ctx context.Context, text string) error {
	o.setHUD(constants.StateSpeaking, text)
	if o.deps.Player == nil || o.deps.LLM == nil || text == "" {
		return nil
	}
	audioBytes, err := o.deps.LLM.Speak(ctx, text, o.deps.Config.Audio.TTSModel, o.deps.Config.Audio.TTSVoice)
	if err != nil {
		return err
	}
	return o.deps.Player.Play(ctx, audioBytes)
}

func (o *Orchestrator) setHUD(state constants.AgentState, msg string) {
	if o.deps.HUD != nil {
		o.deps.HUD.SetState(state, msg)
	}
}
