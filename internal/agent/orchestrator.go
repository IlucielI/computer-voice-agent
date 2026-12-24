// Package agent coordinates voice input, screen/accessibility observation, action execution, and TTS feedback.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/audio"
	"github.com/IlucielI/computer-voice-agent/internal/browser"
	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/input"
	"github.com/IlucielI/computer-voice-agent/internal/llm"
	"github.com/IlucielI/computer-voice-agent/internal/mcpclient"
	"github.com/IlucielI/computer-voice-agent/internal/memory"
	"github.com/IlucielI/computer-voice-agent/internal/observability"
	"github.com/IlucielI/computer-voice-agent/internal/safety"
	"github.com/IlucielI/computer-voice-agent/internal/screen"
	"github.com/IlucielI/computer-voice-agent/internal/shell"
	"github.com/IlucielI/computer-voice-agent/internal/skills"
	"github.com/IlucielI/computer-voice-agent/internal/templates"
	"github.com/IlucielI/computer-voice-agent/internal/ui"
)

// Action represents a structured decision returned by the planner LLM.
type Action struct {
	Thought   string               `json:"thought"`
	Status    string               `json:"status,omitempty"`
	Action    constants.ActionType `json:"action"`
	X         int                  `json:"x,omitempty"`
	Y         int                  `json:"y,omitempty"`
	DX        int                  `json:"dx,omitempty"`
	DY        int                  `json:"dy,omitempty"`
	Text      string               `json:"text,omitempty"`
	Command   string               `json:"command,omitempty"`
	URL       string               `json:"url,omitempty"`
	Selector  string               `json:"selector,omitempty"`
	Keys      []string             `json:"keys,omitempty"`
	Server    string               `json:"server,omitempty"`
	Tool      string               `json:"tool,omitempty"`
	Arguments string               `json:"arguments,omitempty"`
}

// ExternalToolCaller invokes tools exposed by connected external MCP servers.
type ExternalToolCaller interface {
	ListTools(ctx context.Context) []mcpclient.ToolDef
	CallTool(ctx context.Context, serverName, toolName, argsJSON string) (string, error)
}

// SkillAutoDistiller evaluates completed workflows and distills reusable SKILL.md packs.
type SkillAutoDistiller interface {
	AutoDistill(ctx context.Context, instruction string, history []templates.HistoryStep) (skills.Skill, bool, error)
}

// Deps bundles the modular interfaces required by Orchestrator.
type Deps struct {
	Config         config.Config
	LLM            llm.Client
	Player         audio.Player
	Screen         screen.Capturer
	Accessibility  screen.AccessibilityReader
	Input          input.Controller
	Browser        browser.Driver
	Shell          shell.Executor
	Memory         memory.Store
	MCPManager     ExternalToolCaller
	SkillDistiller SkillAutoDistiller
	Logger         *observability.Logger
	HUD            ui.HUD
	SafetyPolicy   safety.Evaluator
	ConfirmFunc    func(ctx context.Context, reason string) (bool, error)
	ImmediateAck   func(ctx context.Context)
	OnSpeakDone    func()
}

// Orchestrator executes multi-step ReAct tasks and supports instant hard-interrupt cancellation.
type Orchestrator struct {
	deps         Deps
	mu           sync.Mutex
	cancel       context.CancelFunc
	speechCancel context.CancelFunc
	turns        []templates.HistoryStep
	saveWG       sync.WaitGroup
}

// NewOrchestrator creates an Orchestrator with the given dependencies.
func NewOrchestrator(deps Deps) *Orchestrator {
	return &Orchestrator{deps: deps}
}

// Wait blocks until all in-flight asynchronous memory save operations complete.
func (o *Orchestrator) Wait() {
	o.saveWG.Wait()
}

// Interrupt immediately cancels any active action execution and TTS playback.
func (o *Orchestrator) Interrupt() {
	o.mu.Lock()
	cancel := o.cancel
	o.cancel = nil
	speechCancel := o.speechCancel
	o.speechCancel = nil
	o.mu.Unlock()

	if speechCancel != nil {
		speechCancel()
	}
	if cancel != nil {
		cancel()
	}
	o.setHUD(constants.StateIdle, "Stopped")
}

// ExecuteInstruction runs the multi-step Observe -> Think -> Act loop for a user instruction.
func (o *Orchestrator) ExecuteInstruction(parent context.Context, instruction string) error {
	o.Interrupt()

	ctx, cancel := context.WithCancel(parent)
	o.mu.Lock()
	o.cancel = cancel
	o.mu.Unlock()
	defer cancel()

	if o.deps.ImmediateAck != nil {
		go o.deps.ImmediateAck(ctx)
	}

	maxSteps := o.effectiveMaxSteps()
	recalledMemories := o.recallMemories(ctx, instruction)
	timer := observability.NewStageTimer()
	var stepHistory []templates.HistoryStep
	defer o.logTurnTelemetry(instruction, timer, &stepHistory)

	var pendingScreenshot []byte
	var lastScreenshot []byte

	for step := 1; step <= maxSteps; step++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		o.setHUD(constants.StateThinking, instruction)

		sysPrompt, err := o.renderPrompt(ctx, step, maxSteps, recalledMemories, stepHistory)
		if err != nil {
			return err
		}

		hasScreenshot := len(pendingScreenshot) > 0
		timer.Start(constants.StagePlan)
		raw, err := o.deps.LLM.Plan(ctx, sysPrompt, instruction, pendingScreenshot)
		planMs := timer.Stop(constants.StagePlan)
		if pendingScreenshot != nil {
			lastScreenshot = pendingScreenshot
			pendingScreenshot = nil
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			o.logError("react plan error", "step", step, "err", err)
			o.speakError(ctx, err)
			return fmt.Errorf("plan action: %w", err)
		}

		var act Action
		if err := decodeActionJSON(raw, &act); err != nil {
			o.logWarn("react decode error", "step", step, "err", err)
			if step == maxSteps {
				o.speakError(ctx, err)
				return fmt.Errorf("decode action: %w", err)
			}
			stepHistory = append(stepHistory, templates.HistoryStep{
				Step:   step,
				Action: "invalid_json",
				Error:  fmt.Sprintf("decode action: %v", err),
			})
			continue
		}

		statusMsg := strings.TrimSpace(act.Status)
		if statusMsg == "" {
			statusMsg = string(act.Action)
		}
		o.logInfo("react step plan",
			"step", step,
			"max_steps", maxSteps,
			"has_screenshot", hasScreenshot,
			"plan_ms", planMs,
			"action", string(act.Action),
			"status", statusMsg,
		)
		o.setHUD(constants.StateActing, statusMsg)

		if act.Action == constants.ActionRespond || act.Action == constants.ActionDone {
			return o.finishInstruction(ctx, instruction, act, statusMsg, stepHistory, timer)
		}

		if deniedStep, allowed, err := o.checkSafety(ctx, step, act); err != nil {
			return err
		} else if !allowed {
			stepHistory = append(stepHistory, *deniedStep)
			continue
		}

		o.speakProgress(ctx, act.Status)

		timer.Start(constants.StageAct)
		obs, nextScreenshot, err := o.dispatch(ctx, act)
		actMs := timer.Stop(constants.StageAct)
		o.logInfo("react step act",
			"step", step,
			"action", string(act.Action),
			"act_ms", actMs,
			"obs_len", len(obs),
			"err", err,
		)
		if nextScreenshot != nil {
			pendingScreenshot = nextScreenshot
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			stepHistory = append(stepHistory, templates.HistoryStep{
				Step:    step,
				Action:  string(act.Action),
				Status:  act.Status,
				Thought: act.Thought,
				Error:   err.Error(),
			})
			continue
		}

		stepHistory = append(stepHistory, templates.HistoryStep{
			Step:        step,
			Action:      string(act.Action),
			Status:      act.Status,
			Thought:     act.Thought,
			Observation: obs,
		})

		if needsUISettle(act.Action) {
			o.settleUI(ctx, lastScreenshot)
		}
	}

	err := fmt.Errorf("max steps (%d) reached without completion", maxSteps)
	o.speakError(ctx, err)
	return err
}

func (o *Orchestrator) checkSafety(ctx context.Context, step int, act Action) (*templates.HistoryStep, bool, error) {
	if o.deps.SafetyPolicy == nil {
		return nil, true, nil
	}

	decision := o.deps.SafetyPolicy.Evaluate(safety.ActionInput{
		Action:  act.Action,
		Command: act.Command,
		URL:     act.URL,
		Text:    act.Text,
	})
	if decision.Risk == constants.RiskSafe {
		return nil, true, nil
	}
	if decision.Risk == constants.RiskBlocked {
		return &templates.HistoryStep{
			Step:    step,
			Action:  string(act.Action),
			Status:  act.Status,
			Thought: act.Thought,
			Error:   fmt.Sprintf("blocked by safety policy: %s", decision.Reason),
		}, false, nil
	}

	if o.deps.ConfirmFunc == nil {
		return &templates.HistoryStep{
			Step:    step,
			Action:  string(act.Action),
			Status:  act.Status,
			Thought: act.Thought,
			Error:   fmt.Sprintf("action denied: confirmation required (%s) but no confirmation handler configured", decision.Reason),
		}, false, nil
	}

	o.cancelProgressSpeech()
	o.setHUD(constants.StateActing, "Confirm: "+decision.Reason)
	if err := o.speak(ctx, fmt.Sprintf("Confirmation required: %s. Please confirm.", decision.Reason)); err != nil && ctx.Err() != nil {
		return nil, false, ctx.Err()
	}

	confirmed, err := o.deps.ConfirmFunc(ctx, decision.Reason)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return &templates.HistoryStep{
			Step:    step,
			Action:  string(act.Action),
			Status:  act.Status,
			Thought: act.Thought,
			Error:   fmt.Sprintf("confirmation error: %v", err),
		}, false, nil
	}
	if !confirmed {
		return &templates.HistoryStep{
			Step:        step,
			Action:      string(act.Action),
			Status:      act.Status,
			Thought:     act.Thought,
			Observation: fmt.Sprintf("user denied confirmation: %s", decision.Reason),
		}, false, nil
	}

	return nil, true, nil
}

func (o *Orchestrator) finishInstruction(ctx context.Context, instruction string, act Action, statusMsg string, stepHistory []templates.HistoryStep, timer *observability.StageTimer) error {
	o.cancelProgressSpeech()
	if act.Action == constants.ActionRespond {
		timer.Start(constants.StageTTS)
		err := o.speak(ctx, act.Text)
		timer.Stop(constants.StageTTS)
		if err != nil {
			return err
		}
		if o.deps.OnSpeakDone != nil {
			o.deps.OnSpeakDone()
		}
		o.recordTurn(instruction, act.Text)
		o.saveEpisodicAsync(instruction, act.Text)
		o.autoDistillAsync(instruction, stepHistory)
		o.setHUD(constants.StateIdle, act.Text)
		return nil
	}
	o.recordTurn(instruction, statusMsg)
	o.saveEpisodicAsync(instruction, statusMsg)
	o.autoDistillAsync(instruction, stepHistory)
	o.setHUD(constants.StateIdle, statusMsg)
	return nil
}

func (o *Orchestrator) autoDistillAsync(instruction string, history []templates.HistoryStep) {
	if o.deps.SkillDistiller == nil || len(history) == 0 {
		return
	}
	distiller := o.deps.SkillDistiller
	copied := append([]templates.HistoryStep(nil), history...)
	o.saveWG.Add(1)
	go func() {
		defer o.saveWG.Done()
		timeout := time.Duration(constants.DefaultMemorySaveTimeoutSeconds) * time.Second
		distillCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		skill, distilled, err := distiller.AutoDistill(distillCtx, instruction, copied)
		if err != nil {
			if o.deps.Logger != nil {
				o.deps.Logger.Warn("skill auto-distill failed", "instruction", instruction, "error", err)
			}
			return
		}
		if distilled && o.deps.Logger != nil {
			o.deps.Logger.Info("skill auto-distilled", "slug", skill.Slug, "path", skill.Path)
		}
	}()
}

func (o *Orchestrator) logTurnTelemetry(instruction string, timer *observability.StageTimer, stepHistory *[]templates.HistoryStep) {
	if o.deps.Logger == nil {
		return
	}
	steps := 0
	if stepHistory != nil {
		steps = len(*stepHistory)
	}
	attrs := append([]slog.Attr{
		slog.String("instruction", instruction),
		slog.Int("steps", steps),
	}, timer.LogAttrs()...)
	o.deps.Logger.LogAttrs(context.Background(), slog.LevelInfo, "turn telemetry", attrs...)
}

func (o *Orchestrator) renderPrompt(ctx context.Context, step, maxSteps int, recalledMemories []string, stepHistory []templates.HistoryStep) (string, error) {
	a11ySummary := o.observeAccessibility(ctx)
	history := o.combinedHistory(stepHistory)

	sysPrompt, err := templates.RenderAgentSystemPrompt(templates.AgentSystemData{
		OS:           runtime.GOOS,
		Workdir:      o.currentWorkdir(),
		ActiveWindow: a11ySummary,
		Persona:      skills.PersonaPrompt(o.deps.Config.Agent.Persona),
		StepNumber:   step,
		MaxSteps:     maxSteps,
		Memories:     recalledMemories,
		MCPTools:     o.externalMCPTools(ctx),
		History:      history,
	})
	if err != nil {
		return "", fmt.Errorf("render system prompt: %w", err)
	}
	return sysPrompt, nil
}

func (o *Orchestrator) externalMCPTools(ctx context.Context) []string {
	if o.deps.MCPManager == nil {
		return nil
	}
	tools := o.deps.MCPManager.ListTools(ctx)
	if len(tools) == 0 {
		return nil
	}
	formatted := make([]string, 0, len(tools))
	for _, t := range tools {
		desc := strings.TrimSpace(t.Description)
		if desc == "" {
			formatted = append(formatted, fmt.Sprintf("%s/%s", t.Server, t.Name))
			continue
		}
		formatted = append(formatted, fmt.Sprintf("%s/%s: %s", t.Server, t.Name, desc))
	}
	return formatted
}

func (o *Orchestrator) recallMemories(ctx context.Context, instruction string) []string {
	if o.deps.Memory == nil || strings.TrimSpace(instruction) == "" {
		return nil
	}
	topK := o.deps.Config.Memory.TopK
	if topK <= 0 {
		topK = constants.DefaultMemoryTopK
	}
	maxDist := o.deps.Config.Memory.MaxDistance
	if maxDist <= 0 {
		maxDist = constants.DefaultMemoryMaxDistance
	}
	results, err := o.deps.Memory.Search(ctx, instruction, topK, maxDist)
	if err != nil || len(results) == 0 {
		return nil
	}
	summaries := make([]string, 0, len(results))
	for _, m := range results {
		if trimmed := strings.TrimSpace(m.Summary); trimmed != "" {
			summaries = append(summaries, trimmed)
		}
	}
	return summaries
}

func (o *Orchestrator) saveEpisodicAsync(instruction, outcome string) {
	if o.deps.Memory == nil {
		return
	}
	summary := formatEpisodicSummary(instruction, outcome)
	if summary == "" {
		return
	}
	store := o.deps.Memory
	o.saveWG.Add(1)
	go func() {
		defer o.saveWG.Done()
		timeout := time.Duration(constants.DefaultMemorySaveTimeoutSeconds) * time.Second
		saveCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_ = store.SaveEpisodic(saveCtx, summary, nil)
	}()
}

func formatEpisodicSummary(instruction, outcome string) string {
	req := strings.TrimSpace(instruction)
	res := strings.TrimSpace(outcome)
	if req == "" && res == "" {
		return ""
	}
	if res == "" {
		return req
	}
	if req == "" {
		return res
	}
	return fmt.Sprintf("Instruction: %s | Outcome: %s", req, res)
}

func (o *Orchestrator) observeAccessibility(ctx context.Context) string {
	if o.deps.Accessibility == nil {
		return ""
	}
	elements, err := o.deps.Accessibility.FocusedElements(ctx)
	if err != nil || len(elements) == 0 {
		return ""
	}
	parts := make([]string, 0, len(elements))
	for _, el := range elements {
		parts = append(parts, fmt.Sprintf("%s(%q@%d,%d)", el.Role, el.Name, el.X, el.Y))
	}
	return strings.Join(parts, ", ")
}

func (o *Orchestrator) currentWorkdir() string {
	if wp, ok := o.deps.Shell.(shell.WorkdirProvider); ok {
		return wp.Workdir()
	}
	return o.deps.Config.Agent.DefaultWorkdir
}

func (o *Orchestrator) effectiveMaxSteps() int {
	if o.deps.Config.Agent.MaxSteps > 0 {
		return o.deps.Config.Agent.MaxSteps
	}
	return constants.DefaultMaxSteps
}

func (o *Orchestrator) effectiveMemoryWindow() int {
	if o.deps.Config.Agent.MemoryWindow > 0 {
		return o.deps.Config.Agent.MemoryWindow
	}
	return constants.DefaultMemoryWindow
}

func (o *Orchestrator) combinedHistory(stepHistory []templates.HistoryStep) []templates.HistoryStep {
	o.mu.Lock()
	recent := append([]templates.HistoryStep(nil), o.turns...)
	o.mu.Unlock()
	return append(recent, stepHistory...)
}

func (o *Orchestrator) recordTurn(instruction, reply string) {
	window := o.effectiveMemoryWindow()
	o.mu.Lock()
	defer o.mu.Unlock()

	o.turns = append(o.turns, templates.HistoryStep{
		Step:        0,
		Action:      "user_turn",
		Thought:     instruction,
		Observation: reply,
	})
	if len(o.turns) > window {
		o.turns = append([]templates.HistoryStep(nil), o.turns[len(o.turns)-window:]...)
	}
}

func (o *Orchestrator) dispatch(ctx context.Context, act Action) (string, []byte, error) {
	switch act.Action {
	case constants.ActionShell:
		if o.deps.Shell == nil {
			return "", nil, fmt.Errorf("shell executor not configured")
		}
		out, err := o.deps.Shell.Run(ctx, act.Command)
		return shell.MaskSecrets(strings.TrimSpace(out)), nil, err
	case constants.ActionBrowserOpen:
		if o.deps.Browser == nil {
			return "", nil, fmt.Errorf("browser driver not configured")
		}
		return fmt.Sprintf("opened %s", act.URL), nil, o.deps.Browser.Open(ctx, act.URL)
	case constants.ActionBrowserClick:
		if o.deps.Browser == nil {
			return "", nil, fmt.Errorf("browser driver not configured")
		}
		return fmt.Sprintf("clicked %s", act.Selector), nil, o.deps.Browser.Click(ctx, act.Selector)
	case constants.ActionBrowserType:
		if o.deps.Browser == nil {
			return "", nil, fmt.Errorf("browser driver not configured")
		}
		return fmt.Sprintf("typed into %s", act.Selector), nil, o.deps.Browser.Type(ctx, act.Selector, act.Text)
	case constants.ActionClick:
		if o.deps.Input == nil {
			return "", nil, fmt.Errorf("input controller not configured")
		}
		return fmt.Sprintf("clicked (%d,%d)", act.X, act.Y), nil, o.deps.Input.Click(ctx, act.X, act.Y)
	case constants.ActionTypeText:
		if o.deps.Input == nil {
			return "", nil, fmt.Errorf("input controller not configured")
		}
		return "typed text", nil, o.deps.Input.TypeText(ctx, act.Text)
	case constants.ActionHotkey:
		if o.deps.Input == nil {
			return "", nil, fmt.Errorf("input controller not configured")
		}
		return fmt.Sprintf("pressed hotkey %v", act.Keys), nil, o.deps.Input.Hotkey(ctx, act.Keys...)
	case constants.ActionScroll:
		if o.deps.Input == nil {
			return "", nil, fmt.Errorf("input controller not configured")
		}
		return fmt.Sprintf("scrolled (%d,%d)", act.DX, act.DY), nil, o.deps.Input.Scroll(ctx, act.DX, act.DY)
	case constants.ActionObserveScreen:
		if o.deps.Screen == nil {
			return "", nil, fmt.Errorf("screen capturer not configured")
		}
		img, err := o.deps.Screen.CapturePNG(ctx)
		if err != nil {
			return "", nil, err
		}
		return "captured screen screenshot", img, nil
	case constants.ActionMCPTool:
		if o.deps.MCPManager == nil {
			return "", nil, fmt.Errorf("mcp manager not configured")
		}
		out, err := o.deps.MCPManager.CallTool(ctx, act.Server, act.Tool, act.Arguments)
		if err != nil {
			return "", nil, err
		}
		return shell.MaskSecrets(strings.TrimSpace(out)), nil, nil
	case constants.ActionWait:
		return o.waitStep(ctx)
	default:
		return "", nil, fmt.Errorf("unsupported action %q", act.Action)
	}
}

func (o *Orchestrator) waitStep(ctx context.Context) (string, []byte, error) {
	timer := time.NewTimer(time.Duration(constants.DefaultWaitActionMS) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return "", nil, ctx.Err()
	case <-timer.C:
		return "waited", nil, nil
	}
}

func (o *Orchestrator) settleUI(ctx context.Context, prevFrame []byte) {
	if o.deps.Screen == nil {
		return
	}
	poll := time.Duration(constants.DefaultUISettlePollMS) * time.Millisecond
	if prevFrame == nil {
		timer := time.NewTimer(poll)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		return
	}

	deadline := time.Now().Add(time.Duration(constants.DefaultUISettleTimeoutMS) * time.Millisecond)
	ticker := time.NewTicker(poll)
	defer ticker.Stop()

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			curr, err := o.deps.Screen.CapturePNG(ctx)
			if err == nil && o.deps.Screen.HasChanged(prevFrame, curr) {
				return
			}
		}
	}
}

func needsUISettle(action constants.ActionType) bool {
	switch action {
	case constants.ActionClick, constants.ActionBrowserOpen, constants.ActionBrowserClick, constants.ActionHotkey:
		return true
	default:
		return false
	}
}

func (o *Orchestrator) speakProgress(parentCtx context.Context, status string) {
	trimmed := strings.TrimSpace(status)
	if trimmed == "" || o.deps.Player == nil || o.deps.LLM == nil {
		return
	}

	o.mu.Lock()
	if o.speechCancel != nil {
		o.speechCancel()
	}
	speechCtx, speechCancel := context.WithCancel(parentCtx)
	o.speechCancel = speechCancel
	o.mu.Unlock()

	go func() {
		defer speechCancel()
		audioBytes, err := o.deps.LLM.Speak(speechCtx, trimmed, o.deps.Config.Audio.TTSModel, o.deps.Config.Audio.TTSVoice)
		if err != nil || speechCtx.Err() != nil {
			return
		}
		_ = o.deps.Player.Play(speechCtx, audioBytes)
	}()
}

func (o *Orchestrator) cancelProgressSpeech() {
	o.mu.Lock()
	speechCancel := o.speechCancel
	o.speechCancel = nil
	o.mu.Unlock()

	if speechCancel != nil {
		speechCancel()
	}
}

func (o *Orchestrator) speakError(ctx context.Context, err error) {
	o.cancelProgressSpeech()
	msg := fmt.Sprintf("Error: %v", err)
	o.setHUD(constants.StateIdle, msg)
	if o.deps.Player == nil || o.deps.LLM == nil || ctx.Err() != nil {
		return
	}
	audioBytes, speakErr := o.deps.LLM.Speak(ctx, "Sorry, an error occurred while executing that request.", o.deps.Config.Audio.TTSModel, o.deps.Config.Audio.TTSVoice)
	if speakErr != nil || ctx.Err() != nil {
		return
	}
	_ = o.deps.Player.Play(ctx, audioBytes)
}

func (o *Orchestrator) speak(ctx context.Context, text string) error {
	o.setHUD(constants.StateSpeaking, text)
	if o.deps.Player == nil || o.deps.LLM == nil || text == "" {
		return nil
	}
	start := time.Now()
	err := audio.SpeakStreamed(
		ctx,
		text,
		func(synthCtx context.Context, sentence string) ([]byte, error) {
			return o.deps.LLM.Speak(synthCtx, sentence, o.deps.Config.Audio.TTSModel, o.deps.Config.Audio.TTSVoice)
		},
		o.deps.Player.Play,
	)
	ttsMs := time.Since(start).Milliseconds()
	if err != nil {
		o.logWarn("react speak", "text_len", len(text), "tts_ms", ttsMs, "err", err)
		return err
	}
	o.logInfo("react speak", "text_len", len(text), "tts_ms", ttsMs, "err", nil)
	return nil
}

func (o *Orchestrator) logInfo(msg string, args ...any) {
	if o.deps.Logger != nil {
		o.deps.Logger.Info(msg, args...)
	}
}

func (o *Orchestrator) logWarn(msg string, args ...any) {
	if o.deps.Logger != nil {
		o.deps.Logger.Warn(msg, args...)
	}
}

func (o *Orchestrator) logError(msg string, args ...any) {
	if o.deps.Logger != nil {
		o.deps.Logger.Error(msg, args...)
	}
}

func (o *Orchestrator) setHUD(state constants.AgentState, msg string) {
	if o.deps.HUD != nil {
		o.deps.HUD.SetState(state, msg)
	}
}

func decodeActionJSON(raw string, out *Action) error {
	trimmed := strings.TrimSpace(raw)
	if start := strings.IndexByte(trimmed, '{'); start >= 0 {
		if end := strings.LastIndexByte(trimmed, '}'); end > start {
			trimmed = trimmed[start : end+1]
		}
	}
	return json.Unmarshal([]byte(trimmed), out)
}
