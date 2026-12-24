//go:build linux

package audio

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const aecCmdTimeout = 3 * time.Second

// EnsurePulseAEC loads PulseAudio/PipeWire module-echo-cancel (WebRTC AEC) if available
// and routes default source/sink through echo-cancel-source/sink so speaker output is canceled from the mic.
func EnsurePulseAEC(ctx context.Context) (bool, error) {
	if _, err := exec.LookPath("pactl"); err != nil {
		return false, nil
	}

	cmdCtx, cancel := context.WithTimeout(ctx, aecCmdTimeout)
	defer cancel()

	out, err := exec.CommandContext(cmdCtx, "pactl", "list", "short", "modules").Output()
	if err != nil {
		return false, fmt.Errorf("list pulse modules: %w", err)
	}
	if !strings.Contains(string(out), "module-echo-cancel") {
		args := []string{"load-module", "module-echo-cancel", "aec_method=webrtc"}
		if src := defaultHardwareNode(cmdCtx, "get-default-source", "echo-cancel-source"); src != "" {
			args = append(args, "source_master="+src)
		}
		if sink := defaultHardwareNode(cmdCtx, "get-default-sink", "echo-cancel-sink"); sink != "" {
			args = append(args, "sink_master="+sink)
		}
		loadOut, loadErr := exec.CommandContext(cmdCtx, "pactl", args...).CombinedOutput()
		if loadErr != nil {
			return false, fmt.Errorf("load module-echo-cancel: %w (%s)", loadErr, strings.TrimSpace(string(loadOut)))
		}
	}

	sourcesOut, err := exec.CommandContext(cmdCtx, "pactl", "list", "short", "sources").Output()
	if err == nil && strings.Contains(string(sourcesOut), "echo-cancel-source") {
		_ = exec.CommandContext(cmdCtx, "pactl", "set-default-source", "echo-cancel-source").Run()
	}
	sinksOut, err := exec.CommandContext(cmdCtx, "pactl", "list", "short", "sinks").Output()
	if err == nil && strings.Contains(string(sinksOut), "echo-cancel-sink") {
		_ = exec.CommandContext(cmdCtx, "pactl", "set-default-sink", "echo-cancel-sink").Run()
	}
	return true, nil
}

func defaultHardwareNode(ctx context.Context, pactlCmd, echoCancelName string) string {
	out, err := exec.CommandContext(ctx, "pactl", pactlCmd).Output()
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(out))
	if name == "" || name == echoCancelName || strings.HasSuffix(name, ".monitor") {
		return ""
	}
	return name
}
