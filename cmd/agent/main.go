// Package main is the entrypoint for computer-voice-agent.
package main

import (
	"fmt"
	"os"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		fmt.Println(constants.AppName + ": MCP server mode (roadmap)")
		return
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

	fmt.Printf("%s initialized (model=%s, panic_hotkey=%s)\n", constants.AppName, cfg.LLM.Model, cfg.Audio.PanicHotkey)
}
