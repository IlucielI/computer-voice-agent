// Package shell executes local terminal commands with context cancellation,
// timeout guards, persistent working directory tracking, and secret masking.
package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

const (
	pwdSentinel   = "__CVA_PWD__:"
	redactedToken = "[REDACTED]"
)

var (
	kvSecretPattern     = regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:API_KEY|TOKEN|SECRET|PASSWORD|PASSWD|ACCESS_KEY|PRIVATE_KEY)[A-Z0-9_]*)\s*=\s*("[^"]*"|'[^']*'|[^\s]+)`)
	bearerSecretPattern = regexp.MustCompile(`(?i)\b(Bearer)\s+[A-Za-z0-9._~+/=-]+`)
	skSecretPattern     = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`)
)

// Executor runs shell commands on the local machine.
type Executor interface {
	Run(ctx context.Context, command string) (string, error)
}

// WorkdirProvider exposes the executor's current working directory.
type WorkdirProvider interface {
	Workdir() string
}

// LocalExecutor runs commands via the system shell with a timeout guard and persistent cwd.
type LocalExecutor struct {
	mu      sync.Mutex
	workdir string
	timeout time.Duration
}

// NewLocalExecutor creates a LocalExecutor configured with an initial working directory and per-command timeout.
func NewLocalExecutor(workdir string, timeout time.Duration) *LocalExecutor {
	return &LocalExecutor{
		workdir: resolveWorkdir(workdir),
		timeout: timeout,
	}
}

// Workdir returns the current working directory used for subsequent Run calls.
func (e *LocalExecutor) Workdir() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.workdir == "" {
		e.workdir = resolveWorkdir(constants.DefaultWorkdir)
	}
	return e.workdir
}

// Run executes command in the executor's persistent working directory, updating cwd if the command changes directory.
func (e *LocalExecutor) Run(ctx context.Context, command string) (string, error) {
	if strings.TrimSpace(command) == "" {
		return "", fmt.Errorf("empty shell command")
	}

	dir := e.Workdir()
	out, newDir, err := e.execWithTimeout(ctx, dir, command, true)
	if newDir != "" && isExistingDir(newDir) {
		e.mu.Lock()
		e.workdir = newDir
		e.mu.Unlock()
	}
	return MaskSecrets(out), err
}

// RunInDir executes command in an explicit directory without mutating the executor's persistent working directory.
func (e *LocalExecutor) RunInDir(ctx context.Context, dir, command string) (string, error) {
	if strings.TrimSpace(command) == "" {
		return "", fmt.Errorf("empty shell command")
	}

	targetDir := resolveWorkdir(dir)
	out, _, err := e.execWithTimeout(ctx, targetDir, command, false)
	return MaskSecrets(out), err
}

func (e *LocalExecutor) execWithTimeout(ctx context.Context, dir, command string, trackCwd bool) (string, string, error) {
	timeout := e.effectiveTimeout()
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	shellCmd := command
	if trackCwd {
		shellCmd = command + "\n__cva_rc=$?\nprintf '\\n" + pwdSentinel + "%s\\n' \"$(pwd -P)\"\nexit $__cva_rc"
	}

	cmd := exec.CommandContext(runCtx, "sh", "-c", shellCmd) // #nosec G204 -- full-access local shell execution is an explicit feature
	if dir != "" && isExistingDir(dir) {
		cmd.Dir = dir
	}

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	err := cmd.Run()
	raw := out.String()

	var newDir string
	if trackCwd {
		raw, newDir = extractSentinelDir(raw)
	}

	if err == nil {
		return raw, newDir, nil
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		return raw, newDir, fmt.Errorf("shell command timed out after %s: %w", timeout, runCtx.Err())
	}
	return raw, newDir, fmt.Errorf("run shell command: %w", err)
}

func (e *LocalExecutor) effectiveTimeout() time.Duration {
	if e.timeout > 0 {
		return e.timeout
	}
	return time.Duration(constants.DefaultShellTimeoutSeconds) * time.Second
}

// MaskSecrets redacts common credential patterns from shell output before logging or returning to the LLM.
func MaskSecrets(output string) string {
	if output == "" {
		return ""
	}
	masked := kvSecretPattern.ReplaceAllString(output, "$1="+redactedToken)
	masked = bearerSecretPattern.ReplaceAllString(masked, "$1 "+redactedToken)
	masked = skSecretPattern.ReplaceAllString(masked, redactedToken)
	return masked
}

func extractSentinelDir(raw string) (string, string) {
	idx := strings.LastIndex(raw, "\n"+pwdSentinel)
	if idx == -1 {
		if strings.HasPrefix(raw, pwdSentinel) {
			dir := strings.TrimSpace(strings.TrimPrefix(raw, pwdSentinel))
			return "", dir
		}
		return raw, ""
	}
	cleaned := raw[:idx]
	dir := strings.TrimSpace(raw[idx+1+len(pwdSentinel):])
	return cleaned, dir
}

func resolveWorkdir(dir string) string {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" || trimmed == "~" {
		return homeDir()
	}
	if strings.HasPrefix(trimmed, "~/") {
		return filepath.Join(homeDir(), trimmed[2:])
	}
	return trimmed
}

func homeDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	if home := os.Getenv("HOME"); home != "" {
		return home
	}
	return "."
}

func isExistingDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
