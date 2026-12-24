//go:build windows

package input

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

var sendKeysReplacer = strings.NewReplacer(
	"{", "{{}",
	"}", "{}}",
	"+", "{+}",
	"^", "{^}",
	"%", "{%}",
	"~", "{~}",
	"(", "{(}",
	")", "{)}",
)

// WindowsController simulates mouse and keyboard events on Windows via PowerShell + user32.dll / SendKeys.
type WindowsController struct{}

// NewWindowsController constructs a WindowsController.
func NewWindowsController() *WindowsController {
	return &WindowsController{}
}

// Click moves the cursor to (x, y) and performs a left mouse click.
func (c *WindowsController) Click(ctx context.Context, x, y int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	script := fmt.Sprintf(
		`Add-Type 'using System; using System.Runtime.InteropServices; public class M { [DllImport("user32.dll")] public static extern bool SetCursorPos(int X, int Y); [DllImport("user32.dll")] public static extern void mouse_event(int f, int dx, int dy, int c, int e); }'; `+
			`[void][M]::SetCursorPos(%d,%d); [M]::mouse_event(0x02,0,0,0,0); [M]::mouse_event(0x04,0,0,0,0)`,
		x, y,
	)
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script) // #nosec G204 -- integer coordinates
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("input: windows click: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// TypeText types text into the focused Windows window using SendKeys.
func (c *WindowsController) TypeText(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if text == "" {
		return nil
	}
	escaped := strings.ReplaceAll(sendKeysReplacer.Replace(text), "'", "''")
	script := fmt.Sprintf(
		`Add-Type -AssemblyName System.Windows.Forms; [System.Windows.Forms.SendKeys]::SendWait('%s')`,
		escaped,
	)
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script) // #nosec G204 -- single-quote escaped text
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("input: windows type: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Hotkey sends a key combination using Windows SendKeys syntax.
func (c *WindowsController) Hotkey(ctx context.Context, keys ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(keys) == 0 {
		return errors.New("input: hotkey requires at least one key")
	}

	var prefix strings.Builder
	for _, k := range keys[:len(keys)-1] {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "ctrl", "control":
			prefix.WriteByte('^')
		case "shift":
			prefix.WriteByte('+')
		case "alt":
			prefix.WriteByte('%')
		}
	}
	last := strings.ReplaceAll(keys[len(keys)-1], "'", "''")
	script := fmt.Sprintf(
		`Add-Type -AssemblyName System.Windows.Forms; [System.Windows.Forms.SendKeys]::SendWait('%s%s')`,
		prefix.String(), last,
	)
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script) // #nosec G204 -- escaped SendKeys sequence
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("input: windows hotkey: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Scroll sends vertical mouse wheel events on Windows.
func (c *WindowsController) Scroll(ctx context.Context, _, dy int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dy == 0 {
		return nil
	}
	wheelDelta := -dy * 120
	script := fmt.Sprintf(
		`Add-Type 'using System; using System.Runtime.InteropServices; public class W { [DllImport("user32.dll")] public static extern void mouse_event(int f, int dx, int dy, int c, int e); }'; `+
			`[W]::mouse_event(0x0800,0,0,%d,0)`,
		wheelDelta,
	)
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script) // #nosec G204 -- integer wheel delta
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("input: windows scroll: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// WindowsPanicListener is a Windows PanicListener placeholder that honors context cancellation.
type WindowsPanicListener struct{}

// NewWindowsPanicListener constructs a WindowsPanicListener.
func NewWindowsPanicListener() *WindowsPanicListener {
	return &WindowsPanicListener{}
}

// Listen waits until ctx is canceled.
func (l *WindowsPanicListener) Listen(ctx context.Context, _ func()) error {
	<-ctx.Done()
	return ctx.Err()
}
