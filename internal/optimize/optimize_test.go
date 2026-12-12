package optimize

import (
	"math"
	"testing"

	"github.com/mindsgn/lyplotter/internal/geom"
)

func line(x, y, w float64) geom.Path {
	return geom.Path{Points: []geom.Vec{{X: x, Y: y}, {X: x + w, Y: y}}}
}

func TestReorderCutsAirTravel(t *testing.T) {
	// The last stroke is nearest the origin, so it goes first.
	paths := []geom.Path{line(100, 0, 10), line(50, 0, 10), line(0, 0, 10)}
	before := AirTravel(paths)
	out := Reorder(paths, geom.Vec{})
	after := AirTravel(out)
	if after > before {
		t.Errorf("air travel %v after, %v before", after, before)
	}
	if out[0].Points[0].X != 0 {
		t.Errorf("first stroke starts at %v, want the nearest", out[0].Points[0])
	}
}

func TestReorderTurnsStrokesRound(t *testing.T) {
	// The pen ends at 10. The next stroke runs from 19 back to 11, so its
	// end is nearer than its start and it is turned round.
	paths := []geom.Path{line(0, 0, 10), line(19, 0, -8)}
	out := Reorder(paths, geom.Vec{})
	if got := out[1].Points[0].X; got != 11 {
		t.Errorf("second stroke starts at %v, want it turned round to 11", got)
	}
	if got := out[1].Points[1].X; got != 19 {
		t.Errorf("second stroke ends at %v, want 19", got)
	}
}

func TestJoinMergesNearbyEnds(t *testing.T) {
	paths := []geom.Path{line(0, 0, 10), line(10.1, 0, 10), line(100, 0, 10)}
	out := Join(paths, 0.3)
	if len(out) != 2 {
		t.Fatalf("paths %d, want 2", len(out))
	}
	if len(out[0].Points) != 3 {
		t.Errorf("joined stroke has %d points, want 3", len(out[0].Points))
	}
}

func TestJoinLeavesFarEnds(t *testing.T) {
	if out := Join([]geom.Path{line(0, 0, 10), line(50, 0, 10)}, 0.3); len(out) != 2 {
		t.Errorf("paths %d, want 2", len(out))
	}
}

func TestSimplifyDropsPointsOnLine(t *testing.T) {
	pts := []geom.Vec{{X: 0, Y: 0}, {X: 5, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 5}}
	out := Simplify(pts, 0.01)
	if len(out) != 3 {
		t.Errorf("points %v, want the middle one dropped", out)
	}
	if len(out) > 0 && (out[1].X != 10 || out[1].Y != 0) {
		t.Errorf("kept points %v", out)
	}
}

func TestSimplifyKeepsCorners(t *testing.T) {
	pts := []geom.Vec{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}}
	if out := Simplify(pts, 0.01); len(out) != 3 {
		t.Errorf("points %v, want the corner kept", out)
	}
}

func TestApplyLayers(t *testing.T) {
	d := geom.Drawing{Layers: []geom.Layer{
		{Name: "a", Paths: []geom.Path{line(90, 0, 5), line(0, 0, 5)}},
		{Name: "b", Paths: []geom.Path{line(0, 50, 5)}},
	}}
	out := Apply(d, Default())
	if len(out.Layers) != 2 || out.Layers[0].Name != "a" || out.Layers[1].Name != "b" {
		t.Fatalf("layers %v", out.Layers)
	}
	if out.Layers[0].Paths[0].Points[0].X != 0 {
		t.Errorf("layer a not reordered")
	}
	if d.Layers[0].Paths[0].Points[0].X != 90 {
		t.Errorf("Apply changed the drawing it was given")
	}
	if math.IsNaN(AirTravel(out.Paths())) {
		t.Error("NaN air travel")
	}
}
