package screen

import (
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"io"
	"math"
)

// The keyboard stores each frame delay as one byte in 2 ms units.
const (
	MinDelayMs = 2
	MaxDelayMs = 255 * 2
)

// TotalMs is the length of one animation loop.
func TotalMs(frames []Frame) int {
	t := 0
	for _, f := range frames {
		t += f.DelayMs
	}
	return t
}

// Resample re-times an animation to a fixed frame rate: it samples the frame
// visible every 1000/fps ms and merges consecutive identical samples, so the
// loop length is kept and static stretches cost nothing.
func Resample(frames []Frame, fps float64) []Frame {
	total := TotalMs(frames)
	if fps <= 0 || len(frames) < 2 || total == 0 {
		return frames
	}
	n := max(1, int(math.Round(float64(total)*fps/1000))) // output slots
	slot := float64(total) / float64(n)
	var out []Frame
	last := -1
	src, srcEnd := 0, frames[0].DelayMs
	for i := 0; i < n; i++ {
		t := float64(i) * slot
		for src < len(frames)-1 && t >= float64(srcEnd) {
			src++
			srcEnd += frames[src].DelayMs
		}
		// rounded slot boundaries, so the delays add up to the original total
		d := int(math.Round(float64(i+1)*slot)) - int(math.Round(float64(i)*slot))
		if src == last {
			out[len(out)-1].DelayMs += d
			continue
		}
		out = append(out, Frame{Img: frames[src].Img, DelayMs: d})
		last = src
	}
	return out
}

// Limit keeps at most n evenly spaced frames. The delay of each dropped frame
// is added to the kept frame before it, so the loop length stays the same.
func Limit(frames []Frame, n int) []Frame {
	if n <= 0 || len(frames) <= n {
		return frames
	}
	out := make([]Frame, n)
	for i := 0; i < n; i++ {
		from, to := i*len(frames)/n, (i+1)*len(frames)/n
		out[i] = Frame{Img: frames[from].Img}
		for _, f := range frames[from:to] {
			out[i].DelayMs += f.DelayMs
		}
	}
	return out
}

// ClampDelays limits delays to what the keyboard can store (2..510 ms) and
// returns how many frames were changed.
func ClampDelays(frames []Frame) int {
	changed := 0
	for i := range frames {
		d := min(MaxDelayMs, max(MinDelayMs, frames[i].DelayMs))
		if d != frames[i].DelayMs {
			frames[i].DelayMs = d
			changed++
		}
	}
	return changed
}

// KeyboardDelayMs is the delay the keyboard will actually use (2 ms steps).
func KeyboardDelayMs(ms int) int {
	return max(1, min(255, ms/2)) * 2
}

// to565 returns the colour as the screen shows it (RGB565, low bits dropped).
func to565(c color.Color) color.RGBA {
	r, g, b, _ := c.RGBA()
	r5, g6, b5 := uint8(r>>11), uint8(g>>10), uint8(b>>11)
	return color.RGBA{r5<<3 | r5>>2, g6<<2 | g6>>4, b5<<3 | b5>>2, 0xff}
}

// PreviewImage returns a frame with the colours the screen will show.
func PreviewImage(img image.Image) *image.RGBA {
	rgb := image.NewRGBA(image.Rect(0, 0, Width, Height))
	for y := 0; y < Height; y++ {
		for x := 0; x < Width; x++ {
			rgb.SetRGBA(x, y, to565(img.At(x, y)))
		}
	}
	return rgb
}

// WritePreview writes the frames as an animated GIF at screen resolution, with
// RGB565 colours and keyboard timing. GIF delays are in 10 ms units, so very
// short delays are approximate; GIF's 256-colour palette adds dithering.
func WritePreview(w io.Writer, frames []Frame) error {
	g := &gif.GIF{}
	for _, f := range frames {
		rgb := PreviewImage(f.Img)
		p := image.NewPaletted(rgb.Bounds(), palette.Plan9)
		draw.FloydSteinberg.Draw(p, p.Bounds(), rgb, image.Point{})
		g.Image = append(g.Image, p)
		g.Delay = append(g.Delay, max(1, int(math.Round(float64(KeyboardDelayMs(f.DelayMs))/10))))
	}
	return gif.EncodeAll(w, g)
}
