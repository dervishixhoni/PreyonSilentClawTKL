// Package state remembers the last values sent to the keyboard. The keyboard
// has no known "read settings" command and every write replaces all fields,
// so partial updates from the CLI are merged with these saved values.
package state

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/kb"
)

type State struct {
	Light    kb.Light    `json:"light"`
	Settings kb.Settings `json:"settings"`
	Screen   Screen      `json:"screen"`
}

// Screen is the image last chosen in the GTK app and its options.
type Screen struct {
	Path      string  `json:"path,omitempty"`
	Fit       string  `json:"fit,omitempty"`
	FPS       float64 `json:"fps,omitempty"`
	MaxFrames int     `json:"max_frames,omitempty"`
}

var mu sync.Mutex // serialises Update within this process; the lock file serialises processes

func path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "preyon", "state.json"), nil
}

func Load() (State, error) {
	s := State{Light: kb.DefaultLight, Settings: kb.DefaultSettings}
	p, err := path()
	if err != nil {
		return s, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

// Save writes the state atomically (temporary file, fsync, rename), so a
// reader in another process or a crash never sees a partial file.
func Save(s State) error {
	p, err := path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".state-*.json") // mode 0600
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Update loads the state, applies fn and saves it. A lock file next to the
// state keeps a concurrent CLI and GUI from overwriting each other's changes.
func Update(fn func(*State)) error {
	mu.Lock()
	defer mu.Unlock()
	unlock, err := lockFile()
	if err != nil {
		return err
	}
	defer unlock()
	s, err := Load()
	if err != nil {
		return err
	}
	fn(&s)
	return Save(s)
}

func lockFile() (unlock func(), err error) {
	p, err := path()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
