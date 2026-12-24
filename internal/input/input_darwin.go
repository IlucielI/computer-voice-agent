//go:build darwin

package input

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// DarwinController simulates mouse and keyboard events on macOS via osascript / cliclick.
type DarwinController struct{}

// NewDarwinController constructs a DarwinController.
func NewDarwinController() *DarwinController {
	return &DarwinController{}
}

// Click clicks at screen coordinates (x, y) using cliclick when available.
func (c *DarwinController) Click(ctx context.Context, x, y int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := exec.LookPath("cliclick"); err != nil {
		return fmt.Errorf("input: cliclick not installed for macOS pointer click (%d,%d): %w", x, y, err)
	}
	cmd := exec.CommandContext(ctx, "cliclick", fmt.Sprintf("c:%d,%d", x, y)) // #nosec G204 -- integer coordinates formatted
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("input: cliclick: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// TypeText types text into the focused macOS application using System Events.
func (c *DarwinController) TypeText(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if text == "" {
		return nil
	}
	escaped := escapeAppleScriptString(text)
	script := fmt.Sprintf(`tell application "System Events" to keystroke "%s"`, escaped)
	cmd := exec.CommandContext(ctx, "osascript", "-e", script) // #nosec G204 -- escaped AppleScript literal
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("input: osascript type: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Hotkey presses a key combination on macOS via System Events.
func (c *DarwinController) Hotkey(ctx context.Context, keys ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(keys) == 0 {
		return errors.New("input: hotkey requires at least one key")
	}

	var mods []string
	key := keys[len(keys)-1]
	for _, k := range keys[:len(keys)-1] {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "ctrl", "control":
			mods = append(mods, "control down")
		case "shift":
			mods = append(mods, "shift down")
		case "alt", "option":
			mods = append(mods, "option down")
		case "cmd", "command", "super", "meta":
			mods = append(mods, "command down")
		}
	}

	escaped := escapeAppleScriptString(key)
	script := fmt.Sprintf(`tell application "System Events" to keystroke "%s"`, escaped)
	if len(mods) > 0 {
		script = fmt.Sprintf(`tell application "System Events" to keystroke "%s" using {%s}`, escaped, strings.Join(mods, ", "))
	}
	cmd := exec.CommandContext(ctx, "osascript", "-e", script) // #nosec G204 -- escaped AppleScript literal
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("input: osascript hotkey: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Scroll scrolls by (dx, dy) notches on macOS.
func (c *DarwinController) Scroll(ctx context.Context, dx, dy int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dy == 0 && dx == 0 {
		return nil
	}
	keyCode := 125 // Down arrow
	steps := dy
	if dy < 0 {
		keyCode = 126 // Up arrow
		steps = -dy
	}
	script := fmt.Sprintf(`tell application "System Events" to repeat %d times
key code %d
end repeat`, steps, keyCode)
	cmd := exec.CommandContext(ctx, "osascript", "-e", script) // #nosec G204 -- integer key code and count
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("input: osascript scroll: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// DarwinPanicListener is a macOS PanicListener placeholder that honors context cancellation.
type DarwinPanicListener struct{}

// NewDarwinPanicListener constructs a DarwinPanicListener.
func NewDarwinPanicListener() *DarwinPanicListener {
	return &DarwinPanicListener{}
}

// Listen waits until ctx is canceled.
func (l *DarwinPanicListener) Listen(ctx context.Context, _ func()) error {
	<-ctx.Done()
	return ctx.Err()
}

func escapeAppleScriptString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, `"`, `\"`)
}
