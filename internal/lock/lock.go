// Package lock serialises access to the keyboard between preyon processes
// (CLI and GUI). Interleaved command steps from two processes make the
// keyboard drop both commands, so every operation holds this lock.
package lock

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type Lock struct{ f *os.File }

// Path is the lock file: $XDG_RUNTIME_DIR/preyon.lock or, when that is
// unset (e.g. under sudo), preyon/preyon.lock in the user's cache directory.
// A predictable name in the shared temp directory could be created first by
// another user to block us, so it is only used inside a private 0700
// directory that this user owns.
func Path() (string, error) {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "preyon.lock"), nil
	}
	if dir, err := os.UserCacheDir(); err == nil {
		dir = filepath.Join(dir, "preyon")
		if err := os.MkdirAll(dir, 0o700); err == nil {
			return filepath.Join(dir, "preyon.lock"), nil
		}
	}
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("preyon-%d", os.Getuid()))
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("lock: %w", err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return "", fmt.Errorf("lock: %w", err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.IsDir() || !ok || int(st.Uid) != os.Getuid() || fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("lock: %s is not a private directory owned by this user", dir)
	}
	return filepath.Join(dir, "preyon.lock"), nil
}

// Acquire takes the lock, waiting until it is free or ctx is done. onBusy
// (may be nil) is called once if another process holds the lock.
func Acquire(ctx context.Context, onBusy func()) (*Lock, error) {
	p, err := Path()
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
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
