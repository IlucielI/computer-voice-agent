package agent_test

import (
	"context"
	"testing"

	"github.com/IlucielI/computer-voice-agent/internal/agent"
	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/shell"
)

type stubLLM struct {
	planReply string
}

func (s stubLLM) Plan(_ context.Context, _, _ string, _ []byte) (string, error) {
	return s.planReply, nil
}

func (s stubLLM) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	return "", nil
}

func (s stubLLM) Speak(_ context.Context, _, _, _ string) ([]byte, error) {
	return []byte("audio"), nil
}

func TestOrchestrator_ExecuteShell(t *testing.T) {
	orch := agent.NewOrchestrator(agent.Deps{
		Config: config.Default(),
		LLM:    stubLLM{planReply: `{"thought":"run echo","action":"shell","command":"echo ok"}`},
		Shell:  shell.LocalExecutor{},
	})

	if err := orch.ExecuteInstruction(context.Background(), "run echo"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestOrchestrator_InterruptDoesNotPanic(t *testing.T) {
	orch := agent.NewOrchestrator(agent.Deps{Config: config.Default()})
	orch.Interrupt()
}
