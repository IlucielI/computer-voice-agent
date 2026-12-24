//go:build windows

package screen

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// WindowsCapturer captures the Windows desktop screen using PowerShell and System.Drawing.
type WindowsCapturer struct {
	maxWidth int
}

// NewWindowsCapturer constructs a WindowsCapturer with the default 1280px max width.
func NewWindowsCapturer() *WindowsCapturer {
	return &WindowsCapturer{maxWidth: constants.DefaultScreenshotMaxWidth}
}

// CapturePNG captures the primary Windows screen into an in-memory downscaled PNG.
func (c *WindowsCapturer) CapturePNG(ctx context.Context) ([]byte, error) {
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

	psScript := fmt.Sprintf(
		`Add-Type -AssemblyName System.Windows.Forms,System.Drawing; `+
			`$b=[System.Windows.Forms.Screen]::PrimaryScreen.Bounds; `+
			`$bmp=New-Object System.Drawing.Bitmap($b.Width,$b.Height); `+
			`$g=[System.Drawing.Graphics]::FromImage($bmp); `+
			`$g.CopyFromScreen($b.Location,[System.Drawing.Point]::Empty,$b.Size); `+
			`$bmp.Save('%s',[System.Drawing.Imaging.ImageFormat]::Png); `+
			`$g.Dispose(); $bmp.Dispose()`,
		strings.ReplaceAll(tmpPath, "'", "''"),
	)
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", psScript) // #nosec G204 -- temp path from os.CreateTemp
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("screen: windows capture: %w (%s)", err, strings.TrimSpace(string(out)))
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
func (c *WindowsCapturer) HasChanged(prev, curr []byte) bool {
	return HasChanged(prev, curr)
}

// WindowsAccessibilityReader reads Windows active window and clipboard context.
type WindowsAccessibilityReader struct{}

// NewWindowsAccessibilityReader constructs a WindowsAccessibilityReader.
func NewWindowsAccessibilityReader() *WindowsAccessibilityReader {
	return &WindowsAccessibilityReader{}
}

// FocusedElements returns the active window element when available.
func (r *WindowsAccessibilityReader) FocusedElements(ctx context.Context) ([]Element, error) {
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

// ActiveWindow returns the current foreground window title on Windows.
func (r *WindowsAccessibilityReader) ActiveWindow(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	script := `Add-Type 'using System; using System.Runtime.InteropServices; using System.Text; public class W { [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow(); [DllImport("user32.dll")] public static extern int GetWindowText(IntPtr h, StringBuilder s, int c); }'; $h=[W]::GetForegroundWindow(); $sb=New-Object System.Text.StringBuilder 256; [void][W]::GetWindowText($h,$sb,256); $sb.ToString()`
	out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script).Output() // #nosec G204 -- constant script
	if err != nil {
		return "", fmt.Errorf("screen: active window: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// ClipboardText returns the current Windows clipboard text.
func (r *WindowsAccessibilityReader) ClipboardText(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", "Get-Clipboard").Output()
	if err != nil {
		return "", fmt.Errorf("screen: get clipboard: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}
