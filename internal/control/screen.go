package control

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/kb"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/screen"
)

// ScreenOptions control how an image is turned into screen frames.
type ScreenOptions struct {
	Fit        string  // contain (default), cover or stretch
	DelayMs    int     // still images, or every frame with ForceDelay (0 = 100)
	ForceDelay bool    // use DelayMs for every GIF frame
	FPS        float64 // resample to this frame rate (0 = keep)
	MaxFrames  int     // keep at most this many frames (0 = keyboard limit)
}

// Prepared is an image ready to upload.
type Prepared struct {
	Frames       []screen.Frame
	Blob         []byte
	LoadedFrames int // frames in the source file
	LoadedMs     int // source loop length
	Clamped      int // frame delays clamped to the keyboard's range
}

// LoopMs is the length of one animation loop as uploaded.
func (p *Prepared) LoopMs() int { return screen.TotalMs(p.Frames) }

// UploadSeconds estimates the upload time over the cable.
func (p *Prepared) UploadSeconds() float64 { return screen.UploadSeconds(len(p.Blob)) }

// PrepareScreen loads, scales, re-times and encodes an image or GIF.
func PrepareScreen(path string, o ScreenOptions) (*Prepared, error) {
	if o.Fit == "" {
		o.Fit = "contain"
	}
	switch o.Fit {
	case "contain", "cover", "stretch":
	default:
		return nil, fmt.Errorf("fit must be contain, cover or stretch, got %q", o.Fit)
	}
	if o.DelayMs <= 0 {
		o.DelayMs = 100
	}
	if o.MaxFrames == 0 {
		o.MaxFrames = screen.MaxFrames
	}
	if err := inRange("max-frames", o.MaxFrames, 1, screen.MaxFrames); err != nil {
		return nil, err
	}
	frames, err := screen.Load(path, o.DelayMs, o.Fit)
	if err != nil {
		return nil, err
	}
	p := &Prepared{LoadedFrames: len(frames), LoadedMs: screen.TotalMs(frames)}
	if o.ForceDelay {
		for i := range frames {
			frames[i].DelayMs = o.DelayMs
		}
	}
	if o.FPS > 0 {
		frames = screen.Resample(frames, o.FPS)
	}
	frames = screen.Limit(frames, o.MaxFrames)
	p.Clamped = screen.ClampDelays(frames)
	p.Frames = frames
	if p.Blob, err = screen.Encode(frames); err != nil {
		return nil, err
	}
	return p, nil
}

// WritePreview writes the prepared frames as a GIF at screen resolution.
func (p *Prepared) WritePreview(w io.Writer) error { return screen.WritePreview(w, p.Frames) }

// ErrScreenNeedsCable: the screen can only be written over the USB cable.
var ErrScreenNeedsCable = errors.New("screen upload only works over the USB cable (the vendor app disables it for 2.4G)")

// UploadScreen sends a prepared image. progress (may be nil) is called after
// every 4 KiB chunk.
//
// If ctx is cancelled the transfer stops, and the keyboard would stay on its
// upload screen; UploadScreen then uploads the first frame as a still image
// (using recoverCtx, so the recovery can be skipped separately) and returns an
// error wrapping context.Canceled. A *RecoveryError means that failed too.
func (c *Controller) UploadScreen(ctx, recoverCtx context.Context, p *Prepared, progress func(done, total int)) error {
	return c.withKeyboard(ctx, func(k *kb.Keyboard) error {
		if k.Mode != kb.Wired && !k.DryRun {
			return ErrScreenNeedsCable
		}
		err := k.UploadScreen(ctx, p.Blob, 1, progress)
		if !errors.Is(err, context.Canceled) {
			return err
		}
		if c.OnRecovering != nil {
			c.OnRecovering()
		}
		if rerr := recoverScreen(recoverCtx, k, p.Frames[0]); rerr != nil {
			return &RecoveryError{Err: rerr}
		}
		return err
	})
}

// RecoveryError: an upload was cancelled and restoring a still frame failed,
// so the keyboard stays on its upload screen until the next complete upload.
type RecoveryError struct{ Err error }

func (e *RecoveryError) Error() string {
	return fmt.Sprintf("upload cancelled and the screen could not be restored (%v); run any screen upload to fix it", e.Err)
}
func (e *RecoveryError) Unwrap() []error { return []error{context.Canceled, e.Err} }

// recoverScreen uploads a single still frame after a cancelled upload. The
// keyboard ignores commands for a moment after an aborted transfer, so retry.
func recoverScreen(ctx context.Context, k *kb.Keyboard, f screen.Frame) error {
	f.DelayMs = 100
	blob, err := screen.Encode([]screen.Frame{f})
	if err != nil {
		return err
	}
	for attempt := 1; ; attempt++ {
		err = k.UploadScreen(ctx, blob, 1, nil)
		if err == nil || attempt == 5 || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
