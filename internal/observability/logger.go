// Package observability provides rotating structured logging and per-stage latency telemetry.
package observability

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// LoggerOption configures optional logger behavior such as rotation thresholds or format.
type LoggerOption func(*loggerOptions)

type loggerOptions struct {
	maxBytes   int64
	maxBackups int
	format     string
}

// WithMaxBytes overrides the size threshold before rotating the active log file.
func WithMaxBytes(maxBytes int64) LoggerOption {
	return func(o *loggerOptions) {
		if maxBytes > 0 {
			o.maxBytes = maxBytes
		}
	}
}

// WithMaxBackups overrides the number of rotated backup files to retain.
func WithMaxBackups(maxBackups int) LoggerOption {
	return func(o *loggerOptions) {
		if maxBackups > 0 {
			o.maxBackups = maxBackups
		}
	}
}

// WithFormat selects "json" (default) or "text" slog output formatting.
func WithFormat(format string) LoggerOption {
	return func(o *loggerOptions) {
		if trimmed := strings.ToLower(strings.TrimSpace(format)); trimmed != "" {
			o.format = trimmed
		}
	}
}

// Logger wraps slog.Logger with an underlying rotating file closer.
type Logger struct {
	*slog.Logger
	closer io.Closer
}

// Close flushes and closes the underlying log file.
func (l *Logger) Close() error {
	if l == nil || l.closer == nil {
		return nil
	}
	return l.closer.Close()
}

// NewLogger creates a size-rotating structured slog logger writing into cfg.LogDir.
func NewLogger(cfg config.ObservabilityConfig, opts ...LoggerOption) (*Logger, error) {
	options := loggerOptions{
		maxBytes:   constants.DefaultLogMaxBytes,
		maxBackups: constants.DefaultLogMaxBackups,
		format:     "json",
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}

	dir := strings.TrimSpace(cfg.LogDir)
	if dir == "" {
		dir = constants.DefaultLogDir
	}
	expandedDir, err := expandHome(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve log dir: %w", err)
	}

	logPath := filepath.Join(expandedDir, constants.DefaultLogFile)
	writer, err := newRotatingFileWriter(logPath, options.maxBytes, options.maxBackups)
	if err != nil {
		return nil, err
	}

	handlerOpts := &slog.HandlerOptions{Level: parseLogLevel(cfg.LogLevel)}
	var handler slog.Handler
	if options.format == "text" {
		handler = slog.NewTextHandler(writer, handlerOpts)
	} else {
		handler = slog.NewJSONHandler(writer, handlerOpts)
	}

	return &Logger{
		Logger: slog.New(handler),
		closer: writer,
	}, nil
}

type rotatingFileWriter struct {
	path       string
	maxBytes   int64
	maxBackups int

	mu   sync.Mutex
	file *os.File
	size int64
}

func newRotatingFileWriter(path string, maxBytes int64, maxBackups int) (*rotatingFileWriter, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create log dir: %w", err)
	}
	w := &rotatingFileWriter{
		path:       path,
		maxBytes:   maxBytes,
		maxBackups: maxBackups,
	}
	if err := w.openActive(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotatingFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		if err := w.openActive(); err != nil {
			return 0, err
		}
	}
	if w.maxBytes > 0 && w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}

	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotatingFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func (w *rotatingFileWriter) openActive() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- explicit log file path
	if err != nil {
		return fmt.Errorf("open log file %s: %w", w.path, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("stat log file %s: %w", w.path, err)
	}
	w.file = f
	w.size = info.Size()
	return nil
}

func (w *rotatingFileWriter) rotateLocked() error {
	if w.file != nil {
		if err := w.file.Close(); err != nil {
			return err
		}
		w.file = nil
	}

	for i := w.maxBackups - 1; i >= 1; i-- {
		src := fmt.Sprintf("%s.%d", w.path, i)
		dst := fmt.Sprintf("%s.%d", w.path, i+1)
		if _, err := os.Stat(src); err == nil {
			_ = os.Rename(src, dst)
		}
	}

	if w.maxBackups <= 0 {
		return w.openActive()
	}
	if _, err := os.Stat(w.path); err == nil {
		if err := os.Rename(w.path, fmt.Sprintf("%s.1", w.path)); err != nil {
			return fmt.Errorf("rotate log file: %w", err)
		}
	}

	return w.openActive()
}

func parseLogLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func expandHome(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if path == "~" {
		return home, nil
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~/")), nil
}
