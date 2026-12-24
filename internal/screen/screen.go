// Package screen defines interfaces for low-latency screen capture and OS accessibility tree reading.
package screen

import "context"

// Element represents an interactive UI node from the OS accessibility tree.
type Element struct {
	Role   string
	Name   string
	X      int
	Y      int
	Width  int
	Height int
}

// Capturer captures compressed screen frames and computes perceptual diffs.
type Capturer interface {
	CapturePNG(ctx context.Context) ([]byte, error)
	HasChanged(prev, curr []byte) bool
}

// AccessibilityReader reads the active window's UI tree via OS-native APIs (AT-SPI, AXUIElement, UIAutomation).
type AccessibilityReader interface {
	FocusedElements(ctx context.Context) ([]Element, error)
}

// WindowContextReader reads the active window title/application and clipboard text.
type WindowContextReader interface {
	ActiveWindow(ctx context.Context) (string, error)
	ClipboardText(ctx context.Context) (string, error)
}
