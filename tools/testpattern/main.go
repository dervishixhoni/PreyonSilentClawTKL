// testpattern writes a 160x96 PNG for checking screen orientation and colours:
// top half: red (left) / green (right); bottom half: blue (left) / white (right);
// a yellow square marks the top-left corner.
package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
)

func main() {
	img := image.NewRGBA(image.Rect(0, 0, 160, 96))
	for y := 0; y < 96; y++ {
		for x := 0; x < 160; x++ {
			c := color.RGBA{0, 0, 0, 255}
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
	f, err := os.Create(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		panic(err)
	}
}
