// Package main is the entrypoint for computer-voice-agent.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/IlucielI/computer-voice-agent/internal/app"
	"github.com/IlucielI/computer-voice-agent/internal/cli"
	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/mcpserver"
	"github.com/IlucielI/computer-voice-agent/internal/memory"
	"github.com/IlucielI/computer-voice-agent/internal/observability"
)

func main() {
	if len(os.Args) > 1 {
		os.Exit(runSubcommand(os.Args[1], os.Args[2:]))
	}

	cfgPath, err := config.DefaultPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config path error: %v\n", err)
		os.Exit(1)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config load error: %v\n", err)
		os.Exit(1)
	}

	logger, logErr := observability.NewLogger(cfg.Observability)
	if logErr == nil {
		defer func() { _ = logger.Close() }()
		logger.Info("starting agent", "model", cfg.LLM.Model, "safety_mode", cfg.Agent.SafetyMode)
	}

	runner, err := app.NewRunner(app.Dependencies{Config: cfg})
	if err != nil {
		if logger != nil {
			logger.Error("startup error", "error", err)
		}
		fmt.Fprintf(os.Stderr, "startup error: %v\n", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := runner.Run(ctx); err != nil {
		if logger != nil {
			logger.Error("runtime error", "error", err)
		}
		fmt.Fprintf(os.Stderr, "runtime error: %v\n", err)
		os.Exit(1)
	}
}

func runSubcommand(cmd string, args []string) int {
	switch cmd {
	case "init":
		return runInit(args)
	case "doctor":
		return runDoctor(args)
	case "memory":
		return runMemory(args)
	case "skill":
		return runSkill(args)
	case "mcp":
		return runMCP(args)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (available: init, doctor, memory, skill, mcp)\n", cmd)
		return 1
	}
}

func runInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	force := fs.Bool("force", false, "overwrite existing config file")
	cfgPath := fs.String("config", "", "path to config file")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	written, err := cli.InitConfig(*cfgPath, *force)
	if err != nil {
		fmt.Fprintf(os.Stderr, "init error: %v\n", err)
		return 1
	}
	fmt.Printf("wrote default config to %s\n", written)
	return 0
}

func runDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config file")
	asJSON := fs.Bool("json", false, "output JSON report")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	report := cli.RunDoctor(context.Background(), *cfgPath, cli.DoctorOptions{})
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
	} else {
		fmt.Print(report.Format())
	}

	if report.HasFailures() {
		return 1
	}
	return 0
}

func runMemory(args []string) int {
	if len(args) == 0 || args[0] != "clear" {
		fmt.Fprintf(os.Stderr, "usage: %s memory clear\n", constants.AppName)
		return 1
	}

	cfgPath, err := config.DefaultPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config path error: %v\n", err)
		return 1
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config load error: %v\n", err)
		return 1
	}

	store, err := memory.NewSQLiteStore(cfg.Memory.DBPath, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "memory open error: %v\n", err)
		return 1
	}
	defer func() { _ = store.Close() }()

	if err := store.Clear(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "memory clear error: %v\n", err)
		return 1
	}
	fmt.Println("Memory cleared.")
	return 0
}

func runSkill(args []string) int {
	if len(args) < 2 || args[0] != "add" {
		fmt.Fprintf(os.Stderr, "usage: %s skill add [--config <path>] <git-url|path>\n", constants.AppName)
		return 1
	}

	fs := flag.NewFlagSet("skill add", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config file")
	if err := fs.Parse(args[1:]); err != nil {
		return 1
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: %s skill add [--config <path>] <git-url|path>\n", constants.AppName)
		return 1
	}

	imported, err := cli.AddSkill(context.Background(), *cfgPath, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "skill add error: %v\n", err)
		return 1
	}
	for _, s := range imported {
		fmt.Printf("Added skill %q -> %s\n", s.Slug, s.Path)
	}
	return 0
}

func runMCP(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config file")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	resolvedPath := *cfgPath
	if resolvedPath == "" {
		var err error
		resolvedPath, err = config.DefaultPath()
		if err != nil {
			fmt.Fprintf(os.Stderr, "config path error: %v\n", err)
			return 1
		}
	}

	cfg, err := config.Load(resolvedPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config load error: %v\n", err)
		return 1
	}

	deps, cleanup := app.NewMCPDeps(cfg)
	defer cleanup()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := mcpserver.NewServer(deps)
	if err := srv.Serve(ctx, os.Stdin, os.Stdout); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(os.Stderr, "mcp server error: %v\n", err)
		return 1
	}
	return 0
}
