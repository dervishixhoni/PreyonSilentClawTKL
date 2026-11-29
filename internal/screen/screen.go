// Package screen builds the image blob for the keyboard's 160x96 TFT screen.
//
// Layout (vendor app 0x422b50, mui.dll GetImageRGB565Data):
//
//	[0]          number of frames (max 255)
//	[1+i]        delay of frame i in 2 ms units (min 1)
//	...          0xFF padding up to HeaderLen
//	HeaderLen+   frames, each Width*Height RGB565 pixels, little-endian,
//	             row-major (top row first unless BottomUp)
//	...          0xFF padding up to a multiple of 4096
package screen

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"strings"
)

const (
	Width     = 160
	Height    = 96
	HeaderLen = 256
	MaxFrames = 255
	ChunkSize = 4096
)

type Frame struct {
	Img     image.Image // already Width x Height
	DelayMs int
}

type Options struct {
	BottomUp  bool // store rows bottom-to-top (Windows DIB order)
	SwapBytes bool // big-endian RGB565
	Fit       string
}

// Load reads a PNG/JPEG (one frame) or GIF (animated) file and scales it.
// fit: "stretch", "contain" (letterbox, black bars) or "cover" (crop).
func Load(path string, defaultDelayMs int, fit string) ([]Frame, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if strings.HasSuffix(strings.ToLower(path), ".gif") {
		return loadGIF(f, fit)
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	return []Frame{{Img: scale(img, fit), DelayMs: defaultDelayMs}}, nil
}

func loadGIF(r io.Reader, fit string) ([]Frame, error) {
	g, err := gif.DecodeAll(r)
	if err != nil {
		return nil, err
	}
	if len(g.Image) == 0 {
		return nil, errors.New("gif has no frames")
	}
	w, h := g.Config.Width, g.Config.Height
	if w == 0 || h == 0 {
		b := g.Image[0].Bounds()
		w, h = b.Max.X, b.Max.Y
	}
	canvas := image.NewRGBA(image.Rect(0, 0, w, h))
	var frames []Frame
	for i, p := range g.Image {
		var prev *image.RGBA
		if i < len(g.Disposal) && g.Disposal[i] == gif.DisposalPrevious {
			prev = image.NewRGBA(canvas.Bounds())
			draw.Draw(prev, prev.Bounds(), canvas, image.Point{}, draw.Src)
		}
		draw.Draw(canvas, p.Bounds(), p, p.Bounds().Min, draw.Over)
		snap := image.NewRGBA(canvas.Bounds())
		draw.Draw(snap, snap.Bounds(), canvas, image.Point{}, draw.Src)
		delay := 100
		if i < len(g.Delay) && g.Delay[i] > 0 {
			delay = g.Delay[i] * 10
		}
		frames = append(frames, Frame{Img: scale(snap, fit), DelayMs: delay})
		if i < len(g.Disposal) {
			switch g.Disposal[i] {
			case gif.DisposalBackground:
				draw.Draw(canvas, p.Bounds(), image.Transparent, image.Point{}, draw.Src)
			case gif.DisposalPrevious:
				canvas = prev
			}
		}
	}
	return frames, nil
}

// scale resizes src to Width x Height using box sampling (nearest when enlarging).
func scale(src image.Image, fit string) image.Image {
	sb := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, Width, Height))
	draw.Draw(dst, dst.Bounds(), image.Black, image.Point{}, draw.Src)
	sw, sh := float64(sb.Dx()), float64(sb.Dy())
	// target rectangle inside dst and source rectangle inside src
	tx0, ty0, tw, th := 0.0, 0.0, float64(Width), float64(Height)
	sx0, sy0, cw, ch := float64(sb.Min.X), float64(sb.Min.Y), sw, sh
	ra, rb := sw/sh, float64(Width)/float64(Height)
	switch fit {
	case "contain":
		if ra > rb {
			th = tw / ra
			ty0 = (float64(Height) - th) / 2
		} else {
			tw = th * ra
			tx0 = (float64(Width) - tw) / 2
		}
	case "cover":
		if ra > rb {
			cw = sh * rb
			sx0 += (sw - cw) / 2
		} else {
			ch = sw / rb
			sy0 += (sh - ch) / 2
		}
	}
	for y := int(ty0); y < int(ty0+th) && y < Height; y++ {
		for x := int(tx0); x < int(tx0+tw) && x < Width; x++ {
			// source box for this pixel
			x0 := sx0 + (float64(x)-tx0)*cw/tw
			x1 := sx0 + (float64(x)-tx0+1)*cw/tw
			y0 := sy0 + (float64(y)-ty0)*ch/th
			y1 := sy0 + (float64(y)-ty0+1)*ch/th
			var r, g, b, n uint32
			for yy := int(y0); yy < max(int(y0)+1, int(y1)); yy++ {
				for xx := int(x0); xx < max(int(x0)+1, int(x1)); xx++ {
					cr, cg, cb, _ := src.At(xx, yy).RGBA() // premultiplied: transparent -> black
					r, g, b, n = r+cr, g+cg, b+cb, n+1
				}
			}
			dst.Set(x, y, color.RGBA{uint8(r / n >> 8), uint8(g / n >> 8), uint8(b / n >> 8), 0xff})
		}
	}
	return dst
}

// Encode builds the upload blob, padded to a multiple of ChunkSize.
func Encode(frames []Frame, o Options) ([]byte, error) {
	if len(frames) == 0 {
		return nil, errors.New("no frames")
	}
	if len(frames) > MaxFrames {
		return nil, fmt.Errorf("%d frames, keyboard allows %d", len(frames), MaxFrames)
	}
	size := HeaderLen + len(frames)*Width*Height*2
	if size%ChunkSize != 0 {
		size += ChunkSize - size%ChunkSize
	}
	buf := make([]byte, size)
	for i := range buf {
		buf[i] = 0xff
	}
	buf[0] = byte(len(frames))
	for i, f := range frames {
		d := f.DelayMs / 2
		buf[1+i] = byte(max(1, min(255, d)))
		off := HeaderLen + i*Width*Height*2
		for row := 0; row < Height; row++ {
			y := row
			if o.BottomUp {
				y = Height - 1 - row
			}
			for x := 0; x < Width; x++ {
				r, g, b, _ := f.Img.At(x, y).RGBA()
				px := uint16(r>>8&0xf8)<<8 | uint16(g>>8&0xfc)<<3 | uint16(b>>8)>>3
				lo, hi := byte(px), byte(px>>8)
				if o.SwapBytes {
					lo, hi = hi, lo
				}
				buf[off], buf[off+1] = lo, hi
				off += 2
			}
		}
	}
	return buf, nil
}
