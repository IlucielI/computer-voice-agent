package observability

import (
	"log/slog"
	"sync"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// LatencyMetrics captures per-stage durations in milliseconds for a voice turn.
type LatencyMetrics struct {
	VADMs  int64 `json:"vad_ms"`
	STTMs  int64 `json:"stt_ms"`
	PlanMs int64 `json:"plan_ms"`
	ActMs  int64 `json:"act_ms"`
	TTSMs  int64 `json:"tts_ms"`
}

// StageTimer tracks elapsed latency across VAD, STT, Plan, Act, and TTS stages.
type StageTimer struct {
	mu      sync.Mutex
	starts  map[string]time.Time
	metrics LatencyMetrics
}

// NewStageTimer creates a ready-to-use StageTimer.
func NewStageTimer() *StageTimer {
	return &StageTimer{
		starts: make(map[string]time.Time),
	}
}

// Start marks the beginning of a named stage.
func (t *StageTimer) Start(stage string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.starts[stage] = time.Now()
}

// Stop ends the named stage, accumulates its duration in ms, and returns the elapsed ms.
func (t *StageTimer) Stop(stage string) int64 {
	t.mu.Lock()
	defer t.mu.Unlock()

	startedAt, ok := t.starts[stage]
	if !ok {
		return 0
	}
	delete(t.starts, stage)

	elapsedMs := time.Since(startedAt).Milliseconds()
	t.addLocked(stage, elapsedMs)
	return elapsedMs
}

// Record directly adds a pre-measured duration for the named stage.
func (t *StageTimer) Record(stage string, d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.addLocked(stage, d.Milliseconds())
}

// Snapshot returns a point-in-time copy of the recorded LatencyMetrics.
func (t *StageTimer) Snapshot() LatencyMetrics {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.metrics
}

// LogAttrs returns structured slog attributes for all recorded latency stages.
func (t *StageTimer) LogAttrs() []slog.Attr {
	m := t.Snapshot()
	return []slog.Attr{
		slog.Int64("vad_ms", m.VADMs),
		slog.Int64("stt_ms", m.STTMs),
		slog.Int64("plan_ms", m.PlanMs),
		slog.Int64("act_ms", m.ActMs),
		slog.Int64("tts_ms", m.TTSMs),
	}
}

func (t *StageTimer) addLocked(stage string, ms int64) {
	switch stage {
	case constants.StageVAD:
		t.metrics.VADMs += ms
	case constants.StageSTT:
		t.metrics.STTMs += ms
	case constants.StagePlan:
		t.metrics.PlanMs += ms
	case constants.StageAct:
		t.metrics.ActMs += ms
	case constants.StageTTS:
		t.metrics.TTSMs += ms
	}
}
