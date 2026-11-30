package kb

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// TimeSync sets the clock shown on the keyboard's screen.
// Vendor app: 0x423b10 (wired), 0x423c40 (dongle).
//
// slot is what the app fills in from the selected screen item (index+1); 1 works.
func TimeSync(now time.Time, slot byte) Command {
	t := [8]byte{
		byte(now.Year() % 100), byte(now.Month()), byte(now.Day()),
		byte(now.Hour()), byte(now.Minute()), byte(now.Second()),
		0, byte(now.Weekday()), // Weekday: Sunday = 0, same as Windows SYSTEMTIME
	}
	c := Command{
		Name:        "time",
		WiredCmd:    0x28,
		WiredHeader: map[int]byte{8: 0x01},
		DongleCmd:   0x0c,
	}
	c.Data[0], c.Data[1], c.Data[2] = 0x00, slot, 0x5a
	copy(c.Data[3:11], t[:])
	c.Data[62], c.Data[63] = 0xaa, 0x55 // wired: terminator at the end of the packet

	var d [64]byte // dongle: same layout, terminator at offset 14
	copy(d[:11], c.Data[:11])
	d[14], d[15] = 0xaa, 0x55
	c.DongleData = &d
	return c
}

// Light is a built-in lighting effect configuration (t_light_data in the app).
type Light struct {
	Mode       int  `json:"mode"`       // 0 = off, 1..N = effect
	Brightness int  `json:"brightness"` // 0..5
	Speed      int  `json:"speed"`      // 0..5
	Direction  int  `json:"direction"`
	Colorful   bool `json:"colorful"` // multicolour instead of the single colour
	R          byte `json:"r"`
	G          byte `json:"g"`
	B          byte `json:"b"`
}

// Effects are the built-in lighting effects by mode number, named as in the
// vendor app's language file (strings 521-539). 10 (static) and 16 (breath)
// were confirmed on the keyboard.
var Effects = []string{
	"off", "rolling", "rotating", "explode", "launch", "ripples", "flowing",
	"pulsating", "tilt", "shuttle", "static", "single-on", "single-off",
	"glittering", "falling", "colourful", "breath", "spectrum", "outward", "scrolling",
}

// EffectName returns the name for a mode number, or the number itself.
func EffectName(mode int) string {
	if mode >= 0 && mode < len(Effects) {
		return Effects[mode]
	}
	return strconv.Itoa(mode)
}

// ParseEffect accepts an effect name or number.
func ParseEffect(s string) (int, error) {
	for i, n := range Effects {
		if strings.EqualFold(s, n) {
			return i, nil
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 255 {
		return 0, fmt.Errorf("unknown effect %q (see 'preyon light -list')", s)
	}
	return n, nil
}

// DefaultLight mirrors <light default_mode="11" default_brightness="5" default_speed="3"/>.
var DefaultLight = Light{Mode: 11, Brightness: 5, Speed: 3, Colorful: true, R: 0xff, G: 0xff, B: 0xff}

// LightMode applies a lighting effect. Vendor app: 0x42b040 (wired), 0x42b1e0 (dongle).
func LightMode(l Light) Command {
	c := Command{
		Name:        "light",
		WiredCmd:    0x13,
		WiredHeader: map[int]byte{8: 0x01},
		DongleCmd:   0x05,
		Commit:      true,
	}
	c.Data[0] = byte(l.Mode)
	if l.Mode != 0 {
		c.Data[1], c.Data[2], c.Data[3] = l.R, l.G, l.B
		c.Data[8] = b2i(l.Colorful)
		c.Data[9] = byte(l.Brightness)
		c.Data[10] = byte(l.Speed)
		c.Data[11] = byte(l.Direction)
	}
	c.Data[14], c.Data[15] = 0xaa, 0x55
	return c
}

// Settings mirrors the app's "System Settings" page.
type Settings struct {
	DisableWin    bool `json:"disable_win"`
	DisableAltF4  bool `json:"disable_alt_f4"`
	DisableAltTab bool `json:"disable_alt_tab"`
	FnToggle      bool `json:"fn_toggle"`    // Fn switch: false = momentary, true = toggle
	Sleep         int  `json:"sleep"`        // 0 = no sleep, 1 = 1 min, 2 = 5 min, 3 = 30 min
	ResponseLevel int  `json:"response_lvl"` // key response time / debounce level
}

var DefaultSettings = Settings{Sleep: 1, ResponseLevel: 1}

// SystemSettings applies the settings page. Vendor app: 0x414230 (wired), 0x4144a0 (dongle).
func SystemSettings(s Settings) Command {
	c := Command{
		Name:        "settings",
		WiredCmd:    0x17,
		WiredHeader: map[int]byte{2: 0x01, 8: 0x01},
		DongleCmd:   0x07,
	}
	c.Data[0], c.Data[1] = 0x00, 0x01
	// order from the app's checkboxes (language strings 162, 161, 160)
	c.Data[2] = b2i(s.DisableAltTab)
	c.Data[3] = b2i(s.DisableAltF4)
	c.Data[4] = b2i(s.DisableWin)
	c.Data[5] = b2i(s.FnToggle)
	c.Data[6] = byte(s.Sleep)
	c.Data[8] = byte(s.ResponseLevel)

	// dongle: terminator at offset 14 (app 0x4144a0)
	d := c.Data
	d[14], d[15] = 0xaa, 0x55
	c.DongleData = &d
	// wired: terminator at the end of the packet (app 0x414416)
	c.Data[62], c.Data[63] = 0xaa, 0x55
	return c
}

func b2i(b bool) byte {
	if b {
		return 1
	}
	return 0
}
