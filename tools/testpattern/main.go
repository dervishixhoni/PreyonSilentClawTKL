// testpattern writes test images for the keyboard screen.
//
//	go run ./tools/testpattern out.png   still image for orientation and colours:
//	                                     yellow square top-left; red/green top,
//	                                     blue/white bottom
//	go run ./tools/testpattern out.gif   240x240 animation (40 frames, 50 ms):
//	                                     bouncing ball and a progress bar, for
//	                                     checking frame order, timing and scaling
package main

import (
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"image/png"
	"log"
	"os"
	"strings"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: testpattern OUT.png|OUT.gif")
	}
	out := os.Args[1]
	f, err := os.Create(out)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if strings.HasSuffix(strings.ToLower(out), ".gif") {
		err = gif.EncodeAll(f, animation())
	} else {
		err = png.Encode(f, still())
	}
	if err != nil {
		log.Fatal(err)
	}
}

func still() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 160, 96))
	for y := 0; y < 96; y++ {
		for x := 0; x < 160; x++ {
			var c color.RGBA
			switch {
			case x < 24 && y < 24:
				c = color.RGBA{255, 255, 0, 255} // yellow marker, top-left
			case y < 48 && x < 80:
				c = color.RGBA{255, 0, 0, 255}
			case y < 48:
				c = color.RGBA{0, 255, 0, 255}
			case x < 80:
				c = color.RGBA{0, 0, 255, 255}
			default:
				c = color.RGBA{255, 255, 255, 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

func animation() *gif.GIF {
	const size, frames, radius = 240, 40, 28
	g := &gif.GIF{}
	for i := 0; i < frames; i++ {
		img := image.NewPaletted(image.Rect(0, 0, size, size), palette.Plan9)
		draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{20, 20, 60, 255}}, image.Point{}, draw.Src)

		// ball: left to right and back, hue changes with the frame
		t := float64(i) / frames
		pos := 2 * t
		if pos > 1 {
			pos = 2 - pos
		}
		cx := radius + int(pos*float64(size-2*radius))
		cy := size / 2
		ball := []color.RGBA{{255, 60, 60, 255}, {60, 255, 60, 255}, {60, 120, 255, 255}, {255, 220, 40, 255}}[i*4/frames]
		for y := cy - radius; y <= cy+radius; y++ {
			for x := cx - radius; x <= cx+radius; x++ {
				if (x-cx)*(x-cx)+(y-cy)*(y-cy) <= radius*radius {
					img.Set(x, y, ball)
				}
			}
		}

		// progress bar along the bottom: grows by one step per frame
		w := (i + 1) * size / frames
		draw.Draw(img, image.Rect(0, size-20, w, size), &image.Uniform{color.White}, image.Point{}, draw.Src)

		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, 5) // 1/100 s units -> 50 ms
	}
	return g
}
