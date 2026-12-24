// Package app wires all subsystems into the desktop voice agent lifecycle.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/agent"
	"github.com/IlucielI/computer-voice-agent/internal/audio"
	"github.com/IlucielI/computer-voice-agent/internal/browser"
	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/input"
	"github.com/IlucielI/computer-voice-agent/internal/llm"
	"github.com/IlucielI/computer-voice-agent/internal/mcpclient"
	"github.com/IlucielI/computer-voice-agent/internal/memory"
	"github.com/IlucielI/computer-voice-agent/internal/observability"
	"github.com/IlucielI/computer-voice-agent/internal/pkg/lockfile"
	"github.com/IlucielI/computer-voice-agent/internal/safety"
	"github.com/IlucielI/computer-voice-agent/internal/scheduler"
	"github.com/IlucielI/computer-voice-agent/internal/screen"
	"github.com/IlucielI/computer-voice-agent/internal/shell"
	"github.com/IlucielI/computer-voice-agent/internal/skills"
	"github.com/IlucielI/computer-voice-agent/internal/ui"
)

const ackPrewarmTimeout = 5 * time.Second

// MuteAwarePanicListener extends input.PanicListener with a mute-toggle hotkey callback.
type MuteAwarePanicListener interface {
	ListenWithMute(ctx context.Context, onPanic, onMute func()) error
}

// RunnableHUD is an optional interface for HUD implementations that own an event loop.
type RunnableHUD interface {
	ui.HUD
	Run(ctx context.Context) error
}

// PlatformIO bundles OS-specific screen, input, audio, and UI implementations.
type PlatformIO struct {
	Screen        screen.Capturer
	Accessibility screen.AccessibilityReader
	Input         input.Controller
	PanicListener input.PanicListener
	Recorder      audio.Recorder
	Player        audio.Player
	VAD           audio.VAD
	HUD           ui.HUD
	Closers       []io.Closer
}

// Dependencies configures Runner; nil fields are initialized with production implementations.
type Dependencies struct {
	Config      config.Config
	LockPath    string
	AckCacheDir string
	LLM         llm.Client
	Shell       shell.Executor
	Browser     browser.Driver
	Memory      memory.Store
	MCPManager  agent.ExternalToolCaller
	Skills      *skills.Manager
	Scheduler   *scheduler.Scheduler
	Logger      *observability.Logger
	ConfirmFunc func(ctx context.Context, reason string) (bool, error)
	Verifier    audio.SpeakerVerifier
	Platform    *PlatformIO
}

// Runner owns the full lifecycle of the desktop voice agent.
type Runner struct {
	cfg           config.Config
	lock          *lockfile.Lock
	orch          *agent.Orchestrator
	bgTasks       *agent.BackgroundTaskManager
	scheduler     *scheduler.Scheduler
	pipeline      *audio.VoicePipeline
	panicListener input.PanicListener
	hud           ui.HUD
	ackCache      *audio.AckCache
	player        audio.Player
	llmClient     llm.Client
	logger        *observability.Logger
	closers       []io.Closer

	mu        sync.Mutex
	muted     bool
	closed    bool
	cancelRun context.CancelFunc
	wg        sync.WaitGroup
}

// NewRunner wires all subsystems, acquires the single-instance lock, and returns a ready Runner.
func NewRunner(deps Dependencies) (*Runner, error) {
	lock, err := acquireRunnerLock(deps.LockPath)
	if err != nil {
		return nil, err
	}

	var closers []io.Closer
	cleanupOnErr := func() {
		closeAll(closers)
		_ = lock.Release()
	}

	logger := deps.Logger
	if logger == nil {
		if l, logErr := observability.NewLogger(deps.Config.Observability); logErr == nil {
			logger = l
			closers = append(closers, l)
		}
	}

	llmClient, err := resolveLLMClient(deps, logger)
	if err != nil {
		cleanupOnErr()
		return nil, err
	}

	shellExec := resolveShellExecutor(deps)
	browserDriver := resolveBrowserDriver(deps)
	if c, ok := browserDriver.(io.Closer); ok {
		closers = append(closers, c)
	}

	memStore, err := resolveMemoryStore(deps, llmClient)
	if err != nil {
		cleanupOnErr()
		return nil, err
	}
	if memStore != nil && deps.Memory == nil {
		closers = append(closers, memStore)
	}

	mcpManager, err := resolveMCPManager(deps)
	if err != nil {
		cleanupOnErr()
		return nil, err
	}
	if c, ok := mcpManager.(io.Closer); ok && deps.MCPManager == nil {
		closers = append(closers, c)
	}

	ackCache, err := resolveAckCache(deps.AckCacheDir)
	if err != nil {
		cleanupOnErr()
		return nil, err
	}

	r := &Runner{
		cfg:       deps.Config,
		lock:      lock,
		ackCache:  ackCache,
		llmClient: llmClient,
		logger:    logger,
	}

	if deps.Platform == nil {
		if aecActive, aecErr := audio.EnsurePulseAEC(context.Background()); aecErr != nil {
			r.logWarn("pulse aec unavailable", "err", aecErr)
		} else if aecActive {
			r.logInfo("pulse aec enabled", "method", "webrtc")
		}
	}

	sched, err := resolveScheduler(deps, func(triggerCtx context.Context, job scheduler.Job) error {
		r.dispatchCommand(triggerCtx, job.Instruction)
		return nil
	})
	if err != nil {
		cleanupOnErr()
		return nil, err
	}
	if sched != nil {
		r.scheduler = sched
		closers = append(closers, sched)
	}

	platform, err := resolvePlatform(deps, r.ToggleMute, r.requestShutdown)
	if err != nil {
		cleanupOnErr()
		return nil, err
	}
	closers = append(closers, platform.Closers...)
	r.closers = closers
	r.panicListener = platform.PanicListener
	r.hud = platform.HUD
	r.player = platform.Player
	r.bgTasks = agent.NewBackgroundTaskManager(&hudSync{runner: r}, r.notifyBackgroundTTS)

	verifier, err := resolveSpeakerVerifier(deps)
	if err != nil {
		_ = r.Close()
		return nil, err
	}

	pipeline, err := audio.NewVoicePipeline(audio.VoicePipelineConfig{
		Audio:         deps.Config.Audio,
		Recorder:      platform.Recorder,
		Player:        platform.Player,
		VAD:           platform.VAD,
		Verifier:      verifier,
		Transcriber:   llmClient,
		OnCommand:     r.dispatchCommand,
		OnInterrupt:   r.handleInterrupt,
		OnStateChange: r.onPipelineStateChange,
		OnDebugLog: func(msg string, args ...any) {
			if logger != nil {
				logger.Info(msg, args...)
			}
		},
	})
	if err != nil {
		_ = r.Close()
		return nil, err
	}
	r.pipeline = pipeline

	skillsMgr := deps.Skills
	if skillsMgr == nil {
		skillsMgr = skills.NewManager(constants.DefaultSkillsDir, llmClient, memStore)
	}

	r.orch = agent.NewOrchestrator(agent.Deps{
		Config:         deps.Config,
		LLM:            llmClient,
		Player:         platform.Player,
		Screen:         platform.Screen,
		Accessibility:  platform.Accessibility,
		Input:          platform.Input,
		Browser:        browserDriver,
		Shell:          shellExec,
		Memory:         memStore,
		MCPManager:     mcpManager,
		SkillDistiller: skillsMgr,
		Logger:         logger,
		HUD:            &hudSync{runner: r},
		SafetyPolicy:   safety.NewPolicy(deps.Config.Agent.SafetyMode),
		ConfirmFunc:    deps.ConfirmFunc,
		ImmediateAck:   r.playImmediateAck,
		OnSpeakDone:    func() { r.pipeline.OpenFollowUpWindow() },
	})

	enabledMCP := 0
	for _, srv := range deps.Config.MCPServers {
		if srv.Enabled {
			enabledMCP++
		}
	}
	r.logInfo("subsystems ready",
		"model", deps.Config.LLM.Model,
		"vision_model", deps.Config.LLM.VisionModel,
		"stt_model", deps.Config.Audio.STTModel,
		"tts_model", deps.Config.Audio.TTSModel,
		"memory_enabled", memStore != nil,
		"scheduler_enabled", sched != nil,
		"speaker_verification", deps.Config.Audio.SpeakerVerification.Enabled,
		"mcp_servers", enabledMCP,
	)

	return r, nil
}

func resolveMemoryStore(deps Dependencies, llmClient llm.Client) (memory.Store, error) {
	if deps.Memory != nil {
		return deps.Memory, nil
	}
	if !deps.Config.Memory.Enabled {
		return nil, nil
	}
	embedder, ok := llmClient.(llm.Embedder)
	if !ok || embedder == nil {
		return nil, fmt.Errorf("memory enabled but llm client does not implement Embedder")
	}
	return memory.NewSQLiteStore(deps.Config.Memory.DBPath, embedder)
}

func resolveMCPManager(deps Dependencies) (agent.ExternalToolCaller, error) {
	if deps.MCPManager != nil {
		return deps.MCPManager, nil
	}
	hasEnabled := false
	for _, srv := range deps.Config.MCPServers {
		if srv.Enabled {
			hasEnabled = true
			break
		}
	}
	if !hasEnabled {
		return nil, nil
	}

	mgr := mcpclient.NewManager()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(constants.DefaultMCPCallTimeoutSeconds)*time.Second)
	defer cancel()
	if err := mgr.Start(ctx, deps.Config.MCPServers); err != nil {
		return nil, fmt.Errorf("start mcp client manager: %w", err)
	}
	return mgr, nil
}

// Run starts the voice pipeline, global hotkey listener, and HUD until ctx is canceled or a fatal error occurs.
func (r *Runner) Run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	r.cancelRun = cancel
	r.mu.Unlock()
	defer cancel()

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.prewarmAckCache(runCtx)
	}()

	errCh := make(chan error, 4)
	r.startWorker(errCh, func() error {
		return r.pipeline.Run(runCtx)
	})
	if r.panicListener != nil {
		r.startWorker(errCh, func() error {
			return r.runPanicListener(runCtx)
		})
	}
	if r.scheduler != nil {
		r.startWorker(errCh, func() error {
			return r.scheduler.Run(runCtx)
		})
	}

	var runErr error
	if rh, ok := r.hud.(RunnableHUD); ok {
		doneWatch := make(chan struct{})
		go func() {
			select {
			case <-runCtx.Done():
			case err := <-errCh:
				if err != nil && !errors.Is(err, context.Canceled) {
					r.mu.Lock()
					if runErr == nil {
						runErr = err
					}
					r.mu.Unlock()
				}
				cancel()
			case <-doneWatch:
			}
		}()

		if err := rh.Run(runCtx); err != nil && !errors.Is(err, context.Canceled) {
			r.mu.Lock()
			if runErr == nil {
				runErr = err
			}
			r.mu.Unlock()
		}
		close(doneWatch)
		cancel()
	} else {
		select {
		case <-runCtx.Done():
		case err := <-errCh:
			if err != nil && !errors.Is(err, context.Canceled) {
				runErr = err
			}
			cancel()
		}
	}

	r.wg.Wait()
	if r.orch != nil {
		r.orch.Wait()
	}
	closeErr := r.Close()
	r.mu.Lock()
	finalErr := runErr
	r.mu.Unlock()
	if finalErr != nil {
		return finalErr
	}
	return closeErr
}

// ToggleMute flips microphone mute state across the voice pipeline and HUD.
func (r *Runner) ToggleMute() {
	r.mu.Lock()
	r.muted = !r.muted
	muted := r.muted
	r.mu.Unlock()

	r.logInfo("mute toggled", "muted", muted)
	if r.pipeline != nil {
		r.pipeline.SetMuted(muted)
	}
	if ms, ok := r.hud.(ui.MutedSetter); ok {
		ms.SetMuted(muted)
	}
}

// IsMuted reports whether microphone capture is currently muted.
func (r *Runner) IsMuted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.muted
}

// Close releases all platform resources and the single-instance lockfile.
func (r *Runner) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	closers := r.closers
	lock := r.lock
	bgTasks := r.bgTasks
	r.mu.Unlock()

	if bgTasks != nil {
		bgTasks.CancelAll()
		bgTasks.Wait()
	}

	errs := closeAll(closers)
	if lock != nil {
		if err := lock.Release(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (r *Runner) startWorker(errCh chan<- error, fn func() error) {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		err := fn()
		select {
		case errCh <- err:
		default:
		}
	}()
}

func (r *Runner) runPanicListener(ctx context.Context) error {
	if ml, ok := r.panicListener.(MuteAwarePanicListener); ok {
		return ml.ListenWithMute(ctx, r.handleInterrupt, r.ToggleMute)
	}
	return r.panicListener.Listen(ctx, r.handleInterrupt)
}

func (r *Runner) requestShutdown() {
	r.mu.Lock()
	cancel := r.cancelRun
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *Runner) dispatchCommand(ctx context.Context, command string) {
	r.logInfo("command dispatched", "command_len", len(command))
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		start := time.Now()
		err := r.orch.ExecuteInstruction(ctx, command)
		durationMs := time.Since(start).Milliseconds()
		if err != nil {
			r.logError("command failed", "duration_ms", durationMs, "err", err)
			return
		}
		r.logInfo("command completed", "duration_ms", durationMs)
	}()
}

func (r *Runner) handleInterrupt() {
	r.logWarn("panic interrupt")
	if r.orch != nil {
		r.orch.Interrupt()
	}
	if r.bgTasks != nil {
		r.bgTasks.CancelAll()
	}
}

func (r *Runner) notifyBackgroundTTS(ctx context.Context, text string) {
	if r.player == nil || r.llmClient == nil || text == "" || ctx.Err() != nil {
		return
	}
	audioBytes, err := r.llmClient.Speak(ctx, text, r.cfg.Audio.TTSModel, r.cfg.Audio.TTSVoice)
	if err != nil || ctx.Err() != nil {
		return
	}
	_ = r.player.Play(ctx, audioBytes)
}

func (r *Runner) onPipelineStateChange(state constants.AgentState) {
	if r.hud == nil {
		return
	}
	msg := ""
	if state == constants.StateListening {
		msg = constants.HUDStatusListening
	}
	r.hud.SetState(state, msg)
}

func (r *Runner) prewarmAckCache(ctx context.Context) {
	if r.ackCache == nil || r.llmClient == nil {
		return
	}
	warmed := 0
	cached := 0
	failed := 0
	for _, phrase := range r.cfg.Audio.AckPhrases {
		if ctx.Err() != nil {
			return
		}
		if phrase == "" {
			continue
		}
		_, found, err := r.ackCache.Get(r.cfg.Audio.TTSModel, r.cfg.Audio.TTSVoice, r.cfg.Audio.TTSFormat, phrase)
		if err == nil && found {
			cached++
			continue
		}

		warmCtx, cancel := context.WithTimeout(ctx, ackPrewarmTimeout)
		audioBytes, speakErr := r.llmClient.Speak(warmCtx, phrase, r.cfg.Audio.TTSModel, r.cfg.Audio.TTSVoice)
		cancel()
		if speakErr != nil || len(audioBytes) == 0 {
			failed++
			continue
		}
		if putErr := r.ackCache.Put(r.cfg.Audio.TTSModel, r.cfg.Audio.TTSVoice, r.cfg.Audio.TTSFormat, phrase, audioBytes); putErr == nil {
			warmed++
		}
	}
	r.logInfo("prewarm ack cache", "warmed", warmed, "cached", cached, "failed", failed)
}

func (r *Runner) playImmediateAck(ctx context.Context) {
	if r.player == nil || ctx.Err() != nil {
		return
	}
	if r.ackCache != nil {
		for _, phrase := range r.cfg.Audio.AckPhrases {
			if phrase == "" {
				continue
			}
			data, found, err := r.ackCache.Get(r.cfg.Audio.TTSModel, r.cfg.Audio.TTSVoice, r.cfg.Audio.TTSFormat, phrase)
			if err == nil && found && len(data) > 0 {
				r.logInfo("immediate ack", "source", "cache")
				_ = r.player.Play(ctx, data)
				return
			}
		}
	}

	chime, err := audio.SynthesizeChimeWAV(constants.EarconAck)
	if err != nil {
		return
	}
	r.logInfo("immediate ack", "source", "earcon")
	_ = r.player.Play(ctx, chime)
}

func (r *Runner) logInfo(msg string, args ...any) {
	if r.logger != nil {
		r.logger.Info(msg, args...)
	}
}

func (r *Runner) logWarn(msg string, args ...any) {
	if r.logger != nil {
		r.logger.Warn(msg, args...)
	}
}

func (r *Runner) logError(msg string, args ...any) {
	if r.logger != nil {
		r.logger.Error(msg, args...)
	}
}

type hudSync struct {
	runner *Runner
}

func (h *hudSync) SetState(state constants.AgentState, message string) {
	if h.runner.pipeline != nil {
		h.runner.pipeline.SetState(state)
	}
	if h.runner.hud != nil {
		h.runner.hud.SetState(state, message)
	}
}

func acquireRunnerLock(path string) (*lockfile.Lock, error) {
	if path == "" {
		resolved, err := lockfile.DefaultPath()
		if err != nil {
			return nil, fmt.Errorf("resolve lockfile path: %w", err)
		}
		path = resolved
	}
	return lockfile.Acquire(path)
}

func resolveLLMClient(deps Dependencies, logger *observability.Logger) (llm.Client, error) {
	if deps.LLM != nil {
		return deps.LLM, nil
	}
	var opts []llm.ClientOption
	if logger != nil {
		opts = append(opts, llm.WithLogger(func(level, msg string, args ...any) {
			switch level {
			case constants.LogLevelDebug:
				logger.Debug(msg, args...)
			case constants.LogLevelWarn:
				logger.Warn(msg, args...)
			case constants.LogLevelError:
				logger.Error(msg, args...)
			default:
				logger.Info(msg, args...)
			}
		}))
	}
	return llm.NewOpenAIClientFromConfig(deps.Config.LLM, opts...)
}

func resolveShellExecutor(deps Dependencies) shell.Executor {
	if deps.Shell != nil {
		return deps.Shell
	}
	timeout := time.Duration(deps.Config.Agent.ShellTimeoutSeconds) * time.Second
	return shell.NewLocalExecutor(deps.Config.Agent.DefaultWorkdir, timeout)
}

func resolveBrowserDriver(deps Dependencies) browser.Driver {
	if deps.Browser != nil {
		return deps.Browser
	}
	return browser.NewCDPDriver(deps.Config.Browser)
}

func resolveAckCache(dir string) (*audio.AckCache, error) {
	if dir == "" {
		resolved, err := audio.DefaultAckCacheDir()
		if err != nil {
			return nil, fmt.Errorf("resolve ack cache dir: %w", err)
		}
		dir = resolved
	}
	return audio.NewAckCache(dir), nil
}

func resolveSpeakerVerifier(deps Dependencies) (audio.SpeakerVerifier, error) {
	if deps.Verifier != nil {
		return deps.Verifier, nil
	}
	if !deps.Config.Audio.SpeakerVerification.Enabled {
		return audio.NewNoopSpeakerVerifier(), nil
	}
	store, err := audio.NewVoiceprintStore(deps.Config.Audio.SpeakerVerification.VoiceprintsPath)
	if err != nil {
		return nil, fmt.Errorf("init voiceprint store: %w", err)
	}
	return audio.NewAcousticSpeakerVerifier(store, deps.Config.Audio.SpeakerVerification.Threshold), nil
}

func resolveScheduler(deps Dependencies, onTrigger scheduler.TriggerFunc) (*scheduler.Scheduler, error) {
	if deps.Scheduler != nil {
		return deps.Scheduler, nil
	}
	if !deps.Config.Scheduler.Enabled {
		return nil, nil
	}
	return scheduler.NewScheduler(deps.Config.Scheduler.DBPath, onTrigger)
}

func resolvePlatform(deps Dependencies, onToggleMute, onQuit func()) (*PlatformIO, error) {
	if deps.Platform != nil {
		return deps.Platform, nil
	}
	return newPlatformIO(deps.Config, onToggleMute, onQuit)
}

func closeAll(closers []io.Closer) []error {
	var errs []error
	for i := len(closers) - 1; i >= 0; i-- {
		if closers[i] == nil {
			continue
		}
		if err := closers[i].Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}
