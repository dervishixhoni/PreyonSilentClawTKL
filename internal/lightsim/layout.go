// Package lightsim draws an approximation of the keyboard's lighting effects
// for previews. The firmware's exact animations are unknown; each effect is
// modelled after its name and what the keyboard visibly does.
package lightsim

// Key is one keycap on an 87-key ANSI TKL layout, in key units (1 = one
// alphanumeric key) with the origin at the top left of the Esc key.
type Key struct {
	Label      string
	X, Y, W, H float64
}

// Centre returns the key's centre in key units.
func (k Key) Centre() (x, y float64) { return k.X + k.W/2, k.Y + k.H/2 }

// Width and Height are the size of the layout in key units.
const (
	Width  = 18.25
	Height = 6.25
)

// Layout lists the keys row by row.
var Layout = buildLayout()

func buildLayout() []Key {
	var keys []Key
	add := func(x, y, w float64, labels ...string) float64 {
		for _, l := range labels {
			keys = append(keys, Key{Label: l, X: x, Y: y, W: w, H: 1})
			x += w
		}
		return x
	}
	nav := 15.25

	// function row
	add(0, 0, 1, "Esc")
	add(2, 0, 1, "F1", "F2", "F3", "F4")
	add(6.5, 0, 1, "F5", "F6", "F7", "F8")
	add(11, 0, 1, "F9", "F10", "F11", "F12")
	add(nav, 0, 1, "PrtSc", "ScrLk", "Pause")

	y := 1.25
	x := add(0, y, 1, "`", "1", "2", "3", "4", "5", "6", "7", "8", "9", "0", "-", "=")
	add(x, y, 2, "Bksp")
	add(nav, y, 1, "Ins", "Home", "PgUp")

	y++
	x = add(0, y, 1.5, "Tab")
	x = add(x, y, 1, "Q", "W", "E", "R", "T", "Y", "U", "I", "O", "P", "[", "]")
	add(x, y, 1.5, "\\")
	add(nav, y, 1, "Del", "End", "PgDn")

	y++
	x = add(0, y, 1.75, "Caps")
	x = add(x, y, 1, "A", "S", "D", "F", "G", "H", "J", "K", "L", ";", "'")
	add(x, y, 2.25, "Enter")

	y++
	x = add(0, y, 2.25, "Shift")
	x = add(x, y, 1, "Z", "X", "C", "V", "B", "N", "M", ",", ".", "/")
	add(x, y, 2.75, "Shift")
	add(nav+1, y, 1, "↑")

	y++
	x = add(0, y, 1.25, "Ctrl", "Win", "Alt")
	x = add(x, y, 6.25, "")
	add(x, y, 1.25, "Alt", "Fn", "Menu", "Ctrl")
	add(nav, y, 1, "←", "↓", "→")
	return keys
}

// KeyAt returns the index of the key at (x, y) in key units, or -1.
func KeyAt(x, y float64) int {
	for i, k := range Layout {
		if x >= k.X && x < k.X+k.W && y >= k.Y && y < k.Y+k.H {
			return i
		}
	}
	return -1
}
