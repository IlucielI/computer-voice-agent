//go:build windows

// Package lockfile provides a single-instance advisory file lock.
package lockfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/windows"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// Lock represents an exclusive advisory lock held on a filesystem path.
type Lock struct {
	mu       sync.Mutex
	file     *os.File
	path     string
	released bool
}

// DefaultPath returns %LocalAppData%\computer-voice-agent\agent.lock.
func DefaultPath() (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolve user cache dir: %w", err)
	}
	return filepath.Join(cacheDir, constants.AppName, constants.DefaultLockFile), nil
}

// Acquire opens path, acquires a non-blocking exclusive lock via LockFileEx, and writes the current PID.
func Acquire(path string) (*Lock, error) {
	if path == "" {
		return nil, errors.New("lockfile path must not be empty")
	}
	cleanPath := filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(cleanPath), 0o750); err != nil {
		return nil, fmt.Errorf("create lockfile dir: %w", err)
	}

	f, err := os.OpenFile(cleanPath, os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- explicit lockfile path
	if err != nil {
		return nil, fmt.Errorf("open lockfile %s: %w", cleanPath, err)
	}

	var ol windows.Overlapped
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY)
	if err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &ol); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("another instance of %s is already running (lock %s): %w", constants.AppName, cleanPath, err)
	}

	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	_ = f.Sync()

	return &Lock{
		file: f,
		path: cleanPath,
	}, nil
}

// Path returns the filesystem path of the lockfile.
func (l *Lock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Release unlocks and removes the lockfile. Calling Release multiple times is safe.
func (l *Lock) Release() error {
	if l == nil {
		return nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.released || l.file == nil {
		return nil
	}
	l.released = true

	var ol windows.Overlapped
	unlockErr := windows.UnlockFileEx(windows.Handle(l.file.Fd()), 0, 1, 0, &ol)
	closeErr := l.file.Close()
	removeErr := os.Remove(l.path)
	if errors.Is(removeErr, os.ErrNotExist) {
		removeErr = nil
	}

	return errors.Join(unlockErr, closeErr, removeErr)
}
