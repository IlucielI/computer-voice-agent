//go:build !linux

package audio

import "context"

// EnsurePulseAEC is a no-op on non-Linux platforms.
func EnsurePulseAEC(_ context.Context) (bool, error) {
	return false, nil
}

