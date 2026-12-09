// Command preyon-gtk is the GTK 4 / libadwaita GUI for the PREYON Silent Claw
// TKL. It shares all keyboard logic with the CLI through internal/control.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/control"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/kb"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/udev"
)

const appID = "io.github.dervishixhoni.Preyon"

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println("preyon-gtk", version)
		return
	}
	// Run as root via pkexec from the "Set up access" banner; no GTK here.
	if len(os.Args) == 2 && os.Args[1] == "--setup-udev" {
		res, err := udev.Setup(udev.DefaultPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		fmt.Printf("added %d rule(s), removed %d\n", len(res.Added), len(res.Removed))
		return
	}

	// gotk4 routes GLib messages through slog; keep info chatter (e.g. Vulkan
	// driver selection) out of the terminal unless GLib debugging is on.
	if os.Getenv("G_MESSAGES_DEBUG") == "" {
		slog.SetLogLoggerLevel(slog.LevelWarn)
	}

	app := adw.NewApplication(appID, gio.ApplicationFlagsNone)
	app.ConnectActivate(func() {
		if w := app.ActiveWindow(); w != nil {
			w.Present()
			return
		}
		newWindow(app).win.Present()
	})
	os.Exit(app.Run(os.Args))
}

type window struct {
	win    *adw.ApplicationWindow
	toasts *adw.ToastOverlay
	banner *adw.Banner
	ctrl   *control.Controller
	status control.Status

	// pages react to connection changes and busy state
	onStatus []func(control.Status)
	busy     int
	onBusy   []func(busy bool)
}

func newWindow(app *adw.Application) *window {
	w := &window{ctrl: &control.Controller{}}
	w.ctrl.OnWait = func() { glib.IdleAdd(func() { w.toast("Keyboard is asleep: press any key on it") }) }
	w.ctrl.OnBusy = func() { glib.IdleAdd(func() { w.toast("Waiting for another preyon process to finish") }) }

	w.win = adw.NewApplicationWindow(&app.Application)
	w.win.SetTitle("Preyon")
	w.win.SetDefaultSize(560, 720)

	stack := adw.NewViewStack()
	stack.AddTitledWithIcon(newClockPage(w), "clock", "Clock", "preferences-system-time-symbolic")
	stack.AddTitledWithIcon(newLightPage(w), "light", "Lighting", "display-brightness-symbolic")
	stack.AddTitledWithIcon(newSettingsPage(w), "settings", "Settings", "preferences-system-symbolic")
	stack.AddTitledWithIcon(newScreenPage(w), "screen", "Screen", "image-x-generic-symbolic")

	switcher := adw.NewViewSwitcher()
	switcher.SetStack(stack)
	switcher.SetPolicy(adw.ViewSwitcherPolicyWide)
	header := adw.NewHeaderBar()
	header.SetTitleWidget(switcher)

	w.banner = adw.NewBanner("")
	w.banner.ConnectButtonClicked(w.setupAccess)

	view := adw.NewToolbarView()
	view.AddTopBar(header)
	view.AddTopBar(w.banner)
	view.SetContent(stack)

	w.toasts = adw.NewToastOverlay()
	w.toasts.SetChild(view)
	w.win.SetContent(w.toasts)

	w.refreshStatus()
	glib.TimeoutSecondsAdd(2, func() bool {
		w.refreshStatus()
		return true
	})
	return w
}

func (w *window) toast(msg string) { w.toasts.AddToast(adw.NewToast(msg)) }

// refreshStatus polls the USB bus (hotplug, cable/dongle switch) and updates
// the banner and pages.
func (w *window) refreshStatus() {
	st, _ := w.ctrl.Status()
	changed := st.Connected != w.status.Connected || st.Mode != w.status.Mode || st.Accessible != w.status.Accessible
	w.status = st
	switch {
	case !st.Connected:
		w.banner.SetTitle("Keyboard not found: connect the USB cable or the 2.4G dongle")
		w.banner.SetButtonLabel("")
		w.banner.SetRevealed(true)
	case !st.Accessible:
		w.banner.SetTitle("No permission to access the keyboard")
		w.banner.SetButtonLabel("Set Up Access")
		w.banner.SetRevealed(true)
	default:
		w.banner.SetRevealed(false)
	}
	if changed {
		for _, f := range w.onStatus {
			f(st)
		}
	}
}

// ready reports whether keyboard actions can run now.
func (w *window) ready() bool { return w.status.Connected && w.status.Accessible && w.busy == 0 }

// run executes op in the background with the UI marked busy, then calls done
// (on the GTK thread) with the result.
func (w *window) run(op func(ctx context.Context) error, done func(error)) {
	w.setBusy(+1)
	go func() {
		err := op(context.Background())
		glib.IdleAdd(func() {
			w.setBusy(-1)
			done(err)
		})
	}()
}

func (w *window) setBusy(delta int) {
	w.busy += delta
	for _, f := range w.onBusy {
		f(w.busy > 0)
	}
}

// actionButton is a button that is only clickable when the keyboard is ready
// (and, with needsCable, connected by USB cable).
func (w *window) actionButton(label string, needsCable bool) *gtk.Button {
	b := gtk.NewButtonWithLabel(label)
	b.AddCSSClass("pill")
	b.AddCSSClass("suggested-action")
	b.SetHAlign(gtk.AlignCenter)
	update := func() {
		b.SetSensitive(w.ready() && (!needsCable || w.status.Mode == kb.Wired))
	}
	w.onStatus = append(w.onStatus, func(control.Status) { update() })
	w.onBusy = append(w.onBusy, func(bool) { update() })
	update()
	return b
}

// setupAccess installs the udev rule as root through polkit (pkexec).
func (w *window) setupAccess() {
	exe, err := os.Executable()
	if err != nil {
		w.toast("Cannot find the preyon-gtk executable")
		return
	}
	exe, safe := setupBinary(exe)
	if !safe {
		// e.g. scripts/install-gtk.sh puts it in ~/.local/bin, where any program
		// running as this user could replace what pkexec then runs as root
		w.toast("Note: running a preyon-gtk that is not root-owned as root; install the package to avoid this")
	}
	w.banner.SetSensitive(false)
	go func() {
		out, err := exec.Command("pkexec", exe, "--setup-udev").CombinedOutput()
		glib.IdleAdd(func() {
			w.banner.SetSensitive(true)
			if err != nil {
				w.toast(fmt.Sprintf("Setup failed: %v %s", err, out))
				return
			}
			w.toast("Access set up")
			w.refreshStatus()
		})
	}()
}

// setupBinary picks the program pkexec runs as root: this executable if only
// root can modify it, otherwise an installed root-owned preyon-gtk, otherwise
// this executable (safe is then false).
func setupBinary(exe string) (path string, safe bool) {
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	for _, p := range []string{exe, "/usr/bin/preyon-gtk", "/usr/local/bin/preyon-gtk"} {
		if rootOnly(p) && rootOnly(filepath.Dir(p)) {
			return p, true
		}
	}
	return exe, false
}

// rootOnly reports whether path is owned by root and not writable by group or others.
func rootOnly(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0 && fi.Mode().Perm()&0o022 == 0
}
