// Package input defines OS-agnostic mouse, keyboard, and global panic-hotkey interfaces.
package input

import "context"

// Controller simulates desktop pointer and keyboard events.
type Controller interface {
	Click(ctx context.Context, x, y int) error
	TypeText(ctx context.Context, text string) error
	Hotkey(ctx context.Context, keys ...string) error
	Scroll(ctx context.Context, dx, dy int) error
}

// PanicListener watches for the global panic hotkey and triggers cancellation.
type PanicListener interface {
	Listen(ctx context.Context, onPanic func()) error
}
