package lightsim

import (
	"math"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/kb"
)

// RGB is a colour with channels from 0 to 1.
type RGB struct{ R, G, B float64 }

// Reactive reports whether an effect lights keys in response to key presses.
func Reactive(mode int) bool {
	switch mode {
	case 3, 4, 5, 11, 12: // explode, launch, ripples, single-on, single-off
		return true
	}
	return false
}

type press struct {
	key int
	t   float64
}

// Sim keeps the key presses that reactive effects respond to.
// It is not safe for concurrent use.
type Sim struct {
	presses  []press
	lastAuto float64
	seed     uint32
}

// pressLife is how long, in seconds, a press can still affect the lighting.
const pressLife = 8

// Press records a key press at time t (seconds).
func (s *Sim) Press(key int, t float64) {
	if key >= 0 && key < len(Layout) {
		s.presses = append(s.presses, press{key, t})
		s.lastAuto = t
	}
}

// Colors fills out (one entry per key in Layout) with the lighting of l at
// time t in seconds. For reactive effects it presses a random key whenever
// nobody has pressed one for a while, so the preview is never dark.
func (s *Sim) Colors(l kb.Light, t float64, out []RGB) {
	if Reactive(l.Mode) && t-s.lastAuto > 0.8 {
		s.seed = s.seed*1664525 + 1013904223
		s.Press(int(s.seed>>8)%len(Layout), t)
	}
	n := 0
	for _, p := range s.presses {
		if t-p.t < pressLife {
			s.presses[n] = p
			n++
		}
	}
	s.presses = s.presses[:n]

	for i := range Layout {
		if i < len(out) {
			out[i] = s.key(l, i, t)
		}
	}
}

func (s *Sim) key(l kb.Light, i int, t float64) RGB {
	cx, cy := Layout[i].Centre()
	ux, uy := cx/Width, cy/Height // 0..1 across the keyboard
	rate := 0.2 + 0.2*float64(l.Speed)
	bright := float64(max(0, min(5, l.Brightness))) / 5
	user := RGB{float64(l.R) / 255, float64(l.G) / 255, float64(l.B) / 255}

	p := along(l.Direction, cx, cy)
	// colour for a hue in multicolour mode, otherwise the chosen colour
	col := func(h float64) RGB {
		if l.Colorful {
			return hsv(h)
		}
		return user
	}
	wave := func(x float64) float64 { return 0.5 + 0.5*math.Sin(2*math.Pi*x) }

	var c RGB
	v := 1.0
	switch l.Mode {
	case 0: // off
		v = 0
	case 1: // rolling: a wave travelling across the keyboard
		x := p - t*rate*0.5
		c = col(frac(x))
		if !l.Colorful {
			v = wave(x)
		}
	case 2: // rotating: colours sweep around the centre
		a := math.Atan2((cy-Height/2)*1.6, cx-Width/2)/(2*math.Pi) + t*rate*0.4
		c = col(frac(a))
		if !l.Colorful {
			v = wave(a)
		}
	case 6: // flowing: rolling along each row in reading order, the end of
		// one row running on into the start of the next
		x := (float64(row(cy))+ux)/4 - t*rate*0.3
		c = col(frac(x))
		if !l.Colorful {
			v = wave(x)
		}
	case 7: // pulsating: all keys lit, the colours forming a moving sine wave
		x := uy*0.5 + 0.25*math.Sin(2*math.Pi*(p-t*rate*0.4))
		c = col(frac(x))
		if !l.Colorful {
			v = 0.25 + 0.75*wave(x*2)
		}
	case 8: // tilt: "\" shaped colour bands moving across the keyboard
		d := cx - cy*1.5
		if l.Direction == 1 || l.Direction == 3 {
			d = -d
		}
		x := d/Width - t*rate*0.4
		c = col(frac(x))
		if !l.Colorful {
			v = wave(x)
		}
	case 9: // shuttle: a band moving back and forth
		mid := 0.5 + 0.55*math.Sin(t*rate*math.Pi)
		v = max(0, 1-math.Abs(p-mid)*5)
		c = col(frac(p))
	case 10: // static
		c = col(ux)
	case 13: // glittering: random keys twinkle
		h := hash(i)
		v = math.Pow(max(0, math.Sin(2*math.Pi*(t*rate*0.7+h))), 6)
		c = col(hash(i * 7))
	case 14: // falling: drops running down each column
		h := hash(int(cx))
		head := frac(t*rate*0.4+h)*1.6 - 0.2
		d := head - uy
		if d < 0 || d > 0.45 {
			v = 0
		} else {
			v = 1 - d/0.45
		}
		c = col(h)
	case 15: // colourful: a rainbow across the keyboard
		c = hsv(frac(ux - t*rate*0.05))
	case 16: // breath: the whole keyboard fades in and out
		x := t * rate * 0.5
		v = 0.5 - 0.5*math.Cos(2*math.Pi*x)
		c = col(frac(math.Floor(x) * 0.15))
	case 17: // spectrum: the whole keyboard cycles through colours
		c = hsv(frac(t * rate * 0.2))
	case 18: // outward: rings spreading from the centre
		d := math.Hypot(ux-0.5, (uy-0.5)*Height/Width)
		x := d*2 - t*rate*0.5
		c = col(frac(x))
		if !l.Colorful {
			v = wave(x)
		}
	case 19: // scrolling: hard-edged colour bars
		x := math.Floor(frac(p-t*rate*0.3)*6) / 6
		c = col(x)
		if !l.Colorful {
			v = 0.3 + 0.7*math.Mod(x*6, 2)
		}
	default:
		c, v = s.reactive(l, i, t, rate, col)
	}
	v *= bright
	return RGB{c.R * v, c.G * v, c.B * v}
}

// reactive computes the reactive effects from the recorded presses.
func (s *Sim) reactive(l kb.Light, i int, t, rate float64, col func(float64) RGB) (RGB, float64) {
	cx, cy := Layout[i].Centre()
	best, c := 0.0, col(frac(cx/Width))
	if l.Mode == 12 { // single-off: lit until pressed
		best = 1
	}
	for _, p := range s.presses {
		age := t - p.t
		px, py := Layout[p.key].Centre()
		d := math.Hypot(cx-px, cy-py)
		hue := col(hash(p.key))
		var v float64
		switch l.Mode {
		case 11: // single-on: the pressed key lights and fades
			if p.key == i {
				v = max(0, 1-age*rate*0.8)
			}
		case 12: // single-off: the pressed key goes dark and fades back
			if p.key == i {
				best = min(best, min(1, age*rate*0.8))
			}
			continue
		case 5: // ripples: a wide wave from the pressed key over the whole keyboard
			r := age * rate * 12
			v = max(0, 1-math.Abs(d-r)/4) * max(0, 1-age*rate*0.3)
		case 3: // explode: light spreading along the pressed key's row
			r := age * rate * 10
			if row(cy) == row(py) && math.Abs(cx-px) <= r {
				v = max(0, 1-age*rate*0.6) * max(0, 1-(r-math.Abs(cx-px))/6)
			}
		case 4: // launch: one rolling wave across the keyboard per press
			x := along(l.Direction, cx, cy)
			front := age * rate * 0.8
			if back := front - x; back >= 0 && back < 0.5 {
				v = 1 - back/0.5
				hue = col(frac(x - age*rate*0.5))
			}
		}
		if v > best {
			best, c = v, hue
		}
	}
	return c, best
}

// along returns the position of (x, y) along an effect direction, from 0 to 1:
// left to right, right to left, top to bottom or bottom to top.
func along(direction int, x, y float64) float64 {
	switch direction {
	case 1:
		return 1 - x/Width
	case 2:
		return y / Height
	case 3:
		return 1 - y/Height
	}
	return x / Width
}

// row returns the keyboard row (0 = function row) of a key centre.
func row(cy float64) int {
	if cy < 1 {
		return 0
	}
	return int(cy - 0.75)
}

func frac(x float64) float64 { return x - math.Floor(x) }

// hash maps an integer to a stable pseudo-random value in [0, 1).
func hash(n int) float64 {
	x := uint32(n)*2654435761 + 0x9e3779b9
	x ^= x >> 15
	x *= 2246822519
	x ^= x >> 13
	return float64(x%10000) / 10000
}

// hsv returns the fully saturated, full value colour for a hue in [0, 1).
func hsv(h float64) RGB {
	h = frac(h) * 6
	x := 1 - math.Abs(math.Mod(h, 2)-1)
	switch int(h) {
	case 0:
		return RGB{1, x, 0}
	case 1:
		return RGB{x, 1, 0}
	case 2:
		return RGB{0, 1, x}
	case 3:
		return RGB{0, x, 1}
	case 4:
		return RGB{x, 0, 1}
	default:
		return RGB{1, 0, x}
	}
}
