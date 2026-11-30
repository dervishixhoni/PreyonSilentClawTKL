package screen

import (
	"bytes"
	"image"
	"image/gif"
	"testing"
)

func seq(delays ...int) []Frame {
	out := make([]Frame, len(delays))
	for i, d := range delays {
		// distinct image per frame so frames can be told apart
		out[i] = Frame{Img: image.NewRGBA(image.Rect(0, 0, i+1, 1)), DelayMs: d}
	}
	return out
}

func id(f Frame) int { return f.Img.Bounds().Dx() - 1 }

func TestLimitKeepsTotalAndSpacing(t *testing.T) {
	in := seq(10, 10, 10, 10, 10, 10, 10, 10, 10, 10)
	out := Limit(in, 4)
	if len(out) != 4 {
		t.Fatalf("got %d frames", len(out))
	}
	if TotalMs(out) != TotalMs(in) {
		t.Fatalf("total %d, want %d", TotalMs(out), TotalMs(in))
	}
	want := []int{0, 2, 5, 7}
	for i, f := range out {
		if id(f) != want[i] {
			t.Errorf("frame %d is source %d, want %d", i, id(f), want[i])
		}
	}
	if got := Limit(in, 20); len(got) != len(in) {
		t.Fatalf("Limit above length changed the frames")
	}
}

func TestResampleHalvesFrameRate(t *testing.T) {
	in := seq(20, 20, 20, 20, 20, 20, 20, 20) // 50 fps, 160 ms
	out := Resample(in, 25)
	if len(out) != 4 || TotalMs(out) != 160 {
		t.Fatalf("got %d frames / %d ms, want 4 / 160", len(out), TotalMs(out))
	}
	for i, f := range out {
		if id(f) != i*2 || f.DelayMs != 40 {
			t.Errorf("frame %d: source %d delay %d", i, id(f), f.DelayMs)
		}
	}
}

func TestResampleMergesLongFrames(t *testing.T) {
	in := seq(500, 20, 20) // one long frame, two short ones
	out := Resample(in, 50)
	if TotalMs(out) != 540 {
		t.Fatalf("total %d, want 540", TotalMs(out))
	}
	if len(out) != 3 || out[0].DelayMs != 500 {
		t.Fatalf("got %d frames, first delay %d; want 3 frames, 500 ms", len(out), out[0].DelayMs)
	}
}

func TestClampAndKeyboardDelay(t *testing.T) {
	in := seq(0, 1, 100, 600)
	if n := ClampDelays(in); n != 3 {
		t.Fatalf("changed %d, want 3", n)
	}
	if in[0].DelayMs != 2 || in[3].DelayMs != 510 {
		t.Fatalf("clamped to %d / %d", in[0].DelayMs, in[3].DelayMs)
	}
	if KeyboardDelayMs(101) != 100 || KeyboardDelayMs(1) != 2 {
		t.Fatalf("keyboard delay rounding wrong")
	}
}

func TestWritePreview(t *testing.T) {
	frames := []Frame{{Img: image.NewRGBA(image.Rect(0, 0, Width, Height)), DelayMs: 100}}
	var buf bytes.Buffer
	if err := WritePreview(&buf, frames); err != nil {
		t.Fatal(err)
	}
	g, err := gif.DecodeAll(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Image) != 1 || g.Delay[0] != 10 || g.Image[0].Bounds().Dx() != Width {
		t.Fatalf("unexpected preview: %d frames, delay %d", len(g.Image), g.Delay[0])
	}
}
