package app

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/browser"
	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/llm"
	"github.com/IlucielI/computer-voice-agent/internal/mcpserver"
	"github.com/IlucielI/computer-voice-agent/internal/memory"
	"github.com/IlucielI/computer-voice-agent/internal/shell"
)

// NewMCPDeps builds mcpserver.Deps from cfg and returns a cleanup function for opened resources.
func NewMCPDeps(cfg config.Config) (mcpserver.Deps, func()) {
	var closers []io.Closer

	timeout := time.Duration(cfg.Agent.ShellTimeoutSeconds) * time.Second
	shellExec := shell.NewLocalExecutor(cfg.Agent.DefaultWorkdir, timeout)

	browserDriver := browser.NewCDPDriver(cfg.Browser)
	closers = append(closers, browserDriver)

	var memStore memory.Store
	if cfg.Memory.Enabled {
		if store, err := openMCPMemoryStore(cfg); err != nil {
			fmt.Fprintf(os.Stderr, "mcp memory disabled: %v\n", err)
		} else if store != nil {
			memStore = store
			closers = append(closers, store)
		}
	}

	deps := mcpserver.Deps{
		Shell:             shellExec,
		Browser:           browserDriver,
		Memory:            memStore,
		MemoryTopK:        cfg.Memory.TopK,
		MemoryMaxDistance: cfg.Memory.MaxDistance,
	}

	platformClosers := attachMCPPlatformDeps(&deps)
	closers = append(closers, platformClosers...)

	return deps, func() {
		_ = closeAll(closers)
	}
}

func openMCPMemoryStore(cfg config.Config) (memory.Store, error) {
	llmClient, err := llm.NewOpenAIClientFromConfig(cfg.LLM)
	if err != nil {
		return nil, err
	}
	return memory.NewSQLiteStore(cfg.Memory.DBPath, llmClient)
}
