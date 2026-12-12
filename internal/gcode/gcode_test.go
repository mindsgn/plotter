package gcode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mindsgn/lyplotter/internal/geom"
)

func sample() geom.Drawing {
	return geom.Drawing{Layers: []geom.Layer{
		{Name: "Pen 1", Color: "#000000", Paths: []geom.Path{
			{Points: []geom.Vec{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}}},
			{Points: []geom.Vec{{X: 20, Y: 20}, {X: 30, Y: 20}}},
		}},
		{Name: "Pen 2", Color: "#ff0000", Paths: []geom.Path{
			{Points: []geom.Vec{{X: 5, Y: 5}, {X: 6, Y: 6}}},
		}},
	}}
}

func TestGenerateHeaderAndPen(t *testing.T) {
	lines, err := Generate(sample(), Default(geom.A4))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(lines, "\n")
	for _, want := range []string{"G21", "G90", "M5 ; pen up", "M3 S1000 ; pen down", "G4 P0.2", "F750", "; end"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if got := strings.Count(text, "M3 S1000"); got != 3 {
		t.Errorf("pen down %d times, want 3 (three strokes)", got)
	}
	if !strings.Contains(text, "; change to pen 2") {
		t.Error("no pen change note for the second layer")
	}
}

func TestGenerateNumbers(t *testing.T) {
	lines, _ := Generate(sample(), Default(geom.A4))
	joined := strings.Join(lines, "\n")
	if strings.Contains(joined, "X10.000") {
		t.Errorf("trailing zeroes kept:\n%s", joined)
	}
	if !strings.Contains(joined, "G1 X10 Y0 F750") {
		t.Errorf("move not written as expected:\n%s", joined)
	}
}

func TestGenerateRejectsBadOptions(t *testing.T) {
	o := Default(geom.A4)
	o.DrawFeed = 0
	if _, err := Generate(sample(), o); err == nil {
		t.Error("want an error for a zero draw feed")
	}
	if _, err := Generate(geom.Drawing{}, Default(geom.A4)); err == nil {
		t.Error("want an error for an empty drawing")
	}
}

func TestLineMovesMapEachLineToItsMove(t *testing.T) {
	lines := []string{
		"; LY plotter job",
		"G21",
		"G0 X5 Y0 F3000",
		"M3 S1000",
		"G1 X10 Y0 F600",
		"M5",
	}
	segs, at := LineMoves(lines)
	if len(segs) != 2 {
		t.Fatalf("%d moves, want 2", len(segs))
	}
	want := []int{-1, -1, 0, -1, 1, -1}
	for i := range at {
		if at[i] != want[i] {
			t.Errorf("line %d starts move %d, want %d", i, at[i], want[i])
		}
	}
	if !segs[1].Draw {
		t.Error("the second move should draw")
	}
}

func TestSegmentsRoundTrip(t *testing.T) {
	lines, _ := Generate(sample(), Default(geom.A4))
	segs := Segments(lines)
	if len(segs) == 0 {
		t.Fatal("no segments")
	}
	var drawn int
	for _, s := range segs {
		if s.Draw {
			drawn++
		}
	}
	// Two moves in the first stroke, one in the second, one in the third.
	if drawn != 4 {
		t.Errorf("drawn segments %d, want 4", drawn)
	}
	sum := Summarize(segs)
	if sum.Strokes != 3 {
		t.Errorf("strokes %d, want 3", sum.Strokes)
	}
	// 20 mm square side and twice 10 mm, plus a 1.4 mm diagonal.
	if sum.DrawMM < 31 || sum.DrawMM > 32 {
		t.Errorf("drawn length %v, want about 31.4", sum.DrawMM)
	}
	if sum.Time <= 0 {
		t.Error("no time estimate")
	}
	if sum.AirMM <= 0 {
		t.Error("no air travel")
	}
}

func TestSegmentsIgnoresJunk(t *testing.T) {
	segs := Segments([]string{"", "; hi", "$$", "G2 X5 Y5 I1 J1", "G1 X2 Y2 ; go"})
	if len(segs) != 1 {
		t.Fatalf("segments %v, want one", segs)
	}
	if segs[0].To != (geom.Vec{X: 2, Y: 2}) {
		t.Errorf("move to %v", segs[0].To)
	}
}

func TestG92SetsPosition(t *testing.T) {
	segs := Segments([]string{"G92 X5 Y5", "M3 S1000", "G1 X6 Y5"})
	if len(segs) != 1 || !segs[0].Draw {
		t.Fatalf("segments %v", segs)
	}
	if segs[0].From != (geom.Vec{X: 5, Y: 5}) {
		t.Errorf("from %v, want 5,5", segs[0].From)
	}
}

func TestEstimate(t *testing.T) {
	// 750 mm at 750 mm/min is one minute.
	segs := []Segment{{From: geom.Vec{}, To: geom.Vec{X: 750}, Draw: true, Feed: 750}}
	if got := Estimate(segs); got.Seconds() < 59 || got.Seconds() > 61 {
		t.Errorf("estimate %v, want about a minute", got)
	}
	if got := Duration(90 * 1000 * 1000 * 1000); got != "1 min 30 s" {
		t.Errorf("duration %q", got)
	}
	if got := Duration(500); got != "<1 s" {
		t.Errorf("duration %q", got)
	}
}

func TestSave(t *testing.T) {
	lines, _ := Generate(sample(), Default(geom.A4))
	p := filepath.Join(t.TempDir(), "job.gcode")
	if err := Save(p, lines); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(got), "\n") != len(lines) {
		t.Errorf("saved %d lines, want %d", strings.Count(string(got), "\n"), len(lines))
	}
}
