package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/audio"
	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/observability"
	"github.com/IlucielI/computer-voice-agent/internal/scheduler"
	"github.com/IlucielI/computer-voice-agent/internal/screen"
	"github.com/IlucielI/computer-voice-agent/internal/ui"
)

type mockLLM struct {
	mu          sync.Mutex
	speakCalls  int
	speakErr    error
	planStarted chan struct{}
	planOnce    sync.Once
}

func (m *mockLLM) Plan(ctx context.Context, _, _ string, _ []byte) (string, error) {
	if m.planStarted != nil {
		m.planOnce.Do(func() { close(m.planStarted) })
	}
	<-ctx.Done()
	return "", ctx.Err()
}

func (m *mockLLM) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	return "", nil
}

func (m *mockLLM) Speak(_ context.Context, _ string, _, _ string) ([]byte, error) {
	m.mu.Lock()
	m.speakCalls++
	err := m.speakErr
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return []byte("RIFFmockwav"), nil
}

type mockRecorder struct{}

func (mockRecorder) Stream(ctx context.Context) (<-chan []byte, error) {
	ch := make(chan []byte)
	go func() {
		<-ctx.Done()
		close(ch)
	}()
	return ch, nil
}

type mockPlayer struct {
	mu    sync.Mutex
	plays int
}

func (p *mockPlayer) Play(_ context.Context, _ []byte) error {
	p.mu.Lock()
	p.plays++
	p.mu.Unlock()
	return nil
}

type mockVAD struct{}

func (mockVAD) IsSpeech([]byte) bool { return false }

type mockScreen struct{}

func (mockScreen) CapturePNG(context.Context) ([]byte, error) { return nil, nil }
func (mockScreen) HasChanged(_, _ []byte) bool                { return false }

type mockA11y struct{}

func (mockA11y) FocusedElements(context.Context) ([]screen.Element, error) { return nil, nil }

type mockInput struct{}

func (mockInput) Click(context.Context, int, int) error   { return nil }
func (mockInput) TypeText(context.Context, string) error  { return nil }
func (mockInput) Hotkey(context.Context, ...string) error { return nil }
func (mockInput) Scroll(context.Context, int, int) error  { return nil }

type mockBrowser struct {
	closed atomic.Bool
}

func (b *mockBrowser) Open(context.Context, string) error         { return nil }
func (b *mockBrowser) Click(context.Context, string) error        { return nil }
func (b *mockBrowser) Type(context.Context, string, string) error { return nil }
func (b *mockBrowser) Close() error                               { b.closed.Store(true); return nil }

type mockShell struct{}

func (mockShell) Run(context.Context, string) (string, error) { return "", nil }

type mockPanicListener struct {
	mu      sync.Mutex
	onPanic func()
	onMute  func()
	ready   chan struct{}
}

func (l *mockPanicListener) Listen(ctx context.Context, onPanic func()) error {
	return l.ListenWithMute(ctx, onPanic, nil)
}

func (l *mockPanicListener) ListenWithMute(ctx context.Context, onPanic, onMute func()) error {
	l.mu.Lock()
	l.onPanic = onPanic
	l.onMute = onMute
	l.mu.Unlock()
	if l.ready != nil {
		close(l.ready)
	}
	<-ctx.Done()
	return ctx.Err()
}

type mockCloser struct {
	closed atomic.Bool
}

func (c *mockCloser) Close() error {
	c.closed.Store(true)
	return nil
}

func newTestRunnerDeps(t *testing.T, llmClient *mockLLM, panicListener *mockPanicListener, browserDriver *mockBrowser, closer *mockCloser) (Dependencies, *ui.ConsoleHUD) {
	t.Helper()
	cfg := config.Default()
	cfg.Audio.AckPhrases = []string{"Oke siap"}
	cfg.Observability.LogDir = t.TempDir()
	hud := ui.NewConsoleHUD(nil)

	return Dependencies{
		Config:      cfg,
		LockPath:    filepath.Join(t.TempDir(), "agent.lock"),
		AckCacheDir: filepath.Join(t.TempDir(), "tts"),
		LLM:         llmClient,
		Shell:       mockShell{},
		Browser:     browserDriver,
		Verifier:    audio.NewNoopSpeakerVerifier(),
		Platform: &PlatformIO{
			Screen:        mockScreen{},
			Accessibility: mockA11y{},
			Input:         mockInput{},
			PanicListener: panicListener,
			Recorder:      mockRecorder{},
			Player:        &mockPlayer{},
			VAD:           mockVAD{},
			HUD:           hud,
			Closers:       []io.Closer{closer},
		},
	}, hud
}

func TestRunner_MutePanicAndGracefulShutdown(t *testing.T) {
	planStarted := make(chan struct{})
	llmClient := &mockLLM{planStarted: planStarted}
	panicListener := &mockPanicListener{ready: make(chan struct{})}
	browserDriver := &mockBrowser{}
	platformCloser := &mockCloser{}

	deps, hud := newTestRunnerDeps(t, llmClient, panicListener, browserDriver, platformCloser)
	runner, err := NewRunner(deps)
	if err != nil {
		t.Fatalf("NewRunner failed: %v", err)
	}

	// Second runner on the same lock path must fail due to single-instance lock.
	dupDeps, _ := newTestRunnerDeps(t, llmClient, &mockPanicListener{}, &mockBrowser{}, &mockCloser{})
	dupDeps.LockPath = deps.LockPath
	if _, err := NewRunner(dupDeps); err == nil {
		t.Fatal("expected duplicate NewRunner on same lock path to fail")
	}

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- runner.Run(ctx)
	}()

	<-panicListener.ready

	// Verify Ctrl+Shift+M mute callback toggles pipeline + HUD mute state.
	panicListener.mu.Lock()
	onMute := panicListener.onMute
	onPanic := panicListener.onPanic
	panicListener.mu.Unlock()

	onMute()
	if !runner.IsMuted() || !runner.pipeline.IsMuted() || !hud.Snapshot().Muted {
		t.Fatal("expected runner, pipeline, and HUD to be muted after onMute")
	}
	onMute()
	if runner.IsMuted() || runner.pipeline.IsMuted() || hud.Snapshot().Muted {
		t.Fatal("expected runner, pipeline, and HUD to be unmuted after second onMute")
	}

	// Dispatch a command and verify Escape panic interrupt cancels it and resets HUD to StateIdle.
	runner.dispatchCommand(ctx, "open terminal")
	select {
	case <-planStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Orchestrator Plan to start")
	}

	onPanic()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hud.Snapshot().State == constants.StateIdle {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if snap := hud.Snapshot(); snap.State != constants.StateIdle || snap.Visible {
		t.Fatalf("expected HUD to return to hidden StateIdle after panic, got %+v", snap)
	}

	// Trigger graceful shutdown and verify all resources are closed cleanly.
	cancel()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("Runner.Run returned unexpected error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Runner.Run to shut down")
	}

	if !browserDriver.closed.Load() {
		t.Fatal("expected browser driver to be closed on shutdown")
	}
	if !platformCloser.closed.Load() {
		t.Fatal("expected platform closer to be closed on shutdown")
	}
}

func TestRunner_PrewarmAckCacheNonFatal(t *testing.T) {
	llmClient := &mockLLM{speakErr: errors.New("tts offline")}
	deps, _ := newTestRunnerDeps(t, llmClient, &mockPanicListener{}, &mockBrowser{}, &mockCloser{})

	runner, err := NewRunner(deps)
	if err != nil {
		t.Fatalf("NewRunner failed: %v", err)
	}
	defer func() { _ = runner.Close() }()

	// Must not panic or fail when TTS is offline.
	runner.prewarmAckCache(context.Background())

	llmClient.mu.Lock()
	calls := llmClient.speakCalls
	llmClient.mu.Unlock()
	if calls != 1 {
		t.Fatalf("expected 1 Speak prewarm attempt, got %d", calls)
	}

	// ImmediateAck should still fall back to local chime without error.
	runner.playImmediateAck(context.Background())
}

func TestRunner_SchedulerAndBackgroundTasksLifecycle(t *testing.T) {
	triggeredCh := make(chan string, 1)
	sched, err := scheduler.NewScheduler(
		":memory:",
		func(_ context.Context, job scheduler.Job) error {
			select {
			case triggeredCh <- job.Instruction:
			default:
			}
			return nil
		},
		scheduler.WithTickInterval(10*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	if _, err := sched.AddOneShot(context.Background(), "due-job", "check status", time.Now().Add(-time.Second)); err != nil {
		t.Fatalf("AddOneShot: %v", err)
	}

	llmClient := &mockLLM{}
	deps, _ := newTestRunnerDeps(t, llmClient, &mockPanicListener{}, &mockBrowser{}, &mockCloser{})
	deps.Scheduler = sched

	runner, err := NewRunner(deps)
	if err != nil {
		t.Fatalf("NewRunner failed: %v", err)
	}

	bgStarted := make(chan struct{})
	bgCanceled := make(chan struct{})
	runner.bgTasks.Spawn(context.Background(), "long-job", func(taskCtx context.Context) error {
		close(bgStarted)
		<-taskCtx.Done()
		close(bgCanceled)
		return taskCtx.Err()
	})

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- runner.Run(ctx)
	}()

	select {
	case got := <-triggeredCh:
		if got != "check status" {
			t.Fatalf("expected triggered instruction %q, got %q", "check status", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for scheduled job to trigger")
	}

	<-bgStarted
	cancel()

	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("Runner.Run returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Runner.Run shutdown")
	}

	select {
	case <-bgCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected background task to be canceled on shutdown")
	}

	if _, err := sched.ListJobs(context.Background()); err == nil {
		t.Fatal("expected scheduler DB to be closed on Runner shutdown")
	}
}

type doneLLM struct{}

func (d *doneLLM) Plan(_ context.Context, _, _ string, _ []byte) (string, error) {
	return `{"thought":"done","status":"Done","action":"done"}`, nil
}

func (d *doneLLM) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	return "", nil
}

func (d *doneLLM) Speak(_ context.Context, _, _, _ string) ([]byte, error) {
	return audio.SynthesizeChimeWAV(constants.EarconAck)
}

func TestRunner_StructuredLifecycleLogs(t *testing.T) {
	logDir := t.TempDir()
	logger, err := observability.NewLogger(config.ObservabilityConfig{
		LogLevel: "info",
		LogDir:   logDir,
	})
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}

	deps, _ := newTestRunnerDeps(t, &mockLLM{}, &mockPanicListener{}, &mockBrowser{}, &mockCloser{})
	deps.LLM = &doneLLM{}
	deps.Logger = logger

	runner, err := NewRunner(deps)
	if err != nil {
		t.Fatalf("NewRunner failed: %v", err)
	}

	runner.ToggleMute()
	runner.handleInterrupt()
	runner.prewarmAckCache(context.Background())
	runner.playImmediateAck(context.Background())
	runner.dispatchCommand(context.Background(), "say hello")
	runner.wg.Wait()
	_ = runner.Close()
	_ = logger.Close()

	raw, err := os.ReadFile(filepath.Join(logDir, constants.DefaultLogFile))
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	logText := string(raw)
	for _, want := range []string{
		`"msg":"subsystems ready"`,
		`"msg":"mute toggled"`,
		`"msg":"panic interrupt"`,
		`"msg":"prewarm ack cache"`,
		`"msg":"immediate ack"`,
		`"msg":"command dispatched"`,
		`"msg":"command completed"`,
		`"duration_ms":`,
	} {
		if !strings.Contains(logText, want) {
			t.Fatalf("expected %s in runner logs:\n%s", want, logText)
		}
	}
}
