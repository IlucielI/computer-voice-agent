// Package shell executes local terminal commands with context cancellation.
package shell

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
)

// Executor runs shell commands on the local machine.
type Executor interface {
	Run(ctx context.Context, command string) (string, error)
}

// LocalExecutor runs commands via the system shell.
type LocalExecutor struct{}

// Run executes command using sh -c and respects ctx cancellation.
func (LocalExecutor) Run(ctx context.Context, command string) (string, error) {
	if command == "" {
		return "", fmt.Errorf("empty shell command")
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", command) // #nosec G204 -- full-access local shell execution is an explicit feature
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("run shell command: %w", err)
	}
	return out.String(), nil
}
