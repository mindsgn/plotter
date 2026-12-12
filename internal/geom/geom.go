// Package geom holds the 2D primitives shared by every stage of the pipeline.
// All coordinates are millimetres, +Y up, origin at the bottom-left of the page.
package geom

import "math"

// Point is a position in millimetres.
type Point struct{ X, Y float64 }

// Dist returns the Euclidean distance between two points.
func (p Point) Dist(q Point) float64 { return math.Hypot(p.X-q.X, p.Y-q.Y) }

// Polyline is one pen stroke: the pen goes down at the first point and lifts at the last.
type Polyline []Point

// Length is the total drawn length of the stroke.
func (p Polyline) Length() float64 {
	var l float64
	for i := 1; i < len(p); i++ {
		l += p[i-1].Dist(p[i])
	}
	return l
}

// Reversed returns a copy of the stroke drawn in the opposite direction.
func (p Polyline) Reversed() Polyline {
	r := make(Polyline, len(p))
	for i, pt := range p {
		r[len(p)-1-i] = pt
	}
	return r
}

// Layer groups strokes drawn with one pen.
type Layer struct {
	Name    string
	Pen     int // 1-based pen number
	Color   string
	Visible bool
	Paths   []Polyline
}

// Rect is an axis-aligned bounding box.
type Rect struct{ Min, Max Point }

// W is the width of the rectangle.
func (r Rect) W() float64 { return r.Max.X - r.Min.X }

// H is the height of the rectangle.
func (r Rect) H() float64 { return r.Max.Y - r.Min.Y }

// BoundsOf returns the bounding box of paths. ok is false when there are no points.
func BoundsOf(paths []Polyline) (r Rect, ok bool) {
	r = Rect{Point{math.Inf(1), math.Inf(1)}, Point{math.Inf(-1), math.Inf(-1)}}
	for _, p := range paths {
		for _, pt := range p {
			ok = true
			r.Min.X, r.Min.Y = math.Min(r.Min.X, pt.X), math.Min(r.Min.Y, pt.Y)
			r.Max.X, r.Max.Y = math.Max(r.Max.X, pt.X), math.Max(r.Max.Y, pt.Y)
		}
	}
	if !ok {
		return Rect{}, false
	}
	return r, true
}

// LayersBounds returns the bounding box of the visible layers.
func LayersBounds(ls []Layer) (Rect, bool) {
	var all []Polyline
	for _, l := range ls {
		if l.Visible {
			all = append(all, l.Paths...)
		}
	}
	return BoundsOf(all)
}

// Matrix is an SVG-style affine transform [a b c d e f].
type Matrix [6]float64

// Identity is the do-nothing transform.
var Identity = Matrix{1, 0, 0, 1, 0, 0}

// Mul returns m·n (n applied first, then m).
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{
		m[0]*n[0] + m[2]*n[1], m[1]*n[0] + m[3]*n[1],
		m[0]*n[2] + m[2]*n[3], m[1]*n[2] + m[3]*n[3],
		m[0]*n[4] + m[2]*n[5] + m[4], m[1]*n[4] + m[3]*n[5] + m[5],
	}
}

// Apply transforms a point.
func (m Matrix) Apply(p Point) Point {
	return Point{m[0]*p.X + m[2]*p.Y + m[4], m[1]*p.X + m[3]*p.Y + m[5]}
}

// Translate, Scale and Rotate (degrees) build the usual matrices.
func Translate(x, y float64) Matrix { return Matrix{1, 0, 0, 1, x, y} }
func Scale(sx, sy float64) Matrix   { return Matrix{sx, 0, 0, sy, 0, 0} }
func Rotate(deg float64) Matrix {
	s, c := math.Sincos(deg * math.Pi / 180)
	return Matrix{c, s, -s, c, 0, 0}
}

// Transform applies m to every point of every path and returns new paths.
func Transform(paths []Polyline, m Matrix) []Polyline {
	out := make([]Polyline, len(paths))
	for i, p := range paths {
		q := make(Polyline, len(p))
		for j, pt := range p {
			q[j] = m.Apply(pt)
		}
		out[i] = q
	}
	return out
}

// Simplify reduces a polyline with the Ramer–Douglas–Peucker algorithm; points
// closer than tol to the simplified line are dropped.
func Simplify(p Polyline, tol float64) Polyline {
	if len(p) < 3 || tol <= 0 {
		return p
	}
	keep := make([]bool, len(p))
	keep[0], keep[len(p)-1] = true, true
	var rec func(a, b int)
	rec = func(a, b int) {
		idx, maxd := -1, tol
		for i := a + 1; i < b; i++ {
			if d := segDist(p[i], p[a], p[b]); d > maxd {
				idx, maxd = i, d
			}
		}
		if idx >= 0 {
			keep[idx] = true
			rec(a, idx)
			rec(idx, b)
		}
	}
	rec(0, len(p)-1)
	out := make(Polyline, 0, len(p))
	for i, k := range keep {
		if k {
			out = append(out, p[i])
		}
	}
	return out
}

func segDist(p, a, b Point) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return p.Dist(a)
	}
	t := math.Max(0, math.Min(1, ((p.X-a.X)*dx+(p.Y-a.Y)*dy)/l2))
	return p.Dist(Point{a.X + t*dx, a.Y + t*dy})
}
