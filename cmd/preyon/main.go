// Command preyon controls a PREYON Silent Claw TKL keyboard on Linux.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/control"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/kb"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/screen"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/udev"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `preyon - PREYON Silent Claw TKL control (wired USB or 2.4G dongle)

Usage:
  preyon [global flags] <command> [flags]

Commands:
  setup-udev allow your user to access the keyboard (run once with sudo)
  devices    list the keyboard's HID interfaces
  time       sync the screen clock to the local time
  light      set the built-in lighting effect
  settings   set sleep time, key response, Fn mode, key locks
  screen     upload an image or animated GIF to the screen (USB cable only)
  version    print the version

Global flags:
  -v              print raw packets
  -n              dry run: print packets, send nothing
  -device PATH    force a hidraw node (default: auto-detect)
  -wait DURATION  2.4G: keep retrying until the keyboard wakes (default 60s)
  -version        print the version

Run 'preyon <command> -h' for command flags.
`

func main() {
	g := flag.NewFlagSet("preyon", flag.ExitOnError)
	g.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	verbose := g.Bool("v", false, "")
	dry := g.Bool("n", false, "")
	devPath := g.String("device", "", "")
	wait := g.Duration("wait", 60*time.Second, "")
	showVersion := g.Bool("version", false, "")
	g.Parse(os.Args[1:])
	if *showVersion || g.Arg(0) == "version" {
		fmt.Println("preyon", version)
		return
	}
	if g.NArg() == 0 {
		g.Usage()
		os.Exit(2)
	}
	cmd, args := g.Arg(0), g.Args()[1:]

	run, ok := map[string]func(*control.Controller, []string) error{
		"setup-udev": cmdSetupUdev,
		"devices":    cmdDevices,
		"time":       cmdTime,
		"light":      cmdLight,
		"settings":   cmdSettings,
		"screen":     cmdScreen,
	}[cmd]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		g.Usage()
		os.Exit(2)
	}
	c := &control.Controller{
		DevicePath: *devPath,
		DryRun:     *dry,
		Wait:       *wait,
		OnWait:     func() { fmt.Println("waiting for keyboard (press any key on it to wake it up)...") },
		OnBusy:     func() { fmt.Println("another preyon process is using the keyboard; waiting...") },
	}
	if *verbose || *dry {
		c.Log = func(format string, a ...any) { fmt.Printf(format+"\n", a...) }
	}
	check(run(c, args))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// interruptible returns a context cancelled by the first Ctrl+C and one
// cancelled by the second; a third Ctrl+C exits immediately.
func interruptible() (first, second context.Context, stop func()) {
	first, cancel1 := context.WithCancel(context.Background())
	second, cancel2 := context.WithCancel(context.Background())
	sigs := make(chan os.Signal, 3)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		n := 0
		for range sigs {
			n++
			switch n {
			case 1:
				cancel1()
			case 2:
				cancel2()
			default:
				os.Exit(130)
			}
		}
	}()
	return first, second, func() { signal.Stop(sigs); cancel1(); cancel2() }
}

func cmdSetupUdev(_ *control.Controller, args []string) error {
	f := flag.NewFlagSet("setup-udev", flag.ExitOnError)
	f.Usage = func() {
		fmt.Fprint(os.Stderr, "Usage: sudo preyon setup-udev [flags]\n"+
			"  writes a udev rule for the connected keyboard (IDs read from the USB bus).\n"+
			"  Run it once with the cable and once with the dongle to cover both.\n\n")
		f.PrintDefaults()
	}
	printOnly := f.Bool("print", false, "only print the rule, don't install it")
	path := f.String("file", udev.DefaultPath, "rule file to write")
	f.Parse(args)

	if *printOnly || os.Geteuid() != 0 {
		devs, err := udev.Find()
		if err != nil {
			return err
		}
		if len(devs) == 0 {
			return fmt.Errorf("no %q device found on the USB bus; connect the keyboard (cable or dongle)", udev.ProductPrefix)
		}
		rules, err := udev.Rules(devs)
		if err != nil {
			return err
		}
		if *printOnly {
			fmt.Println(strings.Join(rules, "\n"))
			return nil
		}
		exe, _ := os.Executable()
		return fmt.Errorf("writing %s needs root; run: sudo %s setup-udev", *path, exe)
	}
	res, err := udev.Setup(*path)
	for _, d := range res.Found {
		fmt.Printf("found %s:%s %q\n", d.VendorID, d.ProductID, d.Product)
	}
	for _, r := range res.Removed {
		fmt.Printf("removed old rule: %s\n", r)
	}
	if err != nil {
		return err
	}
	if len(res.Added) == 0 {
		fmt.Printf("%s already has the rule\n", *path)
	} else {
		fmt.Printf("added %d rule(s) to %s\n", len(res.Added), *path)
	}
	fmt.Println("udev reloaded; preyon now works without sudo")
	return nil
}

func cmdDevices(c *control.Controller, _ []string) error {
	st, err := c.Status()
	if len(st.Interfaces) == 0 {
		if err != nil {
			return err
		}
		return control.ErrNotFound
	}
	for _, i := range st.Interfaces {
		fmt.Printf("%-12s iface %d  usage page 0x%04X  %q\n", i.Path, i.Interface, i.UsagePage(), i.Product)
	}
	if st.Connected {
		fmt.Printf("mode: %s\n", st.Mode)
	}
	return err
}

func cmdTime(c *control.Controller, args []string) error {
	f := flag.NewFlagSet("time", flag.ExitOnError)
	f.Parse(args)
	ctx, _, stop := interruptible()
	defer stop()
	sent, err := c.SyncTime(ctx)
	if err != nil {
		return err
	}
	if !c.DryRun {
		fmt.Printf("time set to %s\n", sent.Format("2006-01-02 15:04:05"))
	}
	return nil
}

func cmdLight(c *control.Controller, args []string) error {
	st, err := c.State()
	if err != nil {
		return fmt.Errorf("load state: %w", err)
	}
	l := st.Light
	f := flag.NewFlagSet("light", flag.ExitOnError)
	f.Usage = func() {
		fmt.Fprint(os.Stderr, "Usage: preyon light [off] [flags]\n  unspecified flags keep the last value sent by this tool\n\n")
		f.PrintDefaults()
	}
	mode := f.String("mode", kb.EffectName(l.Mode), "effect name or number (see -list)")
	list := f.Bool("list", false, "list the effects and exit")
	f.IntVar(&l.Brightness, "brightness", l.Brightness, "brightness 0-5")
	f.IntVar(&l.Speed, "speed", l.Speed, "speed 0-5")
	f.IntVar(&l.Direction, "direction", l.Direction, "effect direction")
	color := f.String("color", "", "single colour as RRGGBB (disables -colorful)")
	f.BoolVar(&l.Colorful, "colorful", l.Colorful, "multicolour/rainbow")
	f.Parse(args)
	if *list {
		for i, n := range kb.Effects {
			fmt.Printf("%2d  %s\n", i, n)
		}
		return nil
	}
	if l.Mode, err = kb.ParseEffect(*mode); err != nil {
		return err
	}
	if f.Arg(0) == "off" {
		l.Mode = 0
	}
	if *color != "" {
		b, err := hex.DecodeString(strings.TrimPrefix(*color, "#"))
		if err != nil || len(b) != 3 {
			return fmt.Errorf("bad -color %q, want RRGGBB", *color)
		}
		l.R, l.G, l.B, l.Colorful = b[0], b[1], b[2], false
	}
	ctx, _, stop := interruptible()
	defer stop()
	if err := c.SetLight(ctx, l); err != nil {
		return err
	}
	if !c.DryRun {
		fmt.Printf("light: %s, brightness %d, speed %d, direction %d, colorful %v, colour %02X%02X%02X\n",
			kb.EffectName(l.Mode), l.Brightness, l.Speed, l.Direction, l.Colorful, l.R, l.G, l.B)
	}
	return nil
}

var sleepNames = []string{"off", "1m", "5m", "30m"}

func cmdSettings(c *control.Controller, args []string) error {
	st, err := c.State()
	if err != nil {
		return fmt.Errorf("load state: %w", err)
	}
	s := st.Settings
	f := flag.NewFlagSet("settings", flag.ExitOnError)
	f.Usage = func() {
		fmt.Fprint(os.Stderr, "Usage: preyon settings [flags]\n  all settings are sent together; unspecified flags keep the last value sent by this tool\n\n")
		f.PrintDefaults()
	}
	sleep := f.String("sleep", sleepNames[clamp(s.Sleep, 0, 3)], "sleep timeout: off, 1m, 5m, 30m")
	f.IntVar(&s.ResponseLevel, "response", s.ResponseLevel, "key response (debounce) level 1-5, 1 = fastest")
	fn := f.String("fn", map[bool]string{false: "momentary", true: "toggle"}[s.FnToggle], "Fn layer switch function: momentary or toggle (no visible effect on the built-in Fn shortcuts)")
	win := f.String("win-lock", onOff(s.DisableWin), "disable Windows key: on/off")
	altf4 := f.String("altf4-lock", onOff(s.DisableAltF4), "disable Alt+F4: on/off")
	alttab := f.String("alttab-lock", onOff(s.DisableAltTab), "disable Alt+Tab: on/off")
	f.Parse(args)

	s.Sleep = -1
	for i, n := range sleepNames {
		if *sleep == n {
			s.Sleep = i
		}
	}
	if s.Sleep < 0 {
		if v, err := strconv.Atoi(*sleep); err == nil {
			s.Sleep = v
		} else {
			return fmt.Errorf("bad -sleep %q, want off, 1m, 5m or 30m", *sleep)
		}
	}
	switch *fn {
	case "momentary":
		s.FnToggle = false
	case "toggle":
		s.FnToggle = true
	default:
		return fmt.Errorf("bad -fn %q, want momentary or toggle", *fn)
	}
	for _, p := range []struct {
		name string
		v    string
		dst  *bool
	}{{"win-lock", *win, &s.DisableWin}, {"altf4-lock", *altf4, &s.DisableAltF4}, {"alttab-lock", *alttab, &s.DisableAltTab}} {
		b, err := parseOnOff(p.v)
		if err != nil {
			return fmt.Errorf("-%s: %w", p.name, err)
		}
		*p.dst = b
	}
	ctx, _, stop := interruptible()
	defer stop()
	if err := c.SetSettings(ctx, s); err != nil {
		return err
	}
	if !c.DryRun {
		fmt.Printf("settings: sleep %s, response level %d, fn %s, win-lock %s, altf4-lock %s, alttab-lock %s\n",
			sleepNames[clamp(s.Sleep, 0, 3)], s.ResponseLevel, *fn, onOff(s.DisableWin), onOff(s.DisableAltF4), onOff(s.DisableAltTab))
	}
	return nil
}

func clamp(v, lo, hi int) int { return max(lo, min(hi, v)) }

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func parseOnOff(s string) (bool, error) {
	switch s {
	case "on", "true", "1":
		return true, nil
	case "off", "false", "0":
		return false, nil
	}
	return false, fmt.Errorf("want on or off, got %q", s)
}

func cmdScreen(c *control.Controller, args []string) error {
	f := flag.NewFlagSet("screen", flag.ExitOnError)
	f.Usage = func() {
		fmt.Fprint(os.Stderr, "Usage: preyon screen [flags] IMAGE\n"+
			"  IMAGE: PNG, JPEG or (animated) GIF, scaled to 160x96. USB cable only.\n\n")
		f.PrintDefaults()
	}
	var o control.ScreenOptions
	f.StringVar(&o.Fit, "fit", "contain", "scaling: contain (letterbox), cover (crop) or stretch")
	f.IntVar(&o.DelayMs, "delay", 100, "frame delay in ms for still images, or for every GIF frame with -force-delay")
	f.BoolVar(&o.ForceDelay, "force-delay", false, "use -delay for every GIF frame")
	f.Float64Var(&o.FPS, "fps", 0, "resample the animation to this frame rate (fewer frames, faster upload)")
	f.IntVar(&o.MaxFrames, "max-frames", screen.MaxFrames, "keep at most this many evenly spaced frames (1-255)")
	preview := f.String("preview", "", "write what would be uploaded to this GIF file and exit (no upload)")
	f.Parse(args)
	if f.NArg() != 1 {
		f.Usage()
		os.Exit(2)
	}

	// check the connection before spending time on the image
	if *preview == "" {
		st, err := c.Status()
		if err != nil {
			return err
		}
		if !st.Connected {
			return control.ErrNotFound
		}
		if st.Mode != kb.Wired && !c.DryRun {
			return control.ErrScreenNeedsCable
		}
	}

	p, err := control.PrepareScreen(f.Arg(0), o)
	if err != nil {
		return err
	}
	if p.Clamped > 0 {
		fmt.Printf("note: %d frame delay(s) clamped to %d-%d ms\n", p.Clamped, screen.MinDelayMs, screen.MaxDelayMs)
	}
	if len(p.Frames) != p.LoadedFrames {
		fmt.Printf("frames: %d -> %d (loop %d ms -> %d ms)\n", p.LoadedFrames, len(p.Frames), p.LoadedMs, p.LoopMs())
	}

	if *preview != "" {
		out, err := os.Create(*preview)
		if err != nil {
			return err
		}
		if err := p.WritePreview(out); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		fmt.Printf("preview written to %s: %d frame(s), %d ms loop; upload would be %d KiB, about %s\n",
			*preview, len(p.Frames), p.LoopMs(), len(p.Blob)/1024, eta(p.UploadSeconds()))
		return nil
	}

	fmt.Printf("uploading %d frame(s), %d KiB, about %s\n", len(p.Frames), len(p.Blob)/1024, eta(p.UploadSeconds()))
	// First Ctrl+C stops the upload and restores a still frame; a second one
	// skips that recovery; a third exits immediately.
	ctx, recoverCtx, stop := interruptible()
	defer stop()
	bar := newProgressBar(os.Stdout)
	recovered := false
	c.OnRecovering = func() {
		recovered = true
		bar.finish()
		fmt.Println("cancelled; uploading the first frame so the screen leaves upload mode (Ctrl+C again to skip)")
	}
	err = c.UploadScreen(ctx, recoverCtx, p, bar.update)
	if !recovered {
		bar.finish()
	}
	var rerr *control.RecoveryError
	switch {
	case errors.As(err, &rerr):
		return rerr
	case errors.Is(err, context.Canceled):
		if recovered {
			fmt.Println("screen shows the first frame as a still image")
		} else {
			fmt.Println("cancelled")
		}
		os.Exit(130)
	case err != nil:
		return err
	}
	if !c.DryRun {
		fmt.Println("done")
	}
	return nil
}

func eta(sec float64) string {
	if sec < 60 {
		return fmt.Sprintf("%.0fs", math.Ceil(sec))
	}
	return fmt.Sprintf("%dm%02ds", int(sec)/60, int(sec)%60)
}
