package shell_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/shell"
)

func TestLocalExecutor_Run(t *testing.T) {
	exec := &shell.LocalExecutor{}
	out, err := exec.Run(context.Background(), "echo hello-agent")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "hello-agent") {
		t.Errorf("expected hello-agent in output, got %q", out)
	}
}

func TestLocalExecutor_EmptyCommand(t *testing.T) {
	exec := &shell.LocalExecutor{}
	if _, err := exec.Run(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty command, got nil")
	}
}

func TestLocalExecutor_PersistentWorkdir(t *testing.T) {
	baseDir := t.TempDir()
	subDir := filepath.Join(baseDir, "sub")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	exec := shell.NewLocalExecutor(baseDir, 5*time.Second)
	if _, err := exec.Run(context.Background(), "cd sub"); err != nil {
		t.Fatalf("cd sub failed: %v", err)
	}

	out, err := exec.Run(context.Background(), "pwd -P")
	if err != nil {
		t.Fatalf("pwd failed: %v", err)
	}
	if strings.TrimSpace(out) != subDir {
		t.Fatalf("expected persistent workdir %q, got %q", subDir, strings.TrimSpace(out))
	}

	inDirOut, err := exec.RunInDir(context.Background(), baseDir, "pwd -P")
	if err != nil {
		t.Fatalf("RunInDir failed: %v", err)
	}
	if strings.TrimSpace(inDirOut) != baseDir {
		t.Fatalf("expected RunInDir %q, got %q", baseDir, strings.TrimSpace(inDirOut))
	}
	if exec.Workdir() != subDir {
		t.Fatalf("RunInDir should not mutate persistent workdir; got %q", exec.Workdir())
	}
}

func TestLocalExecutor_TimeoutGuard(t *testing.T) {
	exec := shell.NewLocalExecutor(t.TempDir(), 50*time.Millisecond)
	_, err := exec.Run(context.Background(), "sleep 2")
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error message, got %v", err)
	}
}

func TestMaskSecrets(t *testing.T) {
	raw := strings.Join([]string{
		"API_KEY=my-secret-key-123",
		"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig",
		"openai=sk-proj1234567890abcdef",
		"GITHUB_TOKEN=\"ghp_supersecret123\"",
		"APP_SECRET='topsecret'",
		"DB_PASSWORD=hunter2",
	}, "\n")

	masked := shell.MaskSecrets(raw)

	forbidden := []string{
		"my-secret-key-123",
		"eyJhbGciOiJIUzI1NiJ9",
		"sk-proj1234567890abcdef",
		"ghp_supersecret123",
		"topsecret",
		"hunter2",
	}
	for _, secret := range forbidden {
		if strings.Contains(masked, secret) {
			t.Errorf("expected %q to be redacted in %q", secret, masked)
		}
	}
	if !strings.Contains(masked, "API_KEY=[REDACTED]") {
		t.Errorf("expected API_KEY=[REDACTED] in %q", masked)
	}
	if !strings.Contains(masked, "Bearer [REDACTED]") {
		t.Errorf("expected Bearer [REDACTED] in %q", masked)
	}
}

func TestLocalExecutor_MasksOutputSecrets(t *testing.T) {
	exec := shell.NewLocalExecutor(t.TempDir(), 5*time.Second)
	out, err := exec.Run(context.Background(), `echo "TOKEN=abc12345 sk-1234567890abcdef"`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(out, "abc12345") || strings.Contains(out, "sk-1234567890abcdef") {
		t.Fatalf("expected secrets to be masked in shell output, got %q", out)
	}
}
