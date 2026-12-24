// Package main is the entrypoint for computer-voice-agent.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/app"
	"github.com/IlucielI/computer-voice-agent/internal/audio"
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

	runner, err := app.NewRunner(app.Dependencies{
		Config: cfg,
		Logger: logger,
	})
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
	case "logs":
		return runLogs(args)
	case "memory":
		return runMemory(args)
	case "skill":
		return runSkill(args)
	case "mcp":
		return runMCP(args)
	case "voice":
		return runVoice(args)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (available: init, doctor, logs, memory, skill, mcp, voice)\n", cmd)
		return 1
	}
}

func runLogs(args []string) int {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	tailLines := fs.Int("tail", constants.DefaultLogTailLines, "number of trailing lines to show (0 for all)")
	follow := fs.Bool("follow", false, "stream new log lines as they are written")
	logPath := fs.String("file", "", "path to log file (defaults to agent.log)")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := cli.TailLogs(ctx, *logPath, *tailLines, *follow, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "logs error: %v\n", err)
		return 1
	}
	return 0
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

func runVoice(args []string) int {
	if len(args) == 0 {
		printVoiceUsage()
		return 1
	}
	switch args[0] {
	case "enroll":
		return runVoiceEnroll(args[1:])
	case "list":
		return runVoiceList(args[1:])
	case "remove":
		return runVoiceRemove(args[1:])
	default:
		printVoiceUsage()
		return 1
	}
}

func printVoiceUsage() {
	fmt.Fprintf(os.Stderr, "usage: %s voice <enroll|list|remove> [flags] [name]\n", constants.AppName)
}

func runVoiceEnroll(args []string) int {
	fs := flag.NewFlagSet("voice enroll", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config file")
	sampleCount := fs.Int("samples", 3, "number of voice samples to record")
	durationSec := fs.Int("duration", 3, "seconds per sample")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() != 1 || *sampleCount <= 0 || *durationSec <= 0 {
		fmt.Fprintf(os.Stderr, "usage: %s voice enroll [--config <path>] [--samples 3] [--duration 3] <name>\n", constants.AppName)
		return 1
	}

	name := fs.Arg(0)
	store, err := openVoiceprintStore(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "voice store error: %v\n", err)
		return 1
	}

	recorder := audio.NewMalgoRecorder()
	samples := make([][]byte, 0, *sampleCount)
	for i := 1; i <= *sampleCount; i++ {
		fmt.Printf("Recording sample %d/%d for %q (%ds)... Speak now.\n", i, *sampleCount, name, *durationSec)
		pcm, recErr := recordVoiceSample(recorder, time.Duration(*durationSec)*time.Second)
		if recErr != nil {
			fmt.Fprintf(os.Stderr, "record sample %d error: %v\n", i, recErr)
			return 1
		}
		samples = append(samples, pcm)
	}

	if err := store.Enroll(name, samples); err != nil {
		fmt.Fprintf(os.Stderr, "voice enroll error: %v\n", err)
		return 1
	}
	fmt.Printf("Enrolled voiceprint %q (%d samples).\n", name, len(samples))
	return 0
}

func runVoiceList(args []string) int {
	fs := flag.NewFlagSet("voice list", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config file")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	store, err := openVoiceprintStore(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "voice store error: %v\n", err)
		return 1
	}

	items, err := store.List()
	if err != nil {
		fmt.Fprintf(os.Stderr, "voice list error: %v\n", err)
		return 1
	}
	if len(items) == 0 {
		fmt.Println("No enrolled voiceprints.")
		return 0
	}
	for _, vp := range items {
		fmt.Printf("%s\t(samples=%d, updated=%s)\n", vp.Name, vp.Samples, vp.UpdatedAt.Format(time.RFC3339))
	}
	return 0
}

func runVoiceRemove(args []string) int {
	fs := flag.NewFlagSet("voice remove", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config file")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: %s voice remove [--config <path>] <name>\n", constants.AppName)
		return 1
	}

	store, err := openVoiceprintStore(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "voice store error: %v\n", err)
		return 1
	}

	name := fs.Arg(0)
	if err := store.Remove(name); err != nil {
		fmt.Fprintf(os.Stderr, "voice remove error: %v\n", err)
		return 1
	}
	fmt.Printf("Removed voiceprint %q.\n", name)
	return 0
}

func openVoiceprintStore(cfgPath string) (*audio.VoiceprintStore, error) {
	resolved := cfgPath
	if resolved == "" {
		var err error
		resolved, err = config.DefaultPath()
		if err != nil {
			return nil, err
		}
	}
	cfg, err := config.Load(resolved)
	if err != nil {
		return nil, err
	}
	return audio.NewVoiceprintStore(cfg.Audio.SpeakerVerification.VoiceprintsPath)
}

func recordVoiceSample(recorder audio.Recorder, duration time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()

	ch, err := recorder.Stream(ctx)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	for frame := range ch {
		buf.Write(frame)
	}
	if buf.Len() == 0 {
		return nil, errors.New("no audio frames captured")
	}
	return buf.Bytes(), nil
}
