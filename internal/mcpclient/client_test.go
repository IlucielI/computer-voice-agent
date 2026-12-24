package mcpclient_test

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/mcpclient"
	"github.com/IlucielI/computer-voice-agent/internal/mcpserver"
	"github.com/IlucielI/computer-voice-agent/internal/memory"
)

type stubShell struct{}

func (s *stubShell) Run(_ context.Context, command string) (string, error) {
	return "ran: " + command, nil
}

type stubMemory struct{}

func (s *stubMemory) SaveEpisodic(_ context.Context, _ string, _ []string) error { return nil }
func (s *stubMemory) Search(_ context.Context, query string, _ int, _ float64) ([]memory.EpisodicMemory, error) {
	return []memory.EpisodicMemory{
		{ID: 7, Summary: "Matched query: " + query, Distance: 0.05},
	}, nil
}
func (s *stubMemory) Clear(_ context.Context) error { return nil }
func (s *stubMemory) Close() error                  { return nil }

func TestManager_ConnectStdio_ListAndCallToolsOverPipe(t *testing.T) {
	srv := mcpserver.NewServer(mcpserver.Deps{
		Shell:  &stubShell{},
		Memory: &stubMemory{},
	})

	srvInR, cliOutW := io.Pipe()
	cliInR, srvOutW := io.Pipe()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ctx, srvInR, srvOutW)
	}()

	mgr := mcpclient.NewManager()
	if err := mgr.ConnectStdio(ctx, "local-desktop", cliInR, cliOutW, cliInR, srvOutW); err != nil {
		t.Fatalf("ConnectStdio failed: %v", err)
	}

	tools := mgr.ListTools(ctx)
	if len(tools) != 7 {
		t.Fatalf("expected 7 tools from mcpserver, got %d", len(tools))
	}
	if tools[0].Server != "local-desktop" {
		t.Fatalf("expected server name local-desktop, got %q", tools[0].Server)
	}

	shellOut, err := mgr.CallTool(ctx, "local-desktop", constants.MCPToolShellRun, `{"command":"uname -a"}`)
	if err != nil {
		t.Fatalf("CallTool shell_run failed: %v", err)
	}
	if shellOut != "ran: uname -a" {
		t.Fatalf("unexpected shell_run output: %q", shellOut)
	}

	memOut, err := mgr.CallTool(ctx, "local-desktop", constants.MCPToolMemoryRecall, `{"query":"postgres"}`)
	if err != nil {
		t.Fatalf("CallTool memory_recall failed: %v", err)
	}
	if !strings.Contains(memOut, "Matched query: postgres") {
		t.Fatalf("unexpected memory_recall output: %q", memOut)
	}

	if err := mgr.Close(); err != nil {
		t.Fatalf("Manager.Close failed: %v", err)
	}
	if err := <-serveErr; err != nil {
		t.Fatalf("Serve returned error after Close: %v", err)
	}
}

func TestManager_StartSkipsDisabledAndRejectsMissingCommand(t *testing.T) {
	ctx := context.Background()
	mgr := mcpclient.NewManager()
	defer func() { _ = mgr.Close() }()

	if err := mgr.Start(ctx, []config.MCPServerConfig{
		{Name: "disabled", Command: "nonexistent-binary", Enabled: false},
	}); err != nil {
		t.Fatalf("expected disabled server to be skipped, got %v", err)
	}

	err := mgr.Start(ctx, []config.MCPServerConfig{
		{Name: "bad", Command: "", Enabled: true},
	})
	if err == nil {
		t.Fatal("expected error for enabled server with empty command")
	}
}
