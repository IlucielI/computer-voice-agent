// Package browser defines the Chrome DevTools Protocol (CDP) fast-path interface for web automation.
package browser

import "context"

// Driver controls a browser instance directly via CDP/DOM without relying solely on screen coordinates.
type Driver interface {
	Open(ctx context.Context, url string) error
	Click(ctx context.Context, selector string) error
	Type(ctx context.Context, selector, text string) error
}

// TextExtractor optionally extracts visible text from a DOM element matching selector.
type TextExtractor interface {
	ExtractText(ctx context.Context, selector string) (string, error)
}
