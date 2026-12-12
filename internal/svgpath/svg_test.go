package svgpath

import (
	"math"
	"strings"
	"testing"

	"github.com/mindsgn/lyplotter/internal/geom"
)

const doc = `<?xml version="1.0"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
  <g transform="translate(10 0)">
    <rect x="0" y="0" width="10" height="10" stroke="#ff0000"/>
    <circle cx="50" cy="50" r="5" stroke="blue"/>
    <line x1="0" y1="0" x2="20" y2="20" stroke="#000000"/>
    <polyline points="0,0 10,0 10,10" stroke="#000000"/>
  </g>
</svg>`

func TestParseGroupsPensAndFlipsY(t *testing.T) {
	d, err := Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Layers) != 3 {
		t.Fatalf("layers %d, want 3 (red, blue, black)", len(d.Layers))
	}
	if d.Layers[0].Color != "#ff0000" {
		t.Errorf("first pen %q, want the red one", d.Layers[0].Color)
	}
	if got := len(d.Layers[0].Paths[0].Points); got != 5 {
		t.Errorf("rect points %d, want 5", got)
	}
	// The rectangle is at the top left of the SVG, which is the top left of
	// the page once Y counts up from the bottom.
	r, _ := d.Layers[0].Paths[0].Bounds()
	if r.Y <= 0 {
		t.Errorf("rect sits at y=%v, want it near the top of the page", r.Y)
	}
	if n := len(d.Paths()); n != 4 {
		t.Errorf("strokes %d, want 4", n)
	}
}

func TestParseSkipsHiddenAndEmpty(t *testing.T) {
	_, err := Parse(strings.NewReader(`<svg><rect x="0" y="0" width="0" height="10" stroke="black"/></svg>`))
	if err == nil {
		t.Error("want an error for a file with no strokes")
	}
	d, err := Parse(strings.NewReader(`<svg><rect x="0" y="0" width="5" height="5" stroke="none"/><text>hi</text><image href="x.png"/></svg>`))
	if err == nil {
		// No stroke and no fill: nothing to draw.
		t.Fatalf("got %v, want an error", d)
	}
}

func TestParseTransform(t *testing.T) {
	m, err := ParseTransform("translate(10,20) scale(2)")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Apply(geom.Vec{X: 1, Y: 1}); math.Abs(got.X-12) > 1e-9 || math.Abs(got.Y-22) > 1e-9 {
		t.Errorf("got %v, want (12,22)", got)
	}
	if _, err := ParseTransform("rotate("); err == nil {
		t.Error("want an error for broken transform data")
	}
	if _, err := ParseTransform("wobble(3)"); err == nil {
		t.Error("want an error for an unknown transform")
	}
}

func TestParsePathDataCommands(t *testing.T) {
	cases := []struct {
		d      string
		points int
	}{
		{"M0 0 L10 0 L10 10 Z", 4},
		{"M0,0 10,0 10,10", 3},
		{"m0 0 l10 0", 2},
		{"M0 0 H10 V10 h-10 Z", 4},
		{"M0 0 C0 10 10 10 10 0", 5},
		{"M0 0 Q5 5 10 0", 3},
		{"M0 0 A5 5 0 0 1 10 0", 3},
		{"M0 0 c0 10 10 10 10 0 s10 -10 20 0", 6},
	}
	for _, c := range cases {
		paths, err := ParsePathData(c.d)
		if err != nil {
			t.Errorf("%q: %v", c.d, err)
			continue
		}
		if got := len(paths[0].Points); got < c.points {
			t.Errorf("%q: %d points, want at least %d", c.d, got, c.points)
		}
	}
}

func TestParsePathDataErrors(t *testing.T) {
	if _, err := ParsePathData("L10 10"); err == nil {
		t.Error("want an error when the data does not start with M")
	}
	if _, err := ParsePathData("M0 0 L10"); err == nil {
		t.Error("want an error for a missing number")
	}
}

func TestArcHalfCircle(t *testing.T) {
	paths, err := ParsePathData("M0 0 A10 10 0 0 1 20 0")
	if err != nil {
		t.Fatal(err)
	}
	r, _ := paths[0].Bounds()
	if math.Abs(r.W-20) > 0.5 || math.Abs(r.H-10) > 0.5 {
		t.Errorf("arc bounds %v, want half a circle of radius 10", r)
	}
}
