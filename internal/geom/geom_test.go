package geom

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func square(x, y, w, h float64) Path {
	return Path{Points: []Vec{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}, {x, y}}}
}

func TestPageSizeDefaults(t *testing.T) {
	if got := PageSize("A4"); got != A4 {
		t.Fatalf("A4 = %v", got)
	}
	if got := PageSize("nonsense"); got != A4 {
		t.Errorf("unknown page = %v, want A4", got)
	}
	if names := PageNames(); len(names) == 0 || names[0] != "A4" {
		t.Errorf("names %v, want A4 first", names)
	}
}

func TestFitScalesCentresAndKeepsAspect(t *testing.T) {
	// 100x50 artwork on A4 with a 5 mm margin.
	in := []Path{square(0, 0, 100, 50)}
	out := Fit(in, A4, 5)
	r, ok := Bounds(out)
	if !ok {
		t.Fatal("no bounds")
	}
	if r.X < 5-1e-9 || r.Y < 5-1e-9 || r.Max().X > A4.W-5+1e-9 || r.Max().Y > A4.H-5+1e-9 {
		t.Errorf("bounds %v leave the margin", r)
	}
	c := r.Center()
	if !near(c.X, A4.W/2) || !near(c.Y, A4.H/2) {
		t.Errorf("centre %v, want %v", c, Vec{A4.W / 2, A4.H / 2})
	}
	if !near(r.W/r.H, 2) {
		t.Errorf("aspect %v, want 2", r.W/r.H)
	}
	// Width is the limiting side: 200 mm across.
	if !near(r.W, 200) {
		t.Errorf("width %v, want 200", r.W)
	}
}

func TestFitEmpty(t *testing.T) {
	if out := Fit(nil, A4, 5); out != nil {
		t.Errorf("got %v, want nil", out)
	}
}

func TestFlipY(t *testing.T) {
	out := FlipY([]Path{{Points: []Vec{{0, 0}, {10, 0}}}}, 297)
	if !near(out[0].Points[0].Y, 297) {
		t.Errorf("y0 = %v, want 297", out[0].Points[0].Y)
	}
}

func TestPathLength(t *testing.T) {
	if got := square(0, 0, 10, 10).Length(); !near(got, 40) {
		t.Errorf("length %v, want 40", got)
	}
}

func TestDrawingTransforms(t *testing.T) {
	d := Drawing{Layers: []Layer{{Name: "pen", Paths: []Path{square(0, 0, 10, 20)}}}}
	if got := d.Clone(); len(got.Paths()) != 1 {
		t.Fatalf("clone paths %d", len(got.Paths()))
	}
	r, _ := d.Rotate(90).Bounds()
	if !near(r.W, 20) || !near(r.H, 10) {
		t.Errorf("rotated bounds %v, want 20x10", r)
	}
	m, _ := d.Mirror(true).Bounds()
	if !near(m.W, 10) || !near(m.H, 20) {
		t.Errorf("mirrored bounds %v", m)
	}
	if d.Empty() {
		t.Error("drawing reported empty")
	}
	if !(Drawing{}).Empty() {
		t.Error("empty drawing reported full")
	}
}

func TestMatrixMulOrder(t *testing.T) {
	// Scale by 2, then move by 10.
	m := TranslateM(10, 0).Mul(ScaleM(2, 2))
	if got := m.Apply(Vec{1, 0}); !near(got.X, 12) {
		t.Errorf("x = %v, want 12", got.X)
	}
	if got := RotateM(90).Apply(Vec{1, 0}); !near(got.X, 0) || !near(got.Y, 1) {
		t.Errorf("rotated %v, want (0,1)", got)
	}
}

func TestFitPageKeepsLayersAligned(t *testing.T) {
	d := Drawing{Layers: []Layer{
		{Name: "a", Paths: []Path{square(0, 0, 10, 10)}},
		{Name: "b", Paths: []Path{square(50, 50, 10, 10)}},
	}}
	out := d.FitPage(A4, 5)
	a, _ := out.Layers[0].Paths[0].Bounds()
	b, _ := out.Layers[1].Paths[0].Bounds()
	if !near(b.X-a.X, 40*1.9) && b.X <= a.X {
		t.Errorf("layers not in order: %v %v", a, b)
	}
	r, ok := out.Bounds()
	if !ok || r.Max().X > A4.W {
		t.Errorf("bounds %v leave the page", r)
	}
}

func TestRectUnionContains(t *testing.T) {
	r := Rect{0, 0, 10, 10}.Union(Rect{20, 20, 5, 5})
	if !r.Contains(Vec{22, 22}) {
		t.Errorf("union %v misses a point", r)
	}
	if r.Contains(Vec{30, 30}) {
		t.Errorf("union %v holds a point outside both", r)
	}
}
