package main

import (
	"context"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/control"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/kb"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/lightsim"
)

func newClockPage(w *window) gtk.Widgetter {
	page := adw.NewPreferencesPage()

	conn := adw.NewPreferencesGroup()
	conn.SetTitle("Keyboard")
	modeRow := adw.NewActionRow()
	modeRow.SetTitle("Connection")
	conn.Add(modeRow)
	w.onStatus = append(w.onStatus, func(st control.Status) {
		switch {
		case !st.Connected:
			modeRow.SetSubtitle("Not connected")
		case st.Mode == kb.Wired:
			modeRow.SetSubtitle("USB cable")
		default:
			modeRow.SetSubtitle("2.4G dongle")
		}
	})
	page.Add(conn)

	clock := adw.NewPreferencesGroup()
	clock.SetTitle("Clock")
	clock.SetDescription("Sets the clock on the keyboard's screen to this computer's local time.")
	last := adw.NewActionRow()
	last.SetTitle("Last synced")
	last.SetSubtitle("Not yet")
	clock.Add(last)
	page.Add(clock)

	sync := w.actionButton("Sync Time", false)
	sync.ConnectClicked(func() {
		var sent string
		w.run(func(ctx context.Context) error {
			t, err := w.ctrl.SyncTime(ctx)
			sent = t.Format("15:04:05")
			return err
		}, func(err error) {
			if err != nil {
				w.toast("Sync failed: " + err.Error())
				return
			}
			last.SetSubtitle(sent)
			w.toast("Clock set to " + sent)
		})
	})
	page.Add(buttonGroup(sync))
	return page
}

func newLightPage(w *window) gtk.Widgetter {
	st, _ := w.ctrl.State()
	l := st.Light

	page := adw.NewPreferencesPage()
	group := adw.NewPreferencesGroup()
	group.SetTitle("Lighting Effect")
	group.SetDescription("All values are sent together when you press Apply.")

	effect := adw.NewComboRow()
	effect.SetTitle("Effect")
	names := make([]string, len(kb.Effects))
	for i, n := range kb.Effects {
		names[i] = titleCase(n)
	}
	effect.SetModel(gtk.NewStringList(names))
	if l.Mode < len(names) {
		effect.SetSelected(uint(l.Mode))
	}
	group.Add(effect)

	colorful := adw.NewSwitchRow()
	colorful.SetTitle("Multicolour")
	colorful.SetSubtitle("Rainbow colours instead of the single colour below")
	colorful.SetActive(l.Colorful)
	group.Add(colorful)

	colorRow := adw.NewActionRow()
	colorRow.SetTitle("Colour")
	colorBtn := gtk.NewColorDialogButton(gtk.NewColorDialog())
	rgba := gdk.NewRGBA(float32(l.R)/255, float32(l.G)/255, float32(l.B)/255, 1)
	colorBtn.SetRGBA(&rgba)
	colorBtn.SetVAlign(gtk.AlignCenter)
	colorRow.AddSuffix(colorBtn)
	group.Add(colorRow)

	brightness := spinRow("Brightness", 0, 5, l.Brightness)
	speed := spinRow("Speed", 0, 5, l.Speed)
	direction := spinRow("Direction", 0, 3, l.Direction)
	group.Add(brightness)
	group.Add(speed)
	group.Add(direction)

	// the selection as it would be sent
	current := func() kb.Light {
		c := colorBtn.RGBA()
		return kb.Light{
			Mode:       int(effect.Selected()),
			Brightness: int(brightness.Value()),
			Speed:      int(speed.Value()),
			Direction:  int(direction.Value()),
			Colorful:   colorful.Active(),
			R:          byte(c.Red()*255 + 0.5),
			G:          byte(c.Green()*255 + 0.5),
			B:          byte(c.Blue()*255 + 0.5),
		}
	}

	preview := adw.NewPreferencesGroup()
	preview.SetTitle("Preview")
	kbd := newKeyboardPreview(current)
	hint := gtk.NewLabel("")
	hint.AddCSSClass("dim-label")
	hint.SetMarginTop(8)
	hint.SetWrap(true)
	updateHint := func() {
		text := "An approximation; the keyboard's own animation may differ."
		if lightsim.Reactive(int(effect.Selected())) {
			text += " This effect reacts to key presses: click the keys to try it."
		}
		hint.SetText(text)
	}
	effect.NotifyProperty("selected", updateHint)
	updateHint()
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(kbd.area)
	box.Append(hint)
	preview.Add(box)
	page.Add(preview)
	page.Add(group)

	apply := w.actionButton("Apply", false)
	apply.ConnectClicked(func() {
		l := current()
		w.run(func(ctx context.Context) error { return w.ctrl.SetLight(ctx, l) }, func(err error) {
			if err != nil {
				w.toast("Lighting failed: " + err.Error())
				return
			}
			w.toast("Lighting set to " + titleCase(kb.EffectName(l.Mode)))
		})
	})
	page.Add(buttonGroup(apply))
	return page
}

func newSettingsPage(w *window) gtk.Widgetter {
	st, _ := w.ctrl.State()
	s := st.Settings

	page := adw.NewPreferencesPage()
	group := adw.NewPreferencesGroup()
	group.SetTitle("System Settings")
	group.SetDescription("The keyboard has no way to report its settings, so these are the values last sent by preyon. All are sent together when you press Apply.")

	sleep := adw.NewComboRow()
	sleep.SetTitle("Sleep After")
	sleep.SetSubtitle("Wireless idle timeout")
	sleep.SetModel(gtk.NewStringList([]string{"Never", "1 minute", "5 minutes", "30 minutes"}))
	sleep.SetSelected(uint(max(0, min(3, s.Sleep))))
	group.Add(sleep)

	response := spinRow("Key Response Level", 1, 5, s.ResponseLevel)
	response.SetSubtitle("Debounce time: 1 is fastest; raise it if keys chatter")
	group.Add(response)

	fn := adw.NewComboRow()
	fn.SetTitle("Fn Switch Function")
	fn.SetSubtitle("Applies to remapped Fn-layer keys; no effect on the built-in Fn shortcuts")
	fn.SetModel(gtk.NewStringList([]string{"Momentary", "Toggle"}))
	if s.FnToggle {
		fn.SetSelected(1)
	}
	group.Add(fn)
	page.Add(group)

	locks := adw.NewPreferencesGroup()
	locks.SetTitle("Key Locks")
	win := switchRow("Disable Windows Key", s.DisableWin)
	altF4 := switchRow("Disable Alt+F4", s.DisableAltF4)
	altTab := switchRow("Disable Alt+Tab", s.DisableAltTab)
	locks.Add(win)
	locks.Add(altF4)
	locks.Add(altTab)
	page.Add(locks)

	apply := w.actionButton("Apply", false)
	apply.ConnectClicked(func() {
		s := kb.Settings{
			Sleep:         int(sleep.Selected()),
			ResponseLevel: int(response.Value()),
			FnToggle:      fn.Selected() == 1,
			DisableWin:    win.Active(),
			DisableAltF4:  altF4.Active(),
			DisableAltTab: altTab.Active(),
		}
		w.run(func(ctx context.Context) error { return w.ctrl.SetSettings(ctx, s) }, func(err error) {
			if err != nil {
				w.toast("Settings failed: " + err.Error())
				return
			}
			w.toast("Settings applied")
		})
	})
	page.Add(buttonGroup(apply))
	return page
}

func spinRow(title string, lo, hi, value int) *adw.SpinRow {
	r := adw.NewSpinRowWithRange(float64(lo), float64(hi), 1)
	r.SetTitle(title)
	r.SetValue(float64(max(lo, min(hi, value))))
	return r
}

func switchRow(title string, active bool) *adw.SwitchRow {
	r := adw.NewSwitchRow()
	r.SetTitle(title)
	r.SetActive(active)
	return r
}

// buttonGroup centres a button in its own preferences group.
func buttonGroup(b *gtk.Button) *adw.PreferencesGroup {
	g := adw.NewPreferencesGroup()
	g.Add(b)
	return g
}

func titleCase(s string) string {
	s = strings.ReplaceAll(s, "-", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
