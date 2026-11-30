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

var mu sync.Mutex // serialises Update within this process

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

func Save(s State) error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, append(b, '\n'), 0o644)
}

// Update loads the state, applies fn and saves it.
func Update(fn func(*State)) error {
	mu.Lock()
	defer mu.Unlock()
	s, err := Load()
	if err != nil {
		return err
	}
	fn(&s)
	return Save(s)
}
