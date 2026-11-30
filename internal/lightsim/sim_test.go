package lightsim

import (
	"math"
	"testing"

	"github.com/dervishixhoni/PreyonSilentClawTKL/internal/kb"
)

func TestLayout(t *testing.T) {
	if len(Layout) != 87 {
		t.Fatalf("got %d keys, want 87", len(Layout))
	}
	for i, k := range Layout {
		if k.X < 0 || k.Y < 0 || k.X+k.W > Width+1e-9 || k.Y+k.H > Height+1e-9 {
			t.Errorf("key %d %q outside the layout", i, k.Label)
		}
		if got := KeyAt(k.Centre()); got != i {
			t.Errorf("KeyAt(centre of %q) = %d, want %d", k.Label, got, i)
		}
	}
	if KeyAt(1.5, 0.5) != -1 {
		t.Error("gap after Esc should not hit a key")
	}
}

func TestColors(t *testing.T) {
	out := make([]RGB, len(Layout))
	for mode := range kb.Effects {
		for _, colorful := range []bool{false, true} {
			var s Sim
			l := kb.Light{Mode: mode, Brightness: 5, Speed: 3, Colorful: colorful, R: 255, G: 128}
			for step := range 50 {
				s.Colors(l, float64(step)*0.1, out)
				for i, c := range out {
					for _, v := range []float64{c.R, c.G, c.B} {
						if math.IsNaN(v) || v < 0 || v > 1 {
							t.Fatalf("mode %d key %d: bad colour %+v", mode, i, c)
						}
					}
				}
			}
		}
	}
}

func TestOffAndBrightness(t *testing.T) {
	out := make([]RGB, len(Layout))
	var s Sim
	s.Colors(kb.Light{Mode: 0, Brightness: 5, R: 255}, 1, out)
	if out[0] != (RGB{}) {
		t.Errorf("off: got %+v", out[0])
	}
	s.Colors(kb.Light{Mode: 10, Brightness: 0, R: 255}, 1, out)
	if out[0] != (RGB{}) {
		t.Errorf("brightness 0: got %+v", out[0])
	}
	s.Colors(kb.Light{Mode: 10, Brightness: 5, R: 255}, 1, out)
	if out[0] != (RGB{1, 0, 0}) || out[50] != out[0] {
		t.Errorf("static red: got %+v and %+v", out[0], out[50])
	}
}

func TestSingleOn(t *testing.T) {
	out := make([]RGB, len(Layout))
	var s Sim
	l := kb.Light{Mode: 11, Brightness: 5, Speed: 3, G: 255}
	s.Press(30, 0)
	s.Colors(l, 0.1, out)
	if out[30].G < 0.5 || out[31].G != 0 {
		t.Errorf("pressed key %+v, neighbour %+v", out[30], out[31])
	}
}
