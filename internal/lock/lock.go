// Package lock serialises access to the keyboard between preyon processes
// (CLI and GUI). Interleaved command steps from two processes make the
// keyboard drop both commands, so every operation holds this lock.
package lock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type Lock struct{ f *os.File }

// Path is the lock file: $XDG_RUNTIME_DIR/preyon.lock, or a per-user file in
// the temp directory when XDG_RUNTIME_DIR is unset.
func Path() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "preyon.lock")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("preyon-%d.lock", os.Getuid()))
}

// Acquire takes the lock, waiting until it is free or ctx is done. onBusy
// (may be nil) is called once if another process holds the lock.
func Acquire(ctx context.Context, onBusy func()) (*Lock, error) {
	f, err := os.OpenFile(Path(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}
	notified := false
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return &Lock{f: f}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, fmt.Errorf("lock: %w", err)
		}
		if !notified && onBusy != nil {
			onBusy()
			notified = true
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Release frees the lock.
func (l *Lock) Release() {
	if l != nil && l.f != nil {
		syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
		l.f.Close()
		l.f = nil
	}
}
