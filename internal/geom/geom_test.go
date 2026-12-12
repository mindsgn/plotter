package geom

import (
	"math"
	"testing"
)

func TestLengthAndReverse(t *testing.T) {
	p := Polyline{{0, 0}, {3, 4}, {3, 10}}
	if p.Length() != 11 {
		t.Fatalf("length %v", p.Length())
	}
	if r := p.Reversed(); r[0] != p[2] || r[2] != p[0] {
		t.Fatal("reverse")
	}
}

func TestBoundsAndTransform(t *testing.T) {
	ps := []Polyline{{{1, 2}, {5, 8}}}
	r, ok := BoundsOf(ps)
	if !ok || r.W() != 4 || r.H() != 6 {
		t.Fatalf("%v %v", r, ok)
	}
	if _, ok := BoundsOf(nil); ok {
		t.Fatal("empty bounds must not be ok")
	}
	m := Translate(10, 0).Mul(Rotate(90))
	got := m.Apply(Point{1, 0})
	if math.Abs(got.X-10) > 1e-9 || math.Abs(got.Y-1) > 1e-9 {
		t.Fatalf("got %v", got)
	}
}

func TestSimplifyKeepsEndsAndCorners(t *testing.T) {
	p := Polyline{{0, 0}, {1, 0.001}, {2, 0}, {2, 5}}
	s := Simplify(p, 0.01)
	if len(s) != 3 || s[0] != p[0] || s[2] != p[3] {
		t.Fatalf("got %v", s)
	}
}
