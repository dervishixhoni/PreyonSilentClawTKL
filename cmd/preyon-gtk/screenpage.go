package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/control"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/kb"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/screen"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/state"
)

type screenPage struct {
	w        *window
	path     string
	prepared *control.Prepared
	gen      int // bumped on every new preview; stale work and timers stop

	// one PrepareScreen runs at a time; changes made meanwhile are prepared
	// once it finishes (only the newest generation is shown)
	preparing bool
	pending   bool

	fileRow   *adw.ActionRow
	choose    *gtk.Button
	picture   *gtk.Picture
	info      *gtk.Label
	fit       *adw.ComboRow
	fps       *adw.SpinRow
	maxFrames *adw.SpinRow
	upload    *gtk.Button
	cancel    *gtk.Button
	progress  *gtk.ProgressBar
	stop      context.CancelFunc // cancels a running upload
}

var fitModes = []string{"contain", "cover", "stretch"}

func newScreenPage(w *window) gtk.Widgetter {
	p := &screenPage{w: w}
	page := adw.NewPreferencesPage()

	img := adw.NewPreferencesGroup()
	img.SetTitle("Screen Image")
	img.SetDescription("A PNG, JPEG or animated GIF, scaled to the 160×96 screen. Uploading needs the USB cable.")
	p.fileRow = adw.NewActionRow()
	p.fileRow.SetTitle("File")
	p.fileRow.SetSubtitle("None chosen")
	p.choose = gtk.NewButtonWithLabel("Choose…")
	p.choose.SetVAlign(gtk.AlignCenter)
	p.choose.ConnectClicked(func() { p.chooseFile(p.choose) })
	p.fileRow.AddSuffix(p.choose)
	img.Add(p.fileRow)
	page.Add(img)

	prev := adw.NewPreferencesGroup()
	prev.SetTitle("Preview")
	p.picture = gtk.NewPicture()
	p.picture.SetSizeRequest(screen.Width*2, screen.Height*2)
	p.picture.SetContentFit(gtk.ContentFitContain)
	p.picture.SetCanShrink(false)
	p.picture.SetHAlign(gtk.AlignCenter)
	p.picture.AddCSSClass("card")
	p.info = gtk.NewLabel("Choose an image to preview it")
	p.info.AddCSSClass("dim-label")
	p.info.SetMarginTop(8)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(p.picture)
	box.Append(p.info)
	prev.Add(box)
	page.Add(prev)

	opts := adw.NewPreferencesGroup()
	opts.SetTitle("Options")
	p.fit = adw.NewComboRow()
	p.fit.SetTitle("Fit")
	p.fit.SetSubtitle("Contain adds bars, cover crops, stretch distorts")
	p.fit.SetModel(gtk.NewStringList([]string{"Contain", "Cover", "Stretch"}))
	p.fit.NotifyProperty("selected", p.refresh)
	opts.Add(p.fit)
	p.fps = spinRow("Frame Rate", 0, 60, 0)
	p.fps.SetSubtitle("Resample animations (0 keeps the original); fewer frames upload faster")
	p.fps.NotifyProperty("value", p.refresh)
	opts.Add(p.fps)
	p.maxFrames = spinRow("Maximum Frames", 1, screen.MaxFrames, screen.MaxFrames)
	p.maxFrames.NotifyProperty("value", p.refresh)
	opts.Add(p.maxFrames)
	page.Add(opts)

	actions := adw.NewPreferencesGroup()
	p.progress = gtk.NewProgressBar()
	p.progress.SetShowText(true)
	p.progress.SetVisible(false)
	p.progress.SetMarginBottom(12)
	actions.Add(p.progress)
	p.upload = w.actionButton("Upload to Keyboard", true)
	p.upload.ConnectClicked(p.startUpload)
	p.cancel = gtk.NewButtonWithLabel("Cancel Upload")
	p.cancel.AddCSSClass("pill")
	p.cancel.AddCSSClass("destructive-action")
	p.cancel.SetHAlign(gtk.AlignCenter)
	p.cancel.SetVisible(false)
	p.cancel.ConnectClicked(func() {
		if p.stop != nil {
			p.stop()
			p.cancel.SetSensitive(false)
		}
	})
	btns := gtk.NewBox(gtk.OrientationVertical, 6)
	btns.Append(p.upload)
	btns.Append(p.cancel)
	actions.Add(btns)
	page.Add(actions)

	p.restore()

	w.onStatus = append(w.onStatus, func(control.Status) { p.updateUpload() })
	w.onBusy = append(w.onBusy, func(bool) { p.updateUpload() })
	p.updateUpload()

	// an interrupted upload leaves the keyboard on its upload screen
	w.win.ConnectCloseRequest(func() bool {
		if p.stop != nil {
			w.toast("Cancel the upload before closing")
			return true
		}
		return false
	})
	return page
}

// restore loads the image and options used last time, if the file still exists.
func (p *screenPage) restore() {
	st, err := p.w.ctrl.State()
	if err != nil {
		return
	}
	sc := st.Screen
	if i := slices.Index(fitModes, sc.Fit); i >= 0 {
		p.fit.SetSelected(uint(i))
	}
	p.fps.SetValue(sc.FPS)
	if sc.MaxFrames > 0 {
		p.maxFrames.SetValue(float64(sc.MaxFrames))
	}
	if sc.Path == "" {
		return
	}
	if _, err := os.Stat(sc.Path); err != nil {
		p.fileRow.SetSubtitle("None chosen (" + filepath.Base(sc.Path) + " no longer exists)")
		return
	}
	p.path = sc.Path
	p.fileRow.SetSubtitle(filepath.Base(p.path))
	p.refresh()
}

func (p *screenPage) updateUpload() {
	ok := p.w.ready() && p.w.status.Mode == kb.Wired && p.prepared != nil
	p.upload.SetSensitive(ok)
	switch {
	case p.w.status.Connected && p.w.status.Mode != kb.Wired:
		p.upload.SetTooltipText("Screen upload needs the USB cable")
	default:
		p.upload.SetTooltipText("")
	}
}

// chooseFile opens the file dialog. On GNOME the dialog is Files (Nautilus)
// started through the desktop portal, which can take a few seconds to
// appear, so the button shows that it is working until the dialog closes.
func (p *screenPage) chooseFile(btn *gtk.Button) {
	btn.SetSensitive(false)
	btn.SetLabel("Opening…")
	dlg := gtk.NewFileDialog()
	dlg.SetTitle("Choose an Image")
	filter := gtk.NewFileFilter()
	filter.SetName("Images")
	for _, m := range []string{"image/png", "image/jpeg", "image/gif"} {
		filter.AddMIMEType(m)
	}
	dlg.SetDefaultFilter(filter)
	dlg.Open(context.Background(), &p.w.win.Window, func(res gio.AsyncResulter) {
		btn.SetSensitive(true)
		btn.SetLabel("Choose…")
		f, err := dlg.OpenFinish(res)
		if err != nil || f == nil {
			return // dismissed
		}
		p.path = f.Path()
		p.fileRow.SetSubtitle(filepath.Base(p.path))
		p.refresh()
	})
}

func (p *screenPage) options() control.ScreenOptions {
	return control.ScreenOptions{
		Fit:       fitModes[min(int(p.fit.Selected()), len(fitModes)-1)],
		FPS:       p.fps.Value(),
		MaxFrames: int(p.maxFrames.Value()),
	}
}

// prepareDelay debounces option changes (e.g. scrolling the frame rate) so
// only the final value is decoded and encoded.
const prepareDelay = 250 // ms

// refresh re-prepares the image with the current options in the background
// and restarts the preview animation.
func (p *screenPage) refresh() {
	if p.path == "" || p.stop != nil {
		return
	}
	p.gen++
	gen := p.gen
	p.info.SetText("Loading…")
	glib.TimeoutAdd(prepareDelay, func() bool {
		if gen == p.gen {
			p.prepare()
		}
		return false
	})
}

// prepare saves the current choice and prepares it, unless a prepare is
// still running; then it runs again when that one finishes.
func (p *screenPage) prepare() {
	if p.preparing {
		p.pending = true
		return
	}
	gen, path, opts := p.gen, p.path, p.options()
	if err := p.w.ctrl.SaveScreen(state.Screen{Path: path, Fit: opts.Fit, FPS: opts.FPS, MaxFrames: opts.MaxFrames}); err != nil {
		p.w.toast("Cannot remember the image: " + err.Error())
	}
	p.preparing = true
	go func() {
		prep, err := control.PrepareScreen(path, opts)
		var textures []*gdk.MemoryTexture
		if err == nil {
			for _, f := range prep.Frames {
				rgba := screen.PreviewImage(f.Img)
				textures = append(textures, gdk.NewMemoryTexture(screen.Width, screen.Height,
					gdk.MemoryR8G8B8A8, glib.NewBytes(rgba.Pix), uint(rgba.Stride)))
			}
		}
		glib.IdleAdd(func() {
			p.preparing = false
			if p.pending {
				p.pending = false
				p.prepare()
			}
			if gen != p.gen {
				return
			}
			if err != nil {
				p.prepared = nil
				p.info.SetText("Cannot load image: " + err.Error())
				p.picture.SetPaintable(nil)
				p.updateUpload()
				return
			}
			p.prepared = prep
			p.info.SetText(describe(prep))
			p.updateUpload()
			p.animate(gen, textures, 0)
		})
	}()
}

// animate shows frame i and schedules the next with the frame's keyboard delay.
func (p *screenPage) animate(gen int, textures []*gdk.MemoryTexture, i int) {
	if gen != p.gen || p.prepared == nil {
		return
	}
	p.picture.SetPaintable(textures[i])
	if len(textures) < 2 {
		return
	}
	delay := screen.KeyboardDelayMs(p.prepared.Frames[i].DelayMs)
	glib.TimeoutAdd(uint(delay), func() bool {
		p.animate(gen, textures, (i+1)%len(textures))
		return false
	})
}

func describe(prep *control.Prepared) string {
	s := fmt.Sprintf("%d frame(s)", len(prep.Frames))
	if len(prep.Frames) != prep.LoadedFrames {
		s = fmt.Sprintf("%d of %d frames", len(prep.Frames), prep.LoadedFrames)
	}
	if len(prep.Frames) > 1 {
		s += fmt.Sprintf(" · %.1f s loop", float64(prep.LoopMs())/1000)
	}
	return s + fmt.Sprintf(" · %d KiB · upload about %s", len(prep.Blob)/1024, eta(prep.UploadSeconds()))
}

func eta(sec float64) string {
	if sec < 60 {
		return fmt.Sprintf("%.0f s", sec+0.5)
	}
	return fmt.Sprintf("%d min %02d s", int(sec)/60, int(sec)%60)
}

func (p *screenPage) startUpload() {
	prep := p.prepared
	if prep == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.stop = cancel
	p.cancel.SetSensitive(true)
	p.cancel.SetVisible(true)
	p.progress.SetFraction(0)
	p.progress.SetText("Starting…")
	p.progress.SetVisible(true)
	p.w.ctrl.OnRecovering = func() {
		glib.IdleAdd(func() { p.progress.SetText("Cancelled: restoring a still frame…") })
	}
	p.w.setBusy(+1)
	// the upload sends p.prepared; changing the file or options meanwhile
	// would show (and remember) a choice that is not what gets uploaded
	p.setEditable(false)

	go func() {
		err := p.w.ctrl.UploadScreen(ctx, context.Background(), prep, func(done, total int) {
			glib.IdleAdd(func() {
				p.progress.SetFraction(float64(done) / float64(total))
				p.progress.SetText(fmt.Sprintf("%d / %d chunks", done, total))
			})
		})
		glib.IdleAdd(func() {
			cancel()
			p.stop = nil
			p.w.ctrl.OnRecovering = nil
			p.cancel.SetVisible(false)
			p.progress.SetVisible(false)
			p.setEditable(true)
			p.w.setBusy(-1)
			var rerr *control.RecoveryError
			switch {
			case errors.As(err, &rerr):
				p.w.toast(rerr.Error())
			case errors.Is(err, context.Canceled):
				p.w.toast("Upload cancelled; the screen shows the first frame")
			case err != nil:
				p.w.toast("Upload failed: " + err.Error())
			default:
				p.w.toast("Uploaded to the keyboard")
			}
		})
	}()
}

// setEditable enables or disables choosing a file and changing the options.
func (p *screenPage) setEditable(on bool) {
	p.choose.SetSensitive(on)
	p.fit.SetSensitive(on)
	p.fps.SetSensitive(on)
	p.maxFrames.SetSensitive(on)
}
