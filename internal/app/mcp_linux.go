//go:build linux

package app

import (
	"fmt"
	"io"
	"os"

	"github.com/IlucielI/computer-voice-agent/internal/input"
	"github.com/IlucielI/computer-voice-agent/internal/mcpserver"
	"github.com/IlucielI/computer-voice-agent/internal/screen"
)

func attachMCPPlatformDeps(deps *mcpserver.Deps) []io.Closer {
	deps.Screen = screen.NewX11Capturer()
	deps.Accessibility = screen.NewATSPIReader()

	ctrl, err := input.NewX11Controller()
	if err != nil {
		fmt.Fprintf(os.Stderr, "mcp input controller disabled: %v\n", err)
		return nil
	}
	deps.Input = ctrl
	return []io.Closer{ctrl}
}
