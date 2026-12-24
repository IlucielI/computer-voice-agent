//go:build unix

package lockfile

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLockfile_AcquireContentionAndRelease(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "nested", "agent.lock")

	first, err := Acquire(lockPath)
	if err != nil {
		t.Fatalf("first Acquire failed: %v", err)
	}
	if first.Path() != lockPath {
		t.Fatalf("expected path %q, got %q", lockPath, first.Path())
	}

	second, err := Acquire(lockPath)
	if err == nil {
		_ = second.Release()
		t.Fatal("expected second Acquire to fail while lock is held")
	}
	if !strings.Contains(err.Error(), "already running") {
		t.Fatalf("expected clear contention error, got: %v", err)
	}

	if err := first.Release(); err != nil {
		t.Fatalf("first Release failed: %v", err)
	}
	// Idempotent second release.
	if err := first.Release(); err != nil {
		t.Fatalf("second Release failed: %v", err)
	}

	reacquired, err := Acquire(lockPath)
	if err != nil {
		t.Fatalf("re-Acquire after Release failed: %v", err)
	}
	if err := reacquired.Release(); err != nil {
		t.Fatalf("reacquired Release failed: %v", err)
	}
}

func TestLockfile_EmptyPathRejected(t *testing.T) {
	if _, err := Acquire(""); err == nil {
		t.Fatal("expected error for empty lockfile path")
	}
}
