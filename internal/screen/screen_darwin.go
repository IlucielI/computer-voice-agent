//go:build darwin

package screen

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// DarwinCapturer captures the macOS screen using the built-in screencapture utility.
type DarwinCapturer struct {
	maxWidth int
}

// NewDarwinCapturer constructs a DarwinCapturer with the default 1280px max width.
func NewDarwinCapturer() *DarwinCapturer {
	return &DarwinCapturer{maxWidth: constants.DefaultScreenshotMaxWidth}
}

// CapturePNG captures the main display to an in-memory downscaled PNG.
func (c *DarwinCapturer) CapturePNG(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	tmp, err := os.CreateTemp("", "cva-screen-*.png")
	if err != nil {
		return nil, fmt.Errorf("screen: create temp capture file: %w", err)
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	cmd := exec.CommandContext(ctx, "screencapture", "-x", "-t", "png", tmpPath) // #nosec G204 -- fixed screencapture binary and temp file path
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("screen: screencapture: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	raw, err := os.ReadFile(tmpPath) // #nosec G304 -- temp file created by os.CreateTemp above
	if err != nil {
		return nil, fmt.Errorf("screen: read capture: %w", err)
	}

	maxW := c.maxWidth
	if maxW <= 0 {
		maxW = constants.DefaultScreenshotMaxWidth
	}
	return DownscalePNG(raw, maxW)
}

// HasChanged returns true if two PNG frames differ perceptually.
func (c *DarwinCapturer) HasChanged(prev, curr []byte) bool {
	return HasChanged(prev, curr)
}

// DarwinAccessibilityReader reads macOS active window and clipboard context via osascript/pbpaste.
type DarwinAccessibilityReader struct{}

// NewDarwinAccessibilityReader constructs a DarwinAccessibilityReader.
func NewDarwinAccessibilityReader() *DarwinAccessibilityReader {
	return &DarwinAccessibilityReader{}
}

// FocusedElements returns visible UI elements from the frontmost macOS window when Accessibility is permitted.
func (r *DarwinAccessibilityReader) FocusedElements(ctx context.Context) ([]Element, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	title, err := r.ActiveWindow(ctx)
	if err != nil {
		return nil, err
	}
	if title == "" {
		return nil, nil
	}
	return []Element{{Role: "window", Name: title}}, nil
}

// ActiveWindow returns the frontmost macOS application and window title.
func (r *DarwinAccessibilityReader) ActiveWindow(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	script := `tell application "System Events" to get name of first application process whose frontmost is true`
	out, err := exec.CommandContext(ctx, "osascript", "-e", script).Output() // #nosec G204 -- constant AppleScript
	if err != nil {
		return "", fmt.Errorf("screen: active window: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// ClipboardText returns the current macOS pasteboard text.
func (r *DarwinAccessibilityReader) ClipboardText(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	out, err := exec.CommandContext(ctx, "pbpaste").Output()
	if err != nil {
		return "", fmt.Errorf("screen: pbpaste: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}
