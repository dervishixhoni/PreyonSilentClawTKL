package main

import (
	"math"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/kb"
	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/lightsim"
)

// keyboardPreview draws an animated approximation of a lighting effect on a
// TKL layout. Clicking a key presses it for the reactive effects.
type keyboardPreview struct {
	area   *gtk.DrawingArea
	light  func() kb.Light // current selection, read every frame
	sim    lightsim.Sim
	colors []lightsim.RGB
	start  time.Time
}

const keyGap = 0.1 // space between keycaps, in key units

func newKeyboardPreview(light func() kb.Light) *keyboardPreview {
	k := &keyboardPreview{
		area:   gtk.NewDrawingArea(),
		light:  light,
		colors: make([]lightsim.RGB, len(lightsim.Layout)),
		start:  time.Now(),
	}
	k.area.SetContentHeight(200)
	k.area.SetHExpand(true)
	k.area.SetDrawFunc(k.draw)

	click := gtk.NewGestureClick()
	click.ConnectPressed(func(_ int, x, y float64) {
		scale, ox, oy := k.geometry(k.area.Width(), k.area.Height())
		k.sim.Press(lightsim.KeyAt((x-ox)/scale, (y-oy)/scale), k.now())
	})
	k.area.AddController(click)

	// redraw on every frame while visible; GTK stops calling this when hidden
	k.area.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		k.area.QueueDraw()
		return true
	})
	return k
}

func (k *keyboardPreview) now() float64 { return time.Since(k.start).Seconds() }

// geometry returns the size of one key unit in pixels and the layout's offset.
func (k *keyboardPreview) geometry(w, h int) (scale, ox, oy float64) {
	const pad = 8
	scale = math.Min((float64(w)-2*pad)/lightsim.Width, (float64(h)-2*pad)/lightsim.Height)
	ox = (float64(w) - scale*lightsim.Width) / 2
	oy = (float64(h) - scale*lightsim.Height) / 2
	return scale, ox, oy
}

func (k *keyboardPreview) draw(_ *gtk.DrawingArea, cr *cairo.Context, w, h int) {
	scale, ox, oy := k.geometry(w, h)
	k.sim.Colors(k.light(), k.now(), k.colors)

	// case
	roundRect(cr, ox-0.3*scale, oy-0.3*scale, (lightsim.Width+0.6)*scale, (lightsim.Height+0.6)*scale, 0.35*scale)
	cr.SetSourceRGB(0.09, 0.09, 0.1)
	cr.Fill()

	cr.SelectFontFace("Sans", cairo.FontSlantNormal, cairo.FontWeightNormal)
	cr.SetFontSize(math.Max(6, scale*0.24))
	for i, key := range lightsim.Layout {
		x := ox + (key.X+keyGap/2)*scale
		y := oy + (key.Y+keyGap/2)*scale
		kw, kh := (key.W-keyGap)*scale, (key.H-keyGap)*scale
		c := k.colors[i]

		// keycap with the LED shining through
		roundRect(cr, x, y, kw, kh, 0.12*scale)
		cr.SetSourceRGB(0.16+0.84*c.R, 0.16+0.84*c.G, 0.16+0.84*c.B)
		cr.Fill()
		// darker top face
		inset := 0.1 * scale
		roundRect(cr, x+inset, y+inset*0.6, kw-2*inset, kh-2*inset, 0.1*scale)
		cr.SetSourceRGBA(0, 0, 0, 0.28)
		cr.Fill()

		if key.Label != "" && scale >= 18 {
			ext := cr.TextExtents(key.Label)
			cr.MoveTo(x+(kw-ext.Width)/2-ext.XBearing, y+(kh-ext.Height)/2-ext.YBearing-inset*0.2)
			lum := 0.3*c.R + 0.59*c.G + 0.11*c.B
			if lum > 0.55 {
				cr.SetSourceRGBA(0, 0, 0, 0.75)
			} else {
				cr.SetSourceRGBA(1, 1, 1, 0.75)
			}
			cr.ShowText(key.Label)
		}
	}
}

func roundRect(cr *cairo.Context, x, y, w, h, r float64) {
	r = math.Min(r, math.Min(w, h)/2)
	cr.NewPath()
	cr.Arc(x+w-r, y+r, r, -math.Pi/2, 0)
	cr.Arc(x+w-r, y+h-r, r, 0, math.Pi/2)
	cr.Arc(x+r, y+h-r, r, math.Pi/2, math.Pi)
	cr.Arc(x+r, y+r, r, math.Pi, 3*math.Pi/2)
	cr.ClosePath()
}
