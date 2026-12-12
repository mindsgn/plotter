// Package geom holds the page, point, path and matrix types the plotter
// uses. All lengths are millimetres, and the page origin is its bottom-left
// corner, as GRBL work coordinates are.
package geom

import "math"

// Vec is a point or a translation in millimetres.
type Vec struct{ X, Y float64 }

// Add returns v moved by d.
func (v Vec) Add(d Vec) Vec { return Vec{v.X + d.X, v.Y + d.Y} }

// Sub returns the vector from d to v.
func (v Vec) Sub(d Vec) Vec { return Vec{v.X - d.X, v.Y - d.Y} }

// Mul returns v scaled by s.
func (v Vec) Mul(s float64) Vec { return Vec{v.X * s, v.Y * s} }

// Len returns the length of v.
func (v Vec) Len() float64 { return math.Hypot(v.X, v.Y) }

// Dist returns the distance from v to d.
func (v Vec) Dist(d Vec) float64 { return v.Sub(d).Len() }

// Size is the width and height of a page or a drawing.
type Size struct{ W, H float64 }

// Rect is an axis-aligned box.
type Rect struct{ X, Y, W, H float64 }

// Max returns the top-right corner of r.
func (r Rect) Max() Vec { return Vec{r.X + r.W, r.Y + r.H} }

// Center returns the middle of r.
func (r Rect) Center() Vec { return Vec{r.X + r.W/2, r.Y + r.H/2} }

// Contains reports whether v is inside r.
func (r Rect) Contains(v Vec) bool {
	return v.X >= r.X && v.X <= r.X+r.W && v.Y >= r.Y && v.Y <= r.Y+r.H
}

// Union returns the smallest rect holding both r and o.
func (r Rect) Union(o Rect) Rect {
	x0, y0 := math.Min(r.X, o.X), math.Min(r.Y, o.Y)
	x1, y1 := math.Max(r.Max().X, o.Max().X), math.Max(r.Max().Y, o.Max().Y)
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

// Path is one continuous stroke: a pen down, its moves, and a pen up.
type Path struct{ Points []Vec }

// Clone returns a copy of p that shares no memory with it.
func (p Path) Clone() Path {
	return Path{Points: append([]Vec(nil), p.Points...)}
}

// Transform returns p with fn applied to each point.
func (p Path) Transform(fn func(Vec) Vec) Path {
	out := Path{Points: make([]Vec, len(p.Points))}
	for i, v := range p.Points {
		out.Points[i] = fn(v)
	}
	return out
}

// Length returns the drawn length of p in millimetres.
func (p Path) Length() float64 {
	var n float64
	for i := 1; i < len(p.Points); i++ {
		n += p.Points[i-1].Dist(p.Points[i])
	}
	return n
}

// Bounds returns the box around p.
func (p Path) Bounds() (Rect, bool) {
	return boundsOf([][]Vec{p.Points})
}

// Layer is a group of strokes drawn with one pen.
type Layer struct {
	Name  string
	Color string
	Paths []Path
}

// Clone returns a deep copy of the layer.
func (l Layer) Clone() Layer {
	out := Layer{Name: l.Name, Color: l.Color, Paths: make([]Path, len(l.Paths))}
	for i, p := range l.Paths {
		out.Paths[i] = p.Clone()
	}
	return out
}

// Drawing is the artwork: one or more pen layers, in plotting order.
type Drawing struct{ Layers []Layer }

// Clone returns a deep copy of d.
func (d Drawing) Clone() Drawing {
	out := Drawing{Layers: make([]Layer, len(d.Layers))}
	for i, l := range d.Layers {
		out.Layers[i] = l.Clone()
	}
	return out
}

// Empty reports whether d has no stroke with points.
func (d Drawing) Empty() bool { return len(d.Paths()) == 0 }

// Paths returns every stroke of every layer, in plotting order.
func (d Drawing) Paths() []Path {
	var out []Path
	for _, l := range d.Layers {
		for _, p := range l.Paths {
			if len(p.Points) > 0 {
				out = append(out, p)
			}
		}
	}
	return out
}

// Bounds returns the box around every stroke of d.
func (d Drawing) Bounds() (Rect, bool) { return Bounds(d.Paths()) }

// Bounds returns the box around paths.
func Bounds(paths []Path) (Rect, bool) {
	sets := make([][]Vec, 0, len(paths))
	for _, p := range paths {
		sets = append(sets, p.Points)
	}
	return boundsOf(sets)
}

func boundsOf(sets [][]Vec) (Rect, bool) {
	var (
		r     Rect
		found bool
	)
	for _, pts := range sets {
		for _, v := range pts {
			if !found {
				r = Rect{X: v.X, Y: v.Y}
				found = true
				continue
			}
			x1, y1 := math.Max(r.X+r.W, v.X), math.Max(r.Y+r.H, v.Y)
			r.X, r.Y = math.Min(r.X, v.X), math.Min(r.Y, v.Y)
			r.W, r.H = x1-r.X, y1-r.Y
		}
	}
	return r, found
}

// Length returns the drawn length of every stroke in d.
func (d Drawing) Length() float64 {
	var n float64
	for _, p := range d.Paths() {
		n += p.Length()
	}
	return n
}

// Map returns d with fn applied to every point of every stroke.
func (d Drawing) Map(fn func(Vec) Vec) Drawing {
	out := d.Clone()
	for li := range out.Layers {
		for pi := range out.Layers[li].Paths {
			out.Layers[li].Paths[pi] = out.Layers[li].Paths[pi].Transform(fn)
		}
	}
	return out
}

// Pages are the paper sizes the app offers, keyed by their common name.
var (
	A4     = Size{210, 297}
	A3     = Size{297, 420}
	A5     = Size{148, 210}
	Letter = Size{215.9, 279.4}
)

// pages keeps the order the page picker shows.
var pages = []struct {
	Name string
	Size Size
}{
	{"A4", A4},
	{"A3", A3},
	{"A5", A5},
	{"Letter", Letter},
}

// PageNames returns the paper names, the default A4 first.
func PageNames() []string {
	out := make([]string, len(pages))
	for i, p := range pages {
		out[i] = p.Name
	}
	return out
}

// PageSize returns the size of the named page, and A4 for an unknown name.
func PageSize(name string) Size {
	for _, p := range pages {
		if p.Name == name {
			return p.Size
		}
	}
	return A4
}

// Fit scales paths uniformly to sit inside the page with a margin of at
// least margin on every side, and centres them on it. It returns the paths
// in page coordinates, ready to plot.
func Fit(paths []Path, page Size, margin float64) []Path {
	r, ok := Bounds(paths)
	if !ok {
		return nil
	}
	inner := Rect{margin, margin, page.W - 2*margin, page.H - 2*margin}
	if inner.W <= 0 || inner.H <= 0 {
		inner = Rect{0, 0, page.W, page.H}
	}
	s := math.Inf(1)
	if r.W > 0 {
		s = math.Min(s, inner.W/r.W)
	}
	if r.H > 0 {
		s = math.Min(s, inner.H/r.H)
	}
	if math.IsInf(s, 1) {
		s = 1
	}
	r0 := r
	off := Vec{
		X: inner.X + (inner.W-r0.W*s)/2 - r0.X*s,
		Y: inner.Y + (inner.H-r0.H*s)/2 - r0.Y*s,
	}
	return mapPaths(paths, func(v Vec) Vec { return Vec{v.X*s + off.X, v.Y*s + off.Y} })
}

// FitPage is Fit over every stroke of d, layer by layer, so that the layers
// stay aligned with each other.
func (d Drawing) FitPage(page Size, margin float64) Drawing {
	all := d.Paths()
	if len(all) == 0 {
		return d
	}
	r, _ := Bounds(all)
	page0 := page
	inner := Rect{margin, margin, page0.W - 2*margin, page0.H - 2*margin}
	if inner.W <= 0 || inner.H <= 0 {
		inner = Rect{0, 0, page0.W, page0.H}
	}
	s := math.Inf(1)
	if r.W > 0 {
		s = math.Min(s, inner.W/r.W)
	}
	if r.H > 0 {
		s = math.Min(s, inner.H/r.H)
	}
	if math.IsInf(s, 1) {
		s = 1
	}
	return d.Map(func(v Vec) Vec {
		scaled := Vec{(v.X - r.X) * s, (v.Y - r.Y) * s}
		return scaled.Add(Vec{
			X: inner.X + (inner.W-r.W*s)/2,
			Y: inner.Y + (inner.H-r.H*s)/2,
		})
	})
}

// FlipY turns paths over the horizontal line at height h. SVG files have
// their origin at the top left and GRBL at the bottom left, so importing
// one flips it.
func FlipY(paths []Path, h float64) []Path {
	return mapPaths(paths, func(v Vec) Vec { return Vec{v.X, h - v.Y} })
}

func mapPaths(paths []Path, fn func(Vec) Vec) []Path {
	out := make([]Path, len(paths))
	for i, p := range paths {
		out[i] = p.Transform(fn)
	}
	return out
}

// Scale returns d scaled about its own centre.
func (d Drawing) Scale(f float64) Drawing {
	r, ok := d.Bounds()
	if !ok || f <= 0 {
		return d
	}
	c := r.Center()
	return d.Map(func(v Vec) Vec { return c.Add(v.Sub(c).Mul(f)) })
}

// Rotate returns d turned by deg degrees about its own centre.
func (d Drawing) Rotate(deg float64) Drawing {
	r, ok := d.Bounds()
	if !ok {
		return d
	}
	c := r.Center()
	m := RotateM(deg)
	return d.Map(func(v Vec) Vec { return c.Add(m.Apply(v.Sub(c))) })
}

// Mirror returns d flipped about its centre, across the vertical axis when
// horizontal is true and across the horizontal one otherwise.
func (d Drawing) Mirror(horizontal bool) Drawing {
	r, ok := d.Bounds()
	if !ok {
		return d
	}
	c := r.Center()
	return d.Map(func(v Vec) Vec {
		if horizontal {
			return Vec{2*c.X - v.X, v.Y}
		}
		return Vec{v.X, 2*c.Y - v.Y}
	})
}

// Matrix is a 2D affine transform: x' = A·x + C·y + E, y' = B·x + D·y + F.
type Matrix struct{ A, B, C, D, E, F float64 }

// Identity returns the matrix that changes nothing.
func Identity() Matrix { return Matrix{A: 1, D: 1} }

// Apply returns v transformed by m.
func (m Matrix) Apply(v Vec) Vec {
	return Vec{X: m.A*v.X + m.C*v.Y + m.E, Y: m.B*v.X + m.D*v.Y + m.F}
}

// Mul returns the matrix that applies n first and m second.
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{
		A: m.A*n.A + m.C*n.B,
		B: m.B*n.A + m.D*n.B,
		C: m.A*n.C + m.C*n.D,
		D: m.B*n.C + m.D*n.D,
		E: m.A*n.E + m.C*n.F + m.E,
		F: m.B*n.E + m.D*n.F + m.F,
	}
}

// TranslateM returns the matrix that moves by x and y.
func TranslateM(x, y float64) Matrix { return Matrix{A: 1, D: 1, E: x, F: y} }

// ScaleM returns the matrix that scales by sx and sy.
func ScaleM(sx, sy float64) Matrix { return Matrix{A: sx, D: sy} }

// RotateM returns the matrix that turns by deg degrees, anticlockwise, as a
// page with Y up turns.
func RotateM(deg float64) Matrix {
	r := deg * math.Pi / 180
	c, s := math.Cos(r), math.Sin(r)
	return Matrix{A: c, B: s, C: -s, D: c}
}
