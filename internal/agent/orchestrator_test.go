package agent_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/agent"
	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/mcpclient"
	"github.com/IlucielI/computer-voice-agent/internal/memory"
	"github.com/IlucielI/computer-voice-agent/internal/observability"
	"github.com/IlucielI/computer-voice-agent/internal/safety"
	"github.com/IlucielI/computer-voice-agent/internal/shell"
	"github.com/IlucielI/computer-voice-agent/internal/skills"
	"github.com/IlucielI/computer-voice-agent/internal/templates"
)

type planCall struct {
	sysPrompt  string
	userPrompt string
	screenshot []byte
}

type scriptedLLM struct {
	mu      sync.Mutex
	replies []string
	planErr error
	calls   []planCall
	speakFn func(ctx context.Context, text string) ([]byte, error)
}

func (s *scriptedLLM) Plan(_ context.Context, sysPrompt, userPrompt string, screenshot []byte) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, planCall{
		sysPrompt:  sysPrompt,
		userPrompt: userPrompt,
		screenshot: append([]byte(nil), screenshot...),
	})
	if s.planErr != nil {
		return "", s.planErr
	}
	idx := len(s.calls) - 1
	if idx >= len(s.replies) {
		return `{"thought":"done","status":"Done","action":"done"}`, nil
	}
	return s.replies[idx], nil
}

func (s *scriptedLLM) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	return "", nil
}

func (s *scriptedLLM) Speak(ctx context.Context, text, _, _ string) ([]byte, error) {
	if s.speakFn != nil {
		return s.speakFn(ctx, text)
	}
	return []byte("tts:" + text), nil
}

type stubScreen struct {
	mu           sync.Mutex
	captureCount int
	png          []byte
}

func (s *stubScreen) CapturePNG(_ context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.captureCount++
	return append([]byte(nil), s.png...), nil
}

func (s *stubScreen) HasChanged(_, _ []byte) bool {
	return true
}

type recordingHUD struct {
	mu     sync.Mutex
	states []constants.AgentState
	msgs   []string
}

func (h *recordingHUD) SetState(state constants.AgentState, message string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.states = append(h.states, state)
	h.msgs = append(h.msgs, message)
}

type blockingPlayer struct {
	mu          sync.Mutex
	played      []string
	startedCh   chan string
	canceledCh  chan string
	blockOnPlay bool
}

func (p *blockingPlayer) Play(ctx context.Context, audioBytes []byte) error {
	label := string(audioBytes)
	p.mu.Lock()
	p.played = append(p.played, label)
	p.mu.Unlock()

	if p.startedCh != nil {
		select {
		case p.startedCh <- label:
		default:
		}
	}

	if !p.blockOnPlay {
		return nil
	}

	<-ctx.Done()
	if p.canceledCh != nil {
		select {
		case p.canceledCh <- label:
		default:
		}
	}
	return ctx.Err()
}

func TestOrchestrator_MultiStepReActSelfCorrection(t *testing.T) {
	llmClient := &scriptedLLM{
		replies: []string{
			`{"thought":"try failing command","status":"Checking status","action":"shell","command":"false"}`,
			`{"thought":"recover with echo","status":"Running fallback","action":"shell","command":"echo recovered"}`,
			`{"thought":"task complete","status":"All done","action":"respond","text":"Completed successfully"}`,
		},
	}
	player := &blockingPlayer{}
	hud := &recordingHUD{}
	speakDone := false

	orch := agent.NewOrchestrator(agent.Deps{
		Config:      config.Default(),
		LLM:         llmClient,
		Player:      player,
		Shell:       shell.NewLocalExecutor(t.TempDir(), 5*time.Second),
		HUD:         hud,
		OnSpeakDone: func() { speakDone = true },
	})

	if err := orch.ExecuteInstruction(context.Background(), "check and recover"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(llmClient.calls) != 3 {
		t.Fatalf("expected 3 Plan calls, got %d", len(llmClient.calls))
	}
	if !strings.Contains(llmClient.calls[1].sysPrompt, "error=") {
		t.Errorf("expected step 2 prompt to include error observation, got:\n%s", llmClient.calls[1].sysPrompt)
	}
	if !strings.Contains(llmClient.calls[2].sysPrompt, `observation="recovered"`) {
		t.Errorf("expected step 3 prompt to include recovered observation, got:\n%s", llmClient.calls[2].sysPrompt)
	}
	if !speakDone {
		t.Error("expected OnSpeakDone callback to be invoked")
	}
}

func TestOrchestrator_LazyVision(t *testing.T) {
	t.Run("shell_to_respond_never_captures_screen", func(t *testing.T) {
		llmClient := &scriptedLLM{
			replies: []string{
				`{"thought":"run shell","status":"Running echo","action":"shell","command":"echo ok"}`,
				`{"thought":"done","status":"Done","action":"respond","text":"ok"}`,
			},
		}
		scr := &stubScreen{png: []byte("fake-png")}
		orch := agent.NewOrchestrator(agent.Deps{
			Config: config.Default(),
			LLM:    llmClient,
			Screen: scr,
			Shell:  shell.NewLocalExecutor(t.TempDir(), 5*time.Second),
		})

		if err := orch.ExecuteInstruction(context.Background(), "run echo"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if scr.captureCount != 0 {
			t.Fatalf("expected 0 screen captures for shell->respond, got %d", scr.captureCount)
		}
		for i, call := range llmClient.calls {
			if call.screenshot != nil {
				t.Errorf("step %d expected nil screenshot, got %d bytes", i+1, len(call.screenshot))
			}
		}
	})

	t.Run("observe_screen_attaches_screenshot_to_next_plan", func(t *testing.T) {
		wantPNG := []byte("png-bytes-123")
		llmClient := &scriptedLLM{
			replies: []string{
				`{"thought":"need screen","status":"Looking at screen","action":"observe_screen"}`,
				`{"thought":"saw screen","status":"Done","action":"respond","text":"I see the screen"}`,
			},
		}
		scr := &stubScreen{png: wantPNG}
		orch := agent.NewOrchestrator(agent.Deps{
			Config: config.Default(),
			LLM:    llmClient,
			Screen: scr,
		})

		if err := orch.ExecuteInstruction(context.Background(), "what is on screen"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if scr.captureCount != 1 {
			t.Fatalf("expected 1 screen capture, got %d", scr.captureCount)
		}
		if len(llmClient.calls) != 2 {
			t.Fatalf("expected 2 Plan calls, got %d", len(llmClient.calls))
		}
		if llmClient.calls[0].screenshot != nil {
			t.Errorf("step 1 should not include screenshot")
		}
		if !bytes.Equal(llmClient.calls[1].screenshot, wantPNG) {
			t.Errorf("step 2 expected screenshot %q, got %q", wantPNG, llmClient.calls[1].screenshot)
		}
	})
}

func TestOrchestrator_LatestWinsProgressSpeechAndInterrupt(t *testing.T) {
	player := &blockingPlayer{
		startedCh:   make(chan string, 4),
		canceledCh:  make(chan string, 4),
		blockOnPlay: true,
	}

	step1Started := make(chan struct{})
	step2Ready := make(chan struct{})

	llmClient := &scriptedLLM{
		replies: []string{
			`{"thought":"step 1","status":"Step one","action":"wait"}`,
			`{"thought":"step 2","status":"Step two","action":"wait"}`,
			`{"thought":"done","status":"Done","action":"done"}`,
		},
	}

	orch := agent.NewOrchestrator(agent.Deps{
		Config: config.Default(),
		LLM:    llmClient,
		Player: player,
	})

	errCh := make(chan error, 1)
	go func() {
		errCh <- orch.ExecuteInstruction(context.Background(), "multi step progress")
	}()

	// Wait for step 1 progress speech to start playing.
	select {
	case label := <-player.startedCh:
		if label != "tts:Step one" {
			t.Fatalf("expected first speech tts:Step one, got %q", label)
		}
		close(step1Started)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for step 1 progress speech")
	}

	// Step 2 progress speech should cancel step 1's speech context.
	select {
	case canceled := <-player.canceledCh:
		if canceled != "tts:Step one" {
			t.Fatalf("expected tts:Step one to be canceled, got %q", canceled)
		}
		close(step2Ready)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for step 1 speech cancellation")
	}

	<-step1Started
	<-step2Ready

	// Now call Interrupt() while step 2 is active and verify immediate cancellation.
	orch.Interrupt()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled after Interrupt, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ExecuteInstruction to abort on Interrupt")
	}
}

func TestOrchestrator_SpokenErrorRecovery(t *testing.T) {
	llmClient := &scriptedLLM{
		planErr: errors.New("upstream unavailable"),
	}
	player := &blockingPlayer{}
	hud := &recordingHUD{}

	orch := agent.NewOrchestrator(agent.Deps{
		Config: config.Default(),
		LLM:    llmClient,
		Player: player,
		HUD:    hud,
	})

	err := orch.ExecuteInstruction(context.Background(), "do something")
	if err == nil {
		t.Fatal("expected error when Plan fails")
	}
	if len(player.played) == 0 {
		t.Fatal("expected spoken error recovery via Player.Play")
	}
}

func TestOrchestrator_InterruptDoesNotPanic(t *testing.T) {
	orch := agent.NewOrchestrator(agent.Deps{Config: config.Default()})
	orch.Interrupt()
}

type recordingShell struct {
	mu       sync.Mutex
	commands []string
}

func (s *recordingShell) Run(_ context.Context, command string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = append(s.commands, command)
	return "ok", nil
}

func TestOrchestrator_SafetyPolicyConfirmDeniedFeedsObservation(t *testing.T) {
	llmClient := &scriptedLLM{
		replies: []string{
			`{"thought":"clean up","status":"Deleting files","action":"shell","command":"rm -rf /tmp/demo"}`,
			`{"thought":"aborted","status":"Done","action":"respond","text":"Cancelled deletion as requested."}`,
		},
	}
	sh := &recordingShell{}
	player := &blockingPlayer{}

	var confirmReason string
	orch := agent.NewOrchestrator(agent.Deps{
		Config:       config.Default(),
		LLM:          llmClient,
		Shell:        sh,
		Player:       player,
		SafetyPolicy: safety.NewPolicy(constants.SafetyModeTieredConfirm),
		ConfirmFunc: func(_ context.Context, reason string) (bool, error) {
			confirmReason = reason
			return false, nil
		},
	})

	if err := orch.ExecuteInstruction(context.Background(), "delete /tmp/demo"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if confirmReason == "" {
		t.Fatal("expected ConfirmFunc to be called with reason")
	}
	if len(sh.commands) != 0 {
		t.Fatalf("expected shell command to be aborted, got %v", sh.commands)
	}
	if len(llmClient.calls) < 2 {
		t.Fatalf("expected at least 2 LLM calls, got %d", len(llmClient.calls))
	}
	if !strings.Contains(llmClient.calls[1].sysPrompt, "user denied confirmation") {
		t.Fatalf("expected denial observation in step 2 prompt, got:\n%s", llmClient.calls[1].sysPrompt)
	}
}

func TestOrchestrator_SafetyPolicyConfirmApprovedExecutes(t *testing.T) {
	llmClient := &scriptedLLM{
		replies: []string{
			`{"thought":"clean up","status":"Deleting files","action":"shell","command":"rm -rf /tmp/demo"}`,
			`{"thought":"done","status":"Done","action":"respond","text":"Deleted."}`,
		},
	}
	sh := &recordingShell{}

	orch := agent.NewOrchestrator(agent.Deps{
		Config:       config.Default(),
		LLM:          llmClient,
		Shell:        sh,
		SafetyPolicy: safety.NewPolicy(constants.SafetyModeTieredConfirm),
		ConfirmFunc: func(_ context.Context, _ string) (bool, error) {
			return true, nil
		},
	})

	if err := orch.ExecuteInstruction(context.Background(), "delete /tmp/demo"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sh.commands) != 1 || sh.commands[0] != "rm -rf /tmp/demo" {
		t.Fatalf("expected shell command to execute after approval, got %v", sh.commands)
	}
}

type stubMemoryStore struct {
	recalled []memory.EpisodicMemory
	savedCh  chan string
}

func (s *stubMemoryStore) SaveEpisodic(_ context.Context, summary string, _ []string) error {
	if s.savedCh != nil {
		select {
		case s.savedCh <- summary:
		default:
		}
	}
	return nil
}

func (s *stubMemoryStore) Search(_ context.Context, _ string, _ int, _ float64) ([]memory.EpisodicMemory, error) {
	return s.recalled, nil
}

func (s *stubMemoryStore) Clear(_ context.Context) error { return nil }
func (s *stubMemoryStore) Close() error                  { return nil }

func TestOrchestrator_VectorMemoryRecallAndAsyncSave(t *testing.T) {
	llmClient := &scriptedLLM{
		replies: []string{
			`{"thought":"answer using memory","status":"Done","action":"respond","text":"Opened your dark theme project."}`,
		},
	}
	memStore := &stubMemoryStore{
		recalled: []memory.EpisodicMemory{
			{Summary: "User prefers dark theme in VSCode", Distance: 0.12},
		},
		savedCh: make(chan string, 1),
	}

	orch := agent.NewOrchestrator(agent.Deps{
		Config: config.Default(),
		LLM:    llmClient,
		Player: &blockingPlayer{},
		Memory: memStore,
	})

	if err := orch.ExecuteInstruction(context.Background(), "open my editor"); err != nil {
		t.Fatalf("ExecuteInstruction: %v", err)
	}

	if len(llmClient.calls) != 1 {
		t.Fatalf("expected 1 Plan call, got %d", len(llmClient.calls))
	}
	if !strings.Contains(llmClient.calls[0].sysPrompt, "User prefers dark theme in VSCode") {
		t.Errorf("expected recalled memory in system prompt, got:\n%s", llmClient.calls[0].sysPrompt)
	}

	select {
	case saved := <-memStore.savedCh:
		if !strings.Contains(saved, "open my editor") || !strings.Contains(saved, "Opened your dark theme project.") {
			t.Errorf("unexpected async saved episodic summary: %q", saved)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async SaveEpisodic")
	}
	orch.Wait()
}

type stubMCPCaller struct {
	tools      []mcpclient.ToolDef
	lastServer string
	lastTool   string
	lastArgs   string
	result     string
	err        error
}

func (s *stubMCPCaller) ListTools(_ context.Context) []mcpclient.ToolDef {
	return s.tools
}

func (s *stubMCPCaller) CallTool(_ context.Context, serverName, toolName, argsJSON string) (string, error) {
	s.lastServer = serverName
	s.lastTool = toolName
	s.lastArgs = argsJSON
	return s.result, s.err
}

func TestOrchestrator_ExternalMCPToolInvocation(t *testing.T) {
	llmClient := &scriptedLLM{
		replies: []string{
			`{"thought":"use github mcp tool","status":"Checking issues","action":"mcp_tool","server":"github","tool":"list_issues","arguments":"{\"repo\":\"cva\"}"}`,
			`{"thought":"report issues","status":"Done","action":"respond","text":"There is 1 open issue."}`,
		},
	}
	mcpCaller := &stubMCPCaller{
		tools: []mcpclient.ToolDef{
			{Server: "github", Name: "list_issues", Description: "List open GitHub issues"},
		},
		result: "issue #42: add mcp support",
	}

	orch := agent.NewOrchestrator(agent.Deps{
		Config:     config.Default(),
		LLM:        llmClient,
		Player:     &blockingPlayer{},
		MCPManager: mcpCaller,
	})

	if err := orch.ExecuteInstruction(context.Background(), "check open issues"); err != nil {
		t.Fatalf("ExecuteInstruction: %v", err)
	}

	if mcpCaller.lastServer != "github" || mcpCaller.lastTool != "list_issues" {
		t.Fatalf("unexpected mcp call: server=%q tool=%q", mcpCaller.lastServer, mcpCaller.lastTool)
	}
	if len(llmClient.calls) != 2 {
		t.Fatalf("expected 2 Plan calls, got %d", len(llmClient.calls))
	}
	if !strings.Contains(llmClient.calls[0].sysPrompt, "github/list_issues: List open GitHub issues") {
		t.Errorf("expected MCP tool in system prompt, got:\n%s", llmClient.calls[0].sysPrompt)
	}
	if !strings.Contains(llmClient.calls[1].sysPrompt, "issue #42: add mcp support") {
		t.Errorf("expected MCP tool observation in step 2 prompt, got:\n%s", llmClient.calls[1].sysPrompt)
	}
}

type stubSkillDistiller struct {
	calledCh    chan []templates.HistoryStep
	instruction string
	mu          sync.Mutex
}

func (s *stubSkillDistiller) AutoDistill(_ context.Context, instruction string, history []templates.HistoryStep) (skills.Skill, bool, error) {
	s.mu.Lock()
	s.instruction = instruction
	s.mu.Unlock()
	copied := append([]templates.HistoryStep(nil), history...)
	select {
	case s.calledCh <- copied:
	default:
	}
	return skills.Skill{Slug: "test-skill", Path: "/tmp/test-skill/SKILL.md"}, true, nil
}

func TestOrchestrator_AutoDistillAsyncAndTelemetry(t *testing.T) {
	llmClient := &scriptedLLM{
		replies: []string{
			`{"thought":"step 1","status":"Step 1","action":"shell","command":"echo 1"}`,
			`{"thought":"step 2","status":"Step 2","action":"shell","command":"echo 2"}`,
			`{"thought":"step 3","status":"Step 3","action":"shell","command":"echo 3"}`,
			`{"thought":"step 4","status":"Step 4","action":"shell","command":"echo 4"}`,
			`{"thought":"done","status":"Done","action":"respond","text":"All 4 steps finished."}`,
		},
	}

	logDir := t.TempDir()
	logger, err := observability.NewLogger(config.ObservabilityConfig{
		LogLevel: "info",
		LogDir:   logDir,
	})
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	defer func() { _ = logger.Close() }()

	distiller := &stubSkillDistiller{
		calledCh: make(chan []templates.HistoryStep, 1),
	}

	orch := agent.NewOrchestrator(agent.Deps{
		Config:         config.Default(),
		LLM:            llmClient,
		Player:         &blockingPlayer{},
		Shell:          shell.NewLocalExecutor(t.TempDir(), 5*time.Second),
		SkillDistiller: distiller,
		Logger:         logger,
	})

	if err := orch.ExecuteInstruction(context.Background(), "run four-step workflow"); err != nil {
		t.Fatalf("ExecuteInstruction: %v", err)
	}

	select {
	case hist := <-distiller.calledCh:
		if len(hist) != 4 {
			t.Fatalf("expected 4 history steps passed to AutoDistill, got %d", len(hist))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async AutoDistill")
	}

	orch.Wait()

	distiller.mu.Lock()
	gotInstruction := distiller.instruction
	distiller.mu.Unlock()
	if gotInstruction != "run four-step workflow" {
		t.Fatalf("unexpected distilled instruction %q", gotInstruction)
	}
}

func TestOrchestrator_StructuredStepLogs(t *testing.T) {
	llmClient := &scriptedLLM{
		replies: []string{
			"not-json",
			`{"thought":"run shell","status":"Running echo","action":"shell","command":"echo hi"}`,
			`{"thought":"done","status":"Done","action":"respond","text":"Finished."}`,
		},
	}

	logDir := t.TempDir()
	logger, err := observability.NewLogger(config.ObservabilityConfig{
		LogLevel: "info",
		LogDir:   logDir,
	})
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}

	orch := agent.NewOrchestrator(agent.Deps{
		Config: config.Default(),
		LLM:    llmClient,
		Player: &blockingPlayer{},
		Shell:  shell.NewLocalExecutor(t.TempDir(), 5*time.Second),
		Logger: logger,
	})

	if err := orch.ExecuteInstruction(context.Background(), "say hi"); err != nil {
		t.Fatalf("ExecuteInstruction: %v", err)
	}
	orch.Wait()
	_ = logger.Close()

	raw, err := os.ReadFile(filepath.Join(logDir, constants.DefaultLogFile))
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	logText := string(raw)
	for _, want := range []string{
		`"msg":"react decode error"`,
		`"msg":"react step plan"`,
		`"max_steps":`,
		`"has_screenshot":`,
		`"plan_ms":`,
		`"msg":"react step act"`,
		`"act_ms":`,
		`"obs_len":`,
		`"msg":"react speak"`,
		`"text_len":`,
		`"tts_ms":`,
	} {
		if !strings.Contains(logText, want) {
			t.Fatalf("expected %s in orchestrator logs:\n%s", want, logText)
		}
	}
}
