package gcode

import (
	"math"
	"strings"
	"testing"

	"github.com/mindsgn/plotter/internal/geom"
)

func sampleLayers() []geom.Layer {
	return []geom.Layer{{Name: "black", Pen: 1, Visible: true, Paths: []geom.Polyline{
		{{X: 10, Y: 10}, {X: 20, Y: 10}, {X: 20, Y: 20}},
		{{X: 30, Y: 30}, {X: 40, Y: 30}},
	}}}
}

func TestGenerateStructure(t *testing.T) {
	g := Generate(sampleLayers(), Default())
	text := strings.Join(g, "\n")
	for _, want := range []string{"G21", "G90", "M3 S1000", "M5", "G4 P0.200", "G1 X10.000 Y10.000 F3000.000", "G1 X20.000 Y10.000 F1000.000"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Count(text, "M3 S1000") != 2 {
		t.Error("one pen-down per stroke")
	}
	// Feed must only be emitted when it changes.
	if strings.Count(text, "F1000.000") != 1 && strings.Count(text, "F1000.000") != 2 {
		t.Errorf("redundant feed words:\n%s", text)
	}
}

func TestPenAlwaysUpAtEnd(t *testing.T) {
	g := Clean(Generate(sampleLayers(), Default()))
	prog := Parse(g, 3000)
	if StateAt(g, len(g), 3000).PenDown {
		t.Fatal("pen left down")
	}
	if prog.Stats.Strokes != 2 {
		t.Fatalf("strokes %d", prog.Stats.Strokes)
	}
}

func TestRoundTripLengths(t *testing.T) {
	layers := sampleLayers()
	prog := Parse(Clean(Generate(layers, Default())), 3000)
	if math.Abs(prog.Stats.DrawLen-30) > 1e-6 {
		t.Fatalf("draw length %.3f, want 30", prog.Stats.DrawLen)
	}
	// travel: 0,0 -> 10,10 ; 20,20 -> 30,30 ; 40,30 -> 0,0
	want := math.Hypot(10, 10) + math.Hypot(10, 10) + 50
	if math.Abs(prog.Stats.TravelLen-want) > 1e-6 {
		t.Fatalf("travel %.3f want %.3f", prog.Stats.TravelLen, want)
	}
	if !prog.HasBound || prog.Bounds.Max.X != 40 {
		t.Fatalf("bounds %v", prog.Bounds)
	}
	// time: 30mm @1000 + travel @3000 + 2 dwell pairs (0.2+0.1)
	wantT := 30.0/1000*60 + (want)/3000*60 + 2*0.3
	if math.Abs(prog.Stats.Seconds-wantT) > 1e-6 {
		t.Fatalf("seconds %.3f want %.3f", prog.Stats.Seconds, wantT)
	}
}

func TestLayerPauseAndHidden(t *testing.T) {
	ls := []geom.Layer{
		{Name: "a", Pen: 1, Visible: true, Paths: []geom.Polyline{{{X: 0, Y: 0}, {X: 1, Y: 0}}}},
		{Name: "hidden", Pen: 2, Visible: false, Paths: []geom.Polyline{{{X: 0, Y: 0}, {X: 9, Y: 9}}}},
		{Name: "b(x)", Pen: 3, Visible: true, Paths: []geom.Polyline{{{X: 5, Y: 5}, {X: 6, Y: 5}}}},
	}
	g := strings.Join(Generate(ls, Default()), "\n")
	if strings.Count(g, "M0") != 1 || strings.Contains(g, "9.000") {
		t.Fatalf("unexpected output:\n%s", g)
	}
	if strings.Contains(g, "(x)") {
		t.Error("parentheses in layer names must be sanitised")
	}
}

func TestCleanStripsComments(t *testing.T) {
	got := Clean([]string{"G1 X1 (move) Y2 ; tail", "", "  ", "(only comment)", " M5 "})
	if len(got) != 2 || got[0] != "G1 X1  Y2" || got[1] != "M5" {
		t.Fatalf("%q", got)
	}
}

func TestParseUnitsRelativeAndArcs(t *testing.T) {
	prog := Parse([]string{"G20", "G91", "G1 X1 Y0 F10", "G1 X0 Y1"}, 3000)
	last := prog.Segments[len(prog.Segments)-1]
	if math.Abs(last.B.X-25.4) > 1e-9 || math.Abs(last.B.Y-25.4) > 1e-9 {
		t.Fatalf("inch + relative failed: %v", last.B)
	}
	arc := Parse([]string{"G90", "G1 X10 Y0 F1000", "G3 X0 Y0 I-5 J0"}, 3000)
	var maxY float64
	for _, s := range arc.Segments {
		maxY = math.Max(maxY, s.B.Y)
	}
	if math.Abs(maxY-5) > 0.1 {
		t.Fatalf("ccw arc should bulge to y=5, got %.2f", maxY)
	}
}

func TestResumeLinesRestoresPenAndPosition(t *testing.T) {
	lines := Clean(Generate(sampleLayers(), Default()))
	// resume in the middle of the first stroke: find the second draw move
	n := 0
	for i, l := range lines {
		if strings.HasPrefix(l, "G1 X20.000 Y10.000") {
			n = i + 1
		}
	}
	r := ResumeLines(lines, n, 3000)
	if r[2] != "M5" || !strings.HasPrefix(r[3], "G1 X20.000 Y10.000") {
		t.Fatalf("preamble wrong: %v", r[:6])
	}
	if r[4] != "M3 S1000" {
		t.Fatalf("pen must be lowered again: %v", r[:6])
	}
	if got := ResumeLines(lines, 0, 3000); len(got) != len(lines) {
		t.Fatal("n=0 resumes the whole program")
	}
}

func TestLocateLine(t *testing.T) {
	lines := Clean(Generate(sampleLayers(), Default()))
	prog := Parse(lines, 3000)
	// The pen is half way along the first drawn segment (10,10)->(20,10).
	var first int
	for _, s := range prog.Segments {
		if s.Draw {
			first = s.Line
			break
		}
	}
	got := prog.LocateLine(geom.Point{X: 15, Y: 10}, len(lines)-1, len(lines))
	if got != first {
		t.Fatalf("located line %d, want %d (%q)", got, first, lines[first])
	}
	// A window that excludes the segment must not return a line outside it.
	if l := prog.LocateLine(geom.Point{X: 15, Y: 10}, 3, 1); l < 2 || l > 3 {
		t.Fatalf("window not respected: %d", l)
	}
}
