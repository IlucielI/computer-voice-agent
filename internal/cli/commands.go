// Package cli implements subcommands (init, doctor) for computer-voice-agent.
package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

const doctorHTTPTimeout = 3 * time.Second

// CheckResult holds the outcome of a single doctor diagnostic check.
type CheckResult struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// DoctorReport summarizes all diagnostic checks performed by RunDoctor.
type DoctorReport struct {
	Checks []CheckResult `json:"checks"`
}

// HasFailures reports whether any check in the report has status FAIL.
func (r DoctorReport) HasFailures() bool {
	for _, c := range r.Checks {
		if c.Status == constants.CheckStatusFail {
			return true
		}
	}
	return false
}

// Format renders a human-readable summary of all doctor checks.
func (r DoctorReport) Format() string {
	var b strings.Builder
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "[%s] %s: %s\n", c.Status, c.Name, c.Message)
	}
	return b.String()
}

// DoctorOptions allows injecting probes for testing RunDoctor deterministically.
type DoctorOptions struct {
	HTTPClient *http.Client
	Getenv     func(string) string
	LookPath   func(string) (string, error)
}

// InitConfig writes the default configuration YAML to cfgPath (or config.DefaultPath() if empty).
// It refuses to overwrite an existing file unless force is true.
func InitConfig(cfgPath string, force bool) (string, error) {
	resolved := strings.TrimSpace(cfgPath)
	if resolved == "" {
		var err error
		resolved, err = config.DefaultPath()
		if err != nil {
			return "", err
		}
	}

	if _, err := os.Stat(resolved); err == nil && !force {
		return "", fmt.Errorf("config already exists at %s (use --force to overwrite)", resolved)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("stat config %s: %w", resolved, err)
	}

	if err := os.MkdirAll(filepath.Dir(resolved), 0o750); err != nil {
		return "", fmt.Errorf("create config dir: %w", err)
	}

	data, err := yaml.Marshal(config.Default())
	if err != nil {
		return "", fmt.Errorf("marshal default config: %w", err)
	}
	if err := os.WriteFile(resolved, data, 0o600); err != nil {
		return "", fmt.Errorf("write config %s: %w", resolved, err)
	}
	return resolved, nil
}

// RunDoctor checks config validity, LLM /models reachability, audio, X11, AT-SPI, and Chrome CDP.
func RunDoctor(ctx context.Context, cfgPath string, opts DoctorOptions) DoctorReport {
	opts = normalizeDoctorOptions(opts)

	resolvedPath := strings.TrimSpace(cfgPath)
	if resolvedPath == "" {
		if p, err := config.DefaultPath(); err == nil {
			resolvedPath = p
		}
	}

	cfg, cfgCheck := checkConfig(resolvedPath)
	checks := []CheckResult{
		cfgCheck,
		checkLLMModels(ctx, opts.HTTPClient, cfg),
		checkAudio(opts.LookPath),
		checkDisplay(opts.Getenv),
		checkATSPI(opts.Getenv),
		checkChromeCDP(ctx, opts.HTTPClient, cfg.Browser.CDPPort),
	}

	return DoctorReport{Checks: checks}
}

func normalizeDoctorOptions(opts DoctorOptions) DoctorOptions {
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: doctorHTTPTimeout}
	}
	if opts.Getenv == nil {
		opts.Getenv = os.Getenv
	}
	if opts.LookPath == nil {
		opts.LookPath = exec.LookPath
	}
	return opts
}

func checkConfig(cfgPath string) (config.Config, CheckResult) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return config.Default(), CheckResult{
			Name:    "config",
			Status:  constants.CheckStatusFail,
			Message: fmt.Sprintf("load error: %v", err),
		}
	}
	if strings.TrimSpace(cfg.LLM.BaseURL) == "" || strings.TrimSpace(cfg.LLM.Model) == "" {
		return cfg, CheckResult{
			Name:    "config",
			Status:  constants.CheckStatusFail,
			Message: "llm.base_url and llm.model must be non-empty",
		}
	}
	if cfg.Agent.MaxSteps <= 0 || cfg.Browser.CDPPort <= 0 {
		return cfg, CheckResult{
			Name:    "config",
			Status:  constants.CheckStatusFail,
			Message: "agent.max_steps and browser.cdp_port must be positive",
		}
	}
	return cfg, CheckResult{
		Name:    "config",
		Status:  constants.CheckStatusPass,
		Message: fmt.Sprintf("valid (%s)", cfgPath),
	}
}

func checkLLMModels(ctx context.Context, client *http.Client, cfg config.Config) CheckResult {
	probeCtx, cancel := context.WithTimeout(ctx, doctorHTTPTimeout)
	defer cancel()

	endpoint := strings.TrimRight(cfg.LLM.BaseURL, "/") + constants.EndpointModels
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return CheckResult{
			Name:    "llm",
			Status:  constants.CheckStatusFail,
			Message: fmt.Sprintf("invalid endpoint %s: %v", endpoint, err),
		}
	}
	if cfg.LLM.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.LLM.APIKey)
	}

	resp, err := client.Do(req) // #nosec G107 -- configured LLM gateway health probe
	if err != nil {
		return CheckResult{
			Name:    "llm",
			Status:  constants.CheckStatusFail,
			Message: fmt.Sprintf("unreachable (%s): %v", endpoint, err),
		}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return CheckResult{
			Name:    "llm",
			Status:  constants.CheckStatusFail,
			Message: fmt.Sprintf("%s returned HTTP %d", endpoint, resp.StatusCode),
		}
	}
	return CheckResult{
		Name:    "llm",
		Status:  constants.CheckStatusPass,
		Message: fmt.Sprintf("reachable (%s)", endpoint),
	}
}

func checkAudio(lookPath func(string) (string, error)) CheckResult {
	for _, bin := range []string{"pactl", "pw-cli", "arecord"} {
		if path, err := lookPath(bin); err == nil {
			return CheckResult{
				Name:    "audio",
				Status:  constants.CheckStatusPass,
				Message: fmt.Sprintf("detected %s (%s)", bin, path),
			}
		}
	}
	if _, err := os.Stat("/dev/snd"); err == nil {
		return CheckResult{
			Name:    "audio",
			Status:  constants.CheckStatusPass,
			Message: "detected /dev/snd",
		}
	}
	return CheckResult{
		Name:    "audio",
		Status:  constants.CheckStatusWarn,
		Message: "no PulseAudio/PipeWire/ALSA tools found",
	}
}

func checkDisplay(getenv func(string) string) CheckResult {
	if disp := strings.TrimSpace(getenv("DISPLAY")); disp != "" {
		return CheckResult{
			Name:    "x11",
			Status:  constants.CheckStatusPass,
			Message: fmt.Sprintf("DISPLAY=%s", disp),
		}
	}
	if wayland := strings.TrimSpace(getenv("WAYLAND_DISPLAY")); wayland != "" {
		return CheckResult{
			Name:    "x11",
			Status:  constants.CheckStatusWarn,
			Message: fmt.Sprintf("DISPLAY unset; WAYLAND_DISPLAY=%s", wayland),
		}
	}
	return CheckResult{
		Name:    "x11",
		Status:  constants.CheckStatusWarn,
		Message: "DISPLAY not set (headless environment)",
	}
}

func checkATSPI(getenv func(string) string) CheckResult {
	if addr := strings.TrimSpace(getenv("DBUS_SESSION_BUS_ADDRESS")); addr != "" {
		return CheckResult{
			Name:    "at-spi",
			Status:  constants.CheckStatusPass,
			Message: "D-Bus session bus available",
		}
	}
	return CheckResult{
		Name:    "at-spi",
		Status:  constants.CheckStatusWarn,
		Message: "DBUS_SESSION_BUS_ADDRESS not set",
	}
}

func checkChromeCDP(ctx context.Context, client *http.Client, port int) CheckResult {
	probeTimeout := time.Duration(constants.DefaultCDPProbeTimeoutMs) * time.Millisecond
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	endpoint := fmt.Sprintf("http://%s:%d%s", constants.DefaultCDPHost, port, constants.CDPVersionPath)
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return CheckResult{
			Name:    "chrome-cdp",
			Status:  constants.CheckStatusWarn,
			Message: fmt.Sprintf("invalid CDP URL: %v", err),
		}
	}

	resp, err := client.Do(req) // #nosec G107 -- local CDP health probe
	if err != nil {
		return CheckResult{
			Name:    "chrome-cdp",
			Status:  constants.CheckStatusWarn,
			Message: fmt.Sprintf("not running on port %d (will launch on demand)", port),
		}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return CheckResult{
			Name:    "chrome-cdp",
			Status:  constants.CheckStatusWarn,
			Message: fmt.Sprintf("port %d returned HTTP %d", port, resp.StatusCode),
		}
	}
	return CheckResult{
		Name:    "chrome-cdp",
		Status:  constants.CheckStatusPass,
		Message: fmt.Sprintf("listening on port %d", port),
	}
}

// TailLogs prints the trailing lines of the agent log file and optionally streams new entries until ctx is canceled.
func TailLogs(ctx context.Context, logPath string, tailLines int, follow bool, w io.Writer) error {
	if w == nil {
		return fmt.Errorf("output writer is required")
	}

	resolved, err := resolveLogPath(logPath)
	if err != nil {
		return err
	}

	lines, offset, err := readTailLines(resolved, tailLines)
	if err != nil {
		return err
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return fmt.Errorf("write log output: %w", err)
		}
	}

	if !follow {
		return nil
	}
	return followLogFile(ctx, resolved, offset, w)
}

func resolveLogPath(logPath string) (string, error) {
	trimmed := strings.TrimSpace(logPath)
	if trimmed == "" {
		trimmed = filepath.Join(constants.DefaultLogDir, constants.DefaultLogFile)
	}
	return expandLogHome(trimmed)
}

func expandLogHome(path string) (string, error) {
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

func readTailLines(path string, tailLines int) ([]string, int64, error) {
	f, err := os.Open(path) // #nosec G304 -- explicit log file path
	if err != nil {
		return nil, 0, fmt.Errorf("open log file %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	reader := bufio.NewReader(f)
	var lines []string
	for {
		line, readErr := reader.ReadString('\n')
		if line != "" {
			lines = append(lines, strings.TrimRight(line, "\r\n"))
			if tailLines > 0 && len(lines) > tailLines {
				lines = lines[len(lines)-tailLines:]
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return nil, 0, fmt.Errorf("read log file %s: %w", path, readErr)
		}
	}

	offset, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, 0, fmt.Errorf("seek log file %s: %w", path, err)
	}
	return lines, offset, nil
}

func followLogFile(ctx context.Context, path string, offset int64, w io.Writer) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			nextOffset, err := drainLogUpdates(path, offset, w)
			if err != nil {
				return err
			}
			offset = nextOffset
		}
	}
}

func drainLogUpdates(path string, offset int64, w io.Writer) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return offset, nil
	}
	if info.Size() < offset {
		offset = 0
	}
	if info.Size() == offset {
		return offset, nil
	}

	f, err := os.Open(path) // #nosec G304 -- explicit log file path
	if err != nil {
		return offset, nil
	}
	defer func() { _ = f.Close() }()

	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return offset, fmt.Errorf("seek log file %s: %w", path, err)
	}
	if _, err := io.Copy(w, f); err != nil {
		return offset, fmt.Errorf("stream log file %s: %w", path, err)
	}
	nextOffset, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return offset, fmt.Errorf("tell log file %s: %w", path, err)
	}
	return nextOffset, nil
}
