package optimize

import (
	"math"
	"math/rand"
	"testing"

	"github.com/mindsgn/plotter/internal/geom"
	"github.com/mindsgn/plotter/internal/page"
)

func line(x0, y0, x1, y1 float64) geom.Polyline {
	return geom.Polyline{{X: x0, Y: y0}, {X: x1, Y: y1}}
}

func TestSortReducesTravelAndKeepsInk(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	var in []geom.Polyline
	for i := 0; i < 500; i++ {
		x, y := rng.Float64()*200, rng.Float64()*280
		in = append(in, line(x, y, x+rng.Float64()*5, y+rng.Float64()*5))
	}
	before := Measure(in, geom.Point{})
	out := Optimize(in, Options{Reorder: true, AllowReverse: true})
	after := Measure(out, geom.Point{})
	if after.TravelLen >= before.TravelLen*0.5 {
		t.Fatalf("travel %.0f -> %.0f, expected a big drop", before.TravelLen, after.TravelLen)
	}
	if math.Abs(after.DrawLen-before.DrawLen) > 1e-6 {
		t.Fatalf("ink changed: %.3f -> %.3f", before.DrawLen, after.DrawLen)
	}
	if len(out) != len(in) {
		t.Fatalf("no joining requested, strokes %d -> %d", len(in), len(out))
	}
}

func TestJoinMergesTouchingStrokes(t *testing.T) {
	in := []geom.Polyline{line(0, 0, 10, 0), line(10.05, 0, 20, 0), line(20, 0, 30, 0), line(100, 100, 110, 100)}
	out := Optimize(in, Options{Reorder: true, AllowReverse: true, JoinTol: 0.1})
	if len(out) != 2 {
		t.Fatalf("want 2 strokes, got %d: %v", len(out), out)
	}
}

func TestReverseHelps(t *testing.T) {
	in := []geom.Polyline{line(0, 0, 10, 0), line(20, 0, 10.5, 0)}
	out := Optimize(in, Options{Reorder: true, AllowReverse: true})
	if got := Measure(out, geom.Point{}).TravelLen; got > 0.6 {
		t.Fatalf("travel %.2f, the second stroke should be reversed", got)
	}
	noRev := Optimize(in, Options{Reorder: true})
	if Measure(noRev, geom.Point{}).TravelLen < 9 {
		t.Fatal("without reverse the travel must stay long")
	}
}

func TestDropShortAndSimplify(t *testing.T) {
	in := []geom.Polyline{line(0, 0, 0.1, 0), {{X: 0, Y: 0}, {X: 5, Y: 0.001}, {X: 10, Y: 0}}}
	out := Optimize(in, Options{MinLength: 0.5, Simplify: 0.01})
	if len(out) != 1 || len(out[0]) != 2 {
		t.Fatalf("got %v", out)
	}
}

func TestInputNotModified(t *testing.T) {
	in := []geom.Polyline{line(5, 5, 6, 6), line(0, 0, 1, 1)}
	Optimize(in, Default())
	if in[0][0] != (geom.Point{X: 5, Y: 5}) {
		t.Fatal("input mutated")
	}
}

func TestFitCentresOnA4(t *testing.T) {
	l := []geom.Layer{{Visible: true, Paths: []geom.Polyline{line(0, 0, 100, 50)}}}
	out := Fit(l, page.Default(), 10, true, true)
	r, _ := geom.LayersBounds(out)
	if math.Abs(r.W()-190) > 1e-6 {
		t.Fatalf("should fill the 190mm printable width, got %.2f", r.W())
	}
	if math.Abs((r.Min.X+r.Max.X)/2-105) > 1e-6 || math.Abs((r.Min.Y+r.Max.Y)/2-148.5) > 1e-6 {
		t.Fatalf("not centred: %v", r)
	}
	small := Fit(l, page.Default(), 10, false, false)
	if r, _ := geom.LayersBounds(small); math.Abs(r.W()-100) > 1e-6 || r.Min.X != 10 {
		t.Fatalf("scaleUp=false must keep size, got %v", r)
	}
}

func BenchmarkSort20k(b *testing.B) {
	rng := rand.New(rand.NewSource(1))
	var in []geom.Polyline
	for i := 0; i < 20000; i++ {
		x, y := rng.Float64()*200, rng.Float64()*280
		in = append(in, line(x, y, x+2, y+2))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Optimize(in, Options{Reorder: true, AllowReverse: true})
	}
}
