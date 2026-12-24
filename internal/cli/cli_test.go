package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

func TestInitConfig_CreatesAndGuardsOverwrite(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "nested", "config.yaml")

	writtenPath, err := InitConfig(cfgPath, false)
	if err != nil {
		t.Fatalf("InitConfig failed: %v", err)
	}
	if writtenPath != cfgPath {
		t.Fatalf("expected path %s, got %s", cfgPath, writtenPath)
	}

	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("expected config file to exist: %v", err)
	}

	if _, err := InitConfig(cfgPath, false); err == nil {
		t.Fatal("expected error when config exists without --force")
	}

	if err := os.WriteFile(cfgPath, []byte("custom: true\n"), 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	if _, err := InitConfig(cfgPath, true); err != nil {
		t.Fatalf("InitConfig --force failed: %v", err)
	}

	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load after --force: %v", err)
	}
	if loaded.LLM.Model != constants.DefaultLLMModel {
		t.Fatalf("expected default model %q, got %q", constants.DefaultLLMModel, loaded.LLM.Model)
	}
}

func TestRunDoctor_AllPass(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != constants.EndpointModels {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer llmSrv.Close()

	cdpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != constants.CDPVersionPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"webSocketDebuggerUrl":"ws://127.0.0.1/devtools/browser/1"}`))
	}))
	defer cdpSrv.Close()

	cdpURL, err := url.Parse(cdpSrv.URL)
	if err != nil {
		t.Fatalf("parse cdp url: %v", err)
	}
	_, portStr, err := net.SplitHostPort(cdpURL.Host)
	if err != nil {
		t.Fatalf("split cdp host/port: %v", err)
	}
	cdpPort, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("atoi cdp port: %v", err)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	cfgYAML := fmt.Sprintf("llm:\n  base_url: %q\n  model: \"gpt-4o-mini\"\nbrowser:\n  cdp_port: %d\n", llmSrv.URL, cdpPort)
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatalf("write test config: %v", err)
	}

	report := RunDoctor(context.Background(), cfgPath, DoctorOptions{
		HTTPClient: llmSrv.Client(),
		Getenv: func(key string) string {
			switch key {
			case "DISPLAY":
				return ":0"
			case "DBUS_SESSION_BUS_ADDRESS":
				return "unix:path=/run/user/1000/bus"
			default:
				return ""
			}
		},
		LookPath: func(bin string) (string, error) {
			if bin == "pactl" {
				return "/usr/bin/pactl", nil
			}
			return "", errors.New("not found")
		},
	})

	if report.HasFailures() {
		t.Fatalf("expected no failures, got:\n%s", report.Format())
	}
	if len(report.Checks) != 6 {
		t.Fatalf("expected 6 checks, got %d", len(report.Checks))
	}
	for _, c := range report.Checks {
		if c.Status != constants.CheckStatusPass {
			t.Fatalf("expected PASS for %s, got %s (%s)", c.Name, c.Status, c.Message)
		}
	}
}

func TestRunDoctor_LLMFailureAndWarnings(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	cfgYAML := "llm:\n  base_url: \"http://127.0.0.1:1/v1\"\n  model: \"gpt-4o-mini\"\nbrowser:\n  cdp_port: 1\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatalf("write test config: %v", err)
	}

	report := RunDoctor(context.Background(), cfgPath, DoctorOptions{
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", errors.New("missing") },
	})

	if !report.HasFailures() {
		t.Fatal("expected failure when LLM endpoint is unreachable")
	}

	formatted := report.Format()
	if !strings.Contains(formatted, "[FAIL] llm:") {
		t.Fatalf("expected LLM failure in report:\n%s", formatted)
	}
	if !strings.Contains(formatted, "[WARN] x11:") {
		t.Fatalf("expected x11 warning in report:\n%s", formatted)
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestTailLogs_TailLines(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "agent.log")
	content := "line-1\nline-2\nline-3\nline-4\nline-5\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write log file: %v", err)
	}

	var out bytes.Buffer
	if err := TailLogs(context.Background(), logPath, 2, false, &out); err != nil {
		t.Fatalf("TailLogs failed: %v", err)
	}
	if got := out.String(); got != "line-4\nline-5\n" {
		t.Fatalf("unexpected tail output: %q", got)
	}
}

func TestTailLogs_Follow(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "agent.log")
	if err := os.WriteFile(logPath, []byte("initial-1\n"), 0o600); err != nil {
		t.Fatalf("write initial log: %v", err)
	}

	out := &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- TailLogs(ctx, logPath, 10, true, out)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(out.String(), "initial-1") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open log for append: %v", err)
	}
	if _, err := f.WriteString("streamed-2\n"); err != nil {
		_ = f.Close()
		t.Fatalf("append log line: %v", err)
	}
	_ = f.Close()

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(out.String(), "streamed-2") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("TailLogs follow returned error: %v", err)
	}
	if !strings.Contains(out.String(), "initial-1\nstreamed-2\n") {
		t.Fatalf("unexpected followed output: %q", out.String())
	}
}

func TestTailLogs_MissingFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.log")
	var out bytes.Buffer
	if err := TailLogs(context.Background(), missing, 10, false, &out); err == nil {
		t.Fatal("expected error for missing log file")
	}
}
