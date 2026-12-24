package shell_test

import (
	"context"
	"strings"
	"testing"

	"github.com/IlucielI/computer-voice-agent/internal/shell"
)

func TestLocalExecutor_Run(t *testing.T) {
	exec := shell.LocalExecutor{}
	out, err := exec.Run(context.Background(), "echo hello-agent")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "hello-agent") {
		t.Errorf("expected hello-agent in output, got %q", out)
	}
}

func TestLocalExecutor_EmptyCommand(t *testing.T) {
	exec := shell.LocalExecutor{}
	if _, err := exec.Run(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty command, got nil")
	}
}
