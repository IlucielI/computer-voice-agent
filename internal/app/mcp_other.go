//go:build !linux

package app

import (
	"io"

	"github.com/IlucielI/computer-voice-agent/internal/mcpserver"
)

func attachMCPPlatformDeps(_ *mcpserver.Deps) []io.Closer {
	return nil
}
