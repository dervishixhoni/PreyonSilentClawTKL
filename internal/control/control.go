// Package control is the shared backend of the CLI and the GUI: it opens the
// keyboard under the inter-process lock, validates and remembers settings, and
// runs the screen pipeline. It never prints; callers get results and hooks.
package control

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/hidraw"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/kb"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/lock"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/state"
)

// Controller runs keyboard operations. The zero value works: auto-detected
// device, 60 s dongle wait, no hooks.
type Controller struct {
	DevicePath string        // force a hidraw node ("" = auto-detect)
	DryRun     bool          // log packets instead of sending them
	Wait       time.Duration // 2.4G: how long to wait for a sleeping keyboard (0 = 60 s)

	Log    func(format string, a ...any) // packet-level debug output
	OnWait func()                        // keyboard asleep (2.4G), waiting for it
	OnBusy func()                        // another preyon process is using the keyboard
	// OnRecovering: a screen upload was cancelled; a still frame is being
	// uploaded so the keyboard leaves its upload screen.
	OnRecovering func()
}

// ErrNotFound means no keyboard is connected.
var ErrNotFound = errors.New("keyboard not found")

// Status describes the connected keyboard without opening it.
type Status struct {
	Connected  bool
	Accessible bool // this user may open the keyboard (udev rule installed)
	Mode       kb.Mode
	Product    string
	Interfaces []hidraw.Info
}

// Status reads sysfs and test-opens the control node; it is cheap enough to
// poll for hotplug.
func (c *Controller) Status() (Status, error) {
	infos, err := kb.Devices()
	if err != nil || len(infos) == 0 {
		return Status{}, err
	}
	k, err := kb.Open(c.DevicePath)
	if err != nil {
		return Status{Interfaces: infos}, err
	}
	st := Status{Connected: true, Mode: k.Mode, Product: k.Info.Product, Interfaces: infos}
	if d, err := hidraw.Open(k.Info.Path); err == nil {
		d.Close()
		st.Accessible = true
	}
	return st, nil
}

// withKeyboard holds the lock and an open keyboard for the duration of fn.
func (c *Controller) withKeyboard(ctx context.Context, fn func(*kb.Keyboard) error) error {
	l, err := lock.Acquire(ctx, c.OnBusy)
	if err != nil {
		return err
	}
	defer l.Release()
	k, err := kb.Open(c.DevicePath)
	if err != nil {
		return err
	}
	defer k.Close()
	k.DryRun, k.Log, k.OnWait = c.DryRun, c.Log, c.OnWait
	if c.Wait > 0 {
		k.Wait = c.Wait
	}
	return fn(k)
}

// SyncTime sets the screen clock to the local time and returns the time sent.
func (c *Controller) SyncTime(ctx context.Context) (time.Time, error) {
	var sent time.Time
	err := c.withKeyboard(ctx, func(k *kb.Keyboard) error {
		return k.SendFunc(ctx, func() kb.Command {
			sent = time.Now()
			return kb.TimeSync(sent, 1)
		})
	})
	return sent, err
}

// State returns the last values sent by preyon (defaults if none).
func (c *Controller) State() (state.State, error) { return state.Load() }

// ValidateLight checks the ranges the keyboard accepts.
func ValidateLight(l kb.Light) error {
	if err := inRange("mode", l.Mode, 0, 255); err != nil {
		return err
	}
	if err := inRange("brightness", l.Brightness, 0, 5); err != nil {
		return err
	}
	return inRange("speed", l.Speed, 0, 5)
}

// SetLight applies a lighting effect and remembers it.
func (c *Controller) SetLight(ctx context.Context, l kb.Light) error {
	if err := ValidateLight(l); err != nil {
		return err
	}
	// saved under the keyboard lock, so the state matches the last write
	return c.withKeyboard(ctx, func(k *kb.Keyboard) error {
		if err := k.Send(ctx, kb.LightMode(l)); err != nil {
			return err
		}
		return c.save(func(s *state.State) { s.Light = l })
	})
}

// ValidateSettings checks the ranges the keyboard accepts.
func ValidateSettings(s kb.Settings) error {
	if err := inRange("sleep", s.Sleep, 0, 3); err != nil {
		return err
	}
	return inRange("response", s.ResponseLevel, 1, 5)
}

// SetSettings applies all system settings at once and remembers them.
func (c *Controller) SetSettings(ctx context.Context, s kb.Settings) error {
	if err := ValidateSettings(s); err != nil {
		return err
	}
	return c.withKeyboard(ctx, func(k *kb.Keyboard) error {
		if err := k.Send(ctx, kb.SystemSettings(s)); err != nil {
			return err
		}
		return c.save(func(st *state.State) { st.Settings = s })
	})
}

func (c *Controller) save(update func(*state.State)) error {
	if c.DryRun {
		return nil
	}
	if err := state.Update(update); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	return nil
}

// SaveScreen remembers the image chosen for the screen and its options.
func (c *Controller) SaveScreen(s state.Screen) error {
	return c.save(func(st *state.State) { st.Screen = s })
}

func inRange(name string, v, lo, hi int) error {
	if v < lo || v > hi {
		return fmt.Errorf("%s must be %d-%d, got %d", name, lo, hi, v)
	}
	return nil
}
