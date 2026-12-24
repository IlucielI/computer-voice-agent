package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/llm"
	"github.com/IlucielI/computer-voice-agent/internal/memory"
	"github.com/IlucielI/computer-voice-agent/internal/skills"
)

// AddSkill imports one or more SKILL.md workflows from a local path or git URL
// into the user's skills directory and indexes them into memory.Store when enabled.
func AddSkill(ctx context.Context, cfgPath, source string) ([]skills.Skill, error) {
	trimmedSource := strings.TrimSpace(source)
	if trimmedSource == "" {
		return nil, fmt.Errorf("skill source is required")
	}

	resolvedCfgPath := strings.TrimSpace(cfgPath)
	if resolvedCfgPath == "" {
		var err error
		resolvedCfgPath, err = config.DefaultPath()
		if err != nil {
			return nil, err
		}
	}

	cfg, err := config.Load(resolvedCfgPath)
	if err != nil {
		return nil, err
	}

	var memStore memory.Store
	if cfg.Memory.Enabled {
		embedder, embErr := llm.NewOpenAIClientFromConfig(cfg.LLM)
		if embErr != nil {
			return nil, fmt.Errorf("create embedding client: %w", embErr)
		}
		store, openErr := memory.NewSQLiteStore(cfg.Memory.DBPath, embedder)
		if openErr != nil {
			return nil, fmt.Errorf("open memory store: %w", openErr)
		}
		defer func() { _ = store.Close() }()
		memStore = store
	}

	mgr := skills.NewManager(constants.DefaultSkillsDir, nil, memStore)
	return mgr.AddFromSource(ctx, trimmedSource)
}
