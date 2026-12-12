package svgimport

import (
	"math"
	"strings"
	"testing"

	"github.com/mindsgn/plotter/internal/geom"
)

func TestParsePathDataBasics(t *testing.T) {
	ps, err := ParsePathData("M10 10 L20 10 L20 20 Z", 0.05)
	if err != nil || len(ps) != 1 {
		t.Fatalf("got %v %v", ps, err)
	}
	if len(ps[0]) != 4 || ps[0][3] != (geom.Point{X: 10, Y: 10}) {
		t.Fatalf("Z must close the path: %v", ps[0])
	}
}

func TestParsePathDataImplicitAndRelative(t *testing.T) {
	ps, err := ParsePathData("m0 0 10 0 0 10", 0.05)
	if err != nil {
		t.Fatal(err)
	}
	want := geom.Polyline{{0, 0}, {10, 0}, {10, 10}}
	if len(ps) != 1 || len(ps[0]) != 3 || ps[0][2] != want[2] {
		t.Fatalf("got %v", ps)
	}
}

func TestCurvesEndAtTarget(t *testing.T) {
	for _, d := range []string{"M0 0 C 10 0 10 10 0 10", "M0 0 Q 10 5 0 10", "M0 0 A 5 5 0 0 1 0 10"} {
		ps, err := ParsePathData(d, 0.05)
		if err != nil || len(ps) != 1 {
			t.Fatalf("%s: %v %v", d, ps, err)
		}
		last := ps[0][len(ps[0])-1]
		if math.Abs(last.X) > 1e-9 || math.Abs(last.Y-10) > 1e-9 {
			t.Errorf("%s ends at %v", d, last)
		}
		if len(ps[0]) < 5 {
			t.Errorf("%s was not flattened", d)
		}
	}
}

func TestArcIsCircular(t *testing.T) {
	ps, _ := ParsePathData("M0 0 A 5 5 0 0 1 10 0", 0.01)
	for _, p := range ps[0] {
		if d := math.Hypot(p.X-5, p.Y); math.Abs(d-5) > 0.02 {
			t.Fatalf("point %v is %.3f from centre", p, d)
		}
	}
}

func TestBadPathReportsError(t *testing.T) {
	if _, err := ParsePathData("M10 x", 0.05); err == nil {
		t.Fatal("expected an error")
	}
}

func TestParseUnitsAndFlip(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="100mm" height="50mm" viewBox="0 0 100 50">
	<path d="M0 0 L100 0" stroke="#ff0000"/></svg>`
	res, err := Parse(strings.NewReader(svg))
	if err != nil {
		t.Fatal(err)
	}
	p := res.Layers[0].Paths[0]
	// SVG y=0 is the top edge, so after the flip it must sit at y=50mm.
	if math.Abs(p[0].Y-50) > 1e-9 || math.Abs(p[1].X-100) > 1e-9 {
		t.Fatalf("got %v", p)
	}
	if res.Layers[0].Color != "#ff0000" || res.Layers[0].Pen != 1 {
		t.Fatalf("layer %+v", res.Layers[0])
	}
}

func TestParseGroupsTransformsAndColours(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="10mm" height="10mm" viewBox="0 0 10 10">
	<g transform="translate(2,3)"><rect x="0" y="0" width="1" height="1" stroke="red"/></g>
	<circle cx="5" cy="5" r="1" style="stroke:blue;fill:none"/>
	<g style="display:none"><line x1="0" y1="0" x2="1" y2="1"/></g>
	<text>hi</text></svg>`
	res, err := Parse(strings.NewReader(svg))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Layers) != 2 {
		t.Fatalf("layers: %+v", res.Layers)
	}
	if len(res.Warnings) == 0 {
		t.Error("text should produce a warning")
	}
	r := res.Layers[0].Paths[0]
	if math.Abs(r[0].X-2) > 1e-9 || math.Abs(r[0].Y-(10-3)) > 1e-9 {
		t.Errorf("transform not applied: %v", r[0])
	}
}

func TestParseEmpty(t *testing.T) {
	if _, err := Parse(strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg"/>`)); err == nil {
		t.Fatal("expected error for empty svg")
	}
}
