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

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/kb"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/screen"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/state"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/udev"
)

func cmdSetupUdev(args []string) error {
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

	devs, err := udev.Find()
	if err != nil {
		return err
	}
	if len(devs) == 0 {
		return fmt.Errorf("no %q device found on the USB bus; connect the keyboard (cable or dongle)", udev.ProductPrefix)
	}
	var rules []string
	for _, d := range devs {
		r, err := udev.Rule(d)
		if err != nil {
			return err
		}
		fmt.Printf("found %s:%s %q\n", d.VendorID, d.ProductID, d.Product)
		rules = append(rules, r)
	}
	if *printOnly {
		fmt.Println(strings.Join(rules, "\n"))
		return nil
	}
	if os.Geteuid() != 0 {
		exe, _ := os.Executable()
		return fmt.Errorf("writing %s needs root; run: sudo %s setup-udev", *path, exe)
	}
	added, removed, err := udev.Install(*path, rules)
	if err != nil {
		return err
	}
	for _, r := range removed {
		fmt.Printf("removed old rule: %s\n", r)
	}
	if len(added) == 0 {
		fmt.Printf("%s already has the rule\n", *path)
	} else {
		fmt.Printf("added %d rule(s) to %s\n", len(added), *path)
	}
	if err := udev.Reload(); err != nil {
		return err
	}
	fmt.Println("udev reloaded; preyon now works without sudo")
	return nil
}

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

Global flags:
  -v              print raw packets
  -n              dry run: print packets, send nothing
  -device PATH    force a hidraw node (default: auto-detect)
  -wait DURATION  2.4G: keep retrying until the keyboard wakes (default 60s)

Run 'preyon <command> -h' for command flags.
`

func main() {
	g := flag.NewFlagSet("preyon", flag.ExitOnError)
	g.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	verbose := g.Bool("v", false, "")
	dry := g.Bool("n", false, "")
	devPath := g.String("device", "", "")
	wait := g.Duration("wait", 60*time.Second, "")
	g.Parse(os.Args[1:])
	if g.NArg() == 0 {
		g.Usage()
		os.Exit(2)
	}
	cmd, args := g.Arg(0), g.Args()[1:]

	switch cmd {
	case "devices":
		check(devices())
		return
	case "setup-udev":
		check(cmdSetupUdev(args))
		return
	}

	run, ok := map[string]func(*app, []string) error{
		"time":     withKeyboard(cmdTime),
		"light":    withKeyboard(cmdLight),
		"settings": withKeyboard(cmdSettings),
		"screen":   cmdScreen,
	}[cmd]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		g.Usage()
		os.Exit(2)
	}
	a := &app{verbose: *verbose, dry: *dry, devPath: *devPath, wait: *wait}
	err := run(a, args)
	a.close()
	check(err)
}

// app holds the global flags and opens the keyboard only when a command needs it.
type app struct {
	verbose, dry bool
	devPath      string
	wait         time.Duration
	k            *kb.Keyboard
}

func (a *app) keyboard() (*kb.Keyboard, error) {
	if a.k != nil {
		return a.k, nil
	}
	k, err := kb.Open(a.devPath)
	if err != nil {
		return nil, err
	}
	k.Verbose, k.DryRun, k.Wait = a.verbose, a.dry, a.wait
	a.k = k
	return k, nil
}

func (a *app) close() {
	if a.k != nil {
		a.k.Close()
	}
}

func withKeyboard(f func(*kb.Keyboard, []string) error) func(*app, []string) error {
	return func(a *app, args []string) error {
		k, err := a.keyboard()
		if err != nil {
			return err
		}
		return f(k, args)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func devices() error {
	infos, err := kb.Devices()
	if err != nil {
		return err
	}
	if len(infos) == 0 {
		return fmt.Errorf("keyboard not found")
	}
	for _, i := range infos {
		fmt.Printf("%-12s iface %d  usage page 0x%04X  %q\n", i.Path, i.Interface, i.UsagePage(), i.Product)
	}
	if k, err := kb.Open(""); err == nil {
		fmt.Printf("mode: %s, control interface: %s\n", k.Mode, k.Info.Path)
	}
	return nil
}

func cmdTime(k *kb.Keyboard, args []string) error {
	f := flag.NewFlagSet("time", flag.ExitOnError)
	slot := f.Int("slot", 1, "value the vendor app sends as 'selected screen item + 1'")
	f.Parse(args)
	var sent time.Time
	err := k.SendFunc(func() kb.Command {
		sent = time.Now()
		return kb.TimeSync(sent, byte(*slot))
	})
	if err != nil {
		return err
	}
	if !k.DryRun {
		fmt.Printf("time set to %s (%s)\n", sent.Format("2006-01-02 15:04:05"), k.Mode)
	}
	return nil
}

func cmdLight(k *kb.Keyboard, args []string) error {
	st, err := state.Load()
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
	if err := inRange("brightness", l.Brightness, 0, 5); err != nil {
		return err
	}
	if err := inRange("speed", l.Speed, 0, 5); err != nil {
		return err
	}
	if err := inRange("mode", l.Mode, 0, 255); err != nil {
		return err
	}
	if err := k.Send(kb.LightMode(l)); err != nil {
		return err
	}
	if !k.DryRun {
		st.Light = l
		if err := state.Save(st); err != nil {
			return fmt.Errorf("save state: %w", err)
		}
		fmt.Printf("light: mode %d, brightness %d, speed %d, direction %d, colorful %v, colour %02X%02X%02X\n",
			l.Mode, l.Brightness, l.Speed, l.Direction, l.Colorful, l.R, l.G, l.B)
	}
	return nil
}

var sleepNames = []string{"off", "1m", "5m", "30m"}

func cmdSettings(k *kb.Keyboard, args []string) error {
	st, err := state.Load()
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
	if err := inRange("response", s.ResponseLevel, 1, 5); err != nil {
		return err
	}
	if err := k.Send(kb.SystemSettings(s)); err != nil {
		return err
	}
	if !k.DryRun {
		st.Settings = s
		if err := state.Save(st); err != nil {
			return fmt.Errorf("save state: %w", err)
		}
		fmt.Printf("settings: sleep %s, response level %d, fn %s, win-lock %s, altf4-lock %s, alttab-lock %s\n",
			sleepNames[clamp(s.Sleep, 0, 3)], s.ResponseLevel, *fn, onOff(s.DisableWin), onOff(s.DisableAltF4), onOff(s.DisableAltTab))
	}
	return nil
}

func inRange(name string, v, lo, hi int) error {
	if v < lo || v > hi {
		return fmt.Errorf("%s must be %d-%d, got %d", name, lo, hi, v)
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

func cmdScreen(a *app, args []string) error {
	f := flag.NewFlagSet("screen", flag.ExitOnError)
	f.Usage = func() {
		fmt.Fprint(os.Stderr, "Usage: preyon screen [flags] IMAGE\n"+
			"  IMAGE: PNG, JPEG or (animated) GIF, scaled to 160x96. USB cable only.\n\n")
		f.PrintDefaults()
	}
	fit := f.String("fit", "contain", "scaling: contain (letterbox), cover (crop) or stretch")
	delay := f.Int("delay", 100, "frame delay in ms for still images, or for every GIF frame with -force-delay")
	force := f.Bool("force-delay", false, "use -delay for every GIF frame")
	fps := f.Float64("fps", 0, "resample the animation to this frame rate (fewer frames, faster upload)")
	maxFrames := f.Int("max-frames", screen.MaxFrames, "keep at most this many evenly spaced frames (1-255)")
	preview := f.String("preview", "", "write what would be uploaded to this GIF file and exit (no upload)")
	slot := f.Int("slot", 1, "screen slot (the vendor app uses 1)")
	f.Parse(args)
	if f.NArg() != 1 {
		f.Usage()
		os.Exit(2)
	}
	if err := inRange("max-frames", *maxFrames, 1, screen.MaxFrames); err != nil {
		return err
	}

	// check the connection before spending time on the image
	var k *kb.Keyboard
	if *preview == "" {
		var err error
		if k, err = a.keyboard(); err != nil {
			return err
		}
		if k.Mode != kb.Wired && !k.DryRun {
			return fmt.Errorf("screen upload only works over the USB cable (the vendor app disables it for 2.4G)")
		}
	}

	frames, err := screen.Load(f.Arg(0), *delay, *fit)
	if err != nil {
		return err
	}
	loaded, loadedMs := len(frames), screen.TotalMs(frames)
	if *force {
		for i := range frames {
			frames[i].DelayMs = *delay
		}
	}
	if *fps > 0 {
		frames = screen.Resample(frames, *fps)
	}
	frames = screen.Limit(frames, *maxFrames)
	if n := screen.ClampDelays(frames); n > 0 {
		fmt.Printf("note: %d frame delay(s) clamped to %d-%d ms\n", n, screen.MinDelayMs, screen.MaxDelayMs)
	}
	if len(frames) != loaded {
		fmt.Printf("frames: %d -> %d (loop %d ms -> %d ms)\n", loaded, len(frames), loadedMs, screen.TotalMs(frames))
	}

	if *preview != "" {
		out, err := os.Create(*preview)
		if err != nil {
			return err
		}
		if err := screen.WritePreview(out, frames); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		blob, err := screen.Encode(frames)
		if err != nil {
			return err
		}
		fmt.Printf("preview written to %s: %d frame(s), %d ms loop; upload would be %d KiB, about %s\n",
			*preview, len(frames), screen.TotalMs(frames), len(blob)/1024, eta(screen.UploadSeconds(len(blob))))
		return nil
	}

	blob, err := screen.Encode(frames)
	if err != nil {
		return err
	}
	fmt.Printf("uploading %d frame(s), %d KiB, about %s\n", len(frames), len(blob)/1024, eta(screen.UploadSeconds(len(blob))))

	// First Ctrl+C: stop after the current chunk and end the transfer cleanly.
	// Restoring the default handler right away makes a second Ctrl+C exit at once.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()

	bar := newProgressBar(os.Stdout)
	err = k.UploadScreen(ctx, blob, byte(*slot), bar.update)
	bar.finish()
	if errors.Is(err, context.Canceled) {
		fmt.Println("cancelled; uploading the first frame so the screen leaves upload mode (Ctrl+C again to skip)")
		if rerr := recoverScreen(k, frames[0], byte(*slot)); rerr != nil {
			return fmt.Errorf("could not restore the screen (%v); run any 'preyon screen' upload to fix it", rerr)
		}
		fmt.Println("screen shows the first frame as a still image")
		os.Exit(130)
	}
	if err == nil && !k.DryRun {
		fmt.Println("done")
	}
	return err
}

// recoverScreen uploads a single still frame after a cancelled upload. The
// keyboard ignores commands for a moment after an aborted transfer, so retry.
func recoverScreen(k *kb.Keyboard, f screen.Frame, slot byte) error {
	f.DelayMs = 100
	blob, err := screen.Encode([]screen.Frame{f})
	if err != nil {
		return err
	}
	for attempt := 1; ; attempt++ {
		err = k.UploadScreen(context.Background(), blob, slot, nil)
		if err == nil || attempt == 5 {
			return err
		}
		time.Sleep(time.Second)
	}
}

func eta(sec float64) string {
	if sec < 60 {
		return fmt.Sprintf("%.0fs", math.Ceil(sec))
	}
	return fmt.Sprintf("%dm%02ds", int(sec)/60, int(sec)%60)
}
