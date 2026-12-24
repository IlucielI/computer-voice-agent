package observability

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

func TestNewLogger_WritesAndRotates(t *testing.T) {
	logDir := t.TempDir()
	cfg := config.ObservabilityConfig{
		LogLevel: "debug",
		LogDir:   logDir,
	}

	logger, err := NewLogger(cfg, WithMaxBytes(120), WithMaxBackups(2))
	if err != nil {
		t.Fatalf("NewLogger failed: %v", err)
	}
	defer func() { _ = logger.Close() }()

	for i := 0; i < 6; i++ {
		logger.Info("voice turn event", "step", i, "payload", strings.Repeat("x", 30))
	}

	activePath := filepath.Join(logDir, constants.DefaultLogFile)
	if _, err := os.Stat(activePath); err != nil {
		t.Fatalf("expected active log file at %s: %v", activePath, err)
	}
	backupPath := activePath + ".1"
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("expected rotated backup log file at %s: %v", backupPath, err)
	}
}

func TestNewLogger_TextFormat(t *testing.T) {
	logDir := t.TempDir()
	logger, err := NewLogger(
		config.ObservabilityConfig{LogLevel: "info", LogDir: logDir},
		WithFormat("text"),
	)
	if err != nil {
		t.Fatalf("NewLogger text failed: %v", err)
	}
	logger.Info("hello text log")
	_ = logger.Close()

	data, err := os.ReadFile(filepath.Join(logDir, constants.DefaultLogFile))
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !strings.Contains(string(data), "msg=\"hello text log\"") {
		t.Fatalf("expected text slog output, got: %s", string(data))
	}
}

func TestStageTimer_RecordsAllStages(t *testing.T) {
	timer := NewStageTimer()

	timer.Start(constants.StageVAD)
	time.Sleep(5 * time.Millisecond)
	vadMs := timer.Stop(constants.StageVAD)
	if vadMs < 1 {
		t.Fatalf("expected vad_ms >= 1, got %d", vadMs)
	}

	timer.Record(constants.StageSTT, 42*time.Millisecond)
	timer.Record(constants.StagePlan, 110*time.Millisecond)
	timer.Record(constants.StageAct, 25*time.Millisecond)
	timer.Record(constants.StageTTS, 60*time.Millisecond)

	snap := timer.Snapshot()
	if snap.VADMs < 1 || snap.STTMs != 42 || snap.PlanMs != 110 || snap.ActMs != 25 || snap.TTSMs != 60 {
		t.Fatalf("unexpected latency snapshot: %+v", snap)
	}

	attrs := timer.LogAttrs()
	if len(attrs) != 5 {
		t.Fatalf("expected 5 slog attrs, got %d", len(attrs))
	}
}
