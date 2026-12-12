// Package optimize reorders, joins and simplifies the strokes of a drawing so
// the plotter spends less time in the air and draws fewer points. It is the
// job vpype sort does for pen plotters.
package optimize

import (
	"math"

	"github.com/mindsgn/lyplotter/internal/geom"
)

// Options names what to do to a drawing before plotting.
type Options struct {
	// Reorder sorts the strokes by how near each starts to where the pen
	// last was. It cuts the air travel between them.
	Reorder bool
	// Join joins a stroke that ends near another's start into one stroke,
	// when neither ends there again. It saves a pen lift.
	Join bool
	// JoinTolerance is how near two ends must be, in millimetres, to join.
	JoinTolerance float64
	// Simplify drops points that are within SimplifyTolerance of the line
	// between the points around them.
	Simplify bool
	// SimplifyTolerance is how far a dropped point may be off that line, in
	// millimetres.
	SimplifyTolerance float64
}

// Default returns the options the app starts with: reorder and simplify, and
// join ends closer than 0.3 mm.
func Default() Options {
	return Options{Reorder: true, Join: true, JoinTolerance: 0.3, Simplify: true, SimplifyTolerance: 0.05}
}

// Apply runs the options over d and returns the result. Layers keep their
// order, so a multi-pen plot still plots one pen at a time.
func Apply(d geom.Drawing, opt Options) geom.Drawing {
	out := d.Clone()
	for li := range out.Layers {
		paths := out.Layers[li].Paths
		if opt.Simplify && opt.SimplifyTolerance > 0 {
			for i := range paths {
				paths[i] = geom.Path{Points: Simplify(paths[i].Points, opt.SimplifyTolerance)}
			}
		}
		if opt.Join && opt.JoinTolerance > 0 {
			paths = Join(paths, opt.JoinTolerance)
		}
		if opt.Reorder {
			paths = Reorder(paths, geom.Vec{})
		}
		out.Layers[li].Paths = paths
	}
	return out
}

// Reorder sorts paths into the order that starts each nearest to the end of
// the one before. The first stroke is the one nearest from, so the plot starts
// near the page origin.
func Reorder(paths []geom.Path, from geom.Vec) []geom.Path {
	if len(paths) < 2 {
		return paths
	}
	left := make([]geom.Path, len(paths))
	copy(left, paths)
	out := make([]geom.Path, 0, len(paths))
	at := from
	for len(left) > 0 {
		best, bestD, reverse := 0, math.Inf(1), false
		for i, p := range left {
			if len(p.Points) == 0 {
				continue
			}
			if d := at.Dist(p.Points[0]); d < bestD {
				best, bestD, reverse = i, d, false
			}
			if d := at.Dist(p.Points[len(p.Points)-1]); d < bestD {
				best, bestD, reverse = i, d, true
			}
		}
		p := left[best]
		if reverse {
			p = reversePath(p)
		}
		out = append(out, p)
		if n := len(p.Points); n > 0 {
			at = p.Points[n-1]
		}
		left = append(left[:best], left[best+1:]...)
	}
	return out
}

func reversePath(p geom.Path) geom.Path {
	out := geom.Path{Points: make([]geom.Vec, len(p.Points))}
	for i, v := range p.Points {
		out.Points[len(p.Points)-1-i] = v
	}
	return out
}

// Join joins paths whose ends meet within tolerance into longer strokes. It
// returns fewer paths, each drawn without a pen lift.
func Join(paths []geom.Path, tolerance float64) []geom.Path {
	out := make([]geom.Path, 0, len(paths))
	used := make([]bool, len(paths))
	for i, p := range paths {
		if used[i] || len(p.Points) == 0 {
			continue
		}
		used[i] = true
		cur := p.Clone()
		for {
			joined := false
			for j, q := range paths {
				if used[j] || len(q.Points) == 0 {
					continue
				}
				head, tail := q.Points[0], q.Points[len(q.Points)-1]
				curTail := cur.Points[len(cur.Points)-1]
				switch {
				case curTail.Dist(head) <= tolerance:
					cur.Points = append(cur.Points, q.Points[1:]...)
				case curTail.Dist(tail) <= tolerance:
					cur.Points = append(cur.Points, reversePath(q).Points[1:]...)
				default:
					continue
				}
				used[j] = true
				joined = true
			}
			if !joined {
				break
			}
		}
		out = append(out, cur)
	}
	return out
}

// Simplify returns points with the ones that stay within tolerance of the line
// between the points kept on both sides removed (the Douglas–Peucker
// algorithm). The first and last points are always kept.
func Simplify(points []geom.Vec, tolerance float64) []geom.Vec {
	if len(points) < 3 || tolerance <= 0 {
		return points
	}
	keep := make([]bool, len(points))
	keep[0], keep[len(points)-1] = true, true
	simplify(points, 0, len(points)-1, tolerance, keep)
	out := make([]geom.Vec, 0, len(points))
	for i, v := range points {
		if keep[i] {
			out = append(out, v)
		}
	}
	return out
}

func simplify(pts []geom.Vec, first, last int, tol float64, keep []bool) {
	if last <= first+1 {
		return
	}
	var idx int
	var maxD float64
	for i := first + 1; i < last; i++ {
		if d := distToSegment(pts[i], pts[first], pts[last]); d > maxD {
			idx, maxD = i, d
		}
	}
	if maxD > tol {
		keep[idx] = true
		simplify(pts, first, idx, tol, keep)
		simplify(pts, idx, last, tol, keep)
	}
}

// distToSegment returns the distance from p to the line from a to b.
func distToSegment(p, a, b geom.Vec) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	n := dx*dx + dy*dy
	if n == 0 {
		return p.Dist(a)
	}
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / n
	t = math.Max(0, math.Min(1, t))
	return p.Dist(geom.Vec{X: a.X + t*dx, Y: a.Y + t*dy})
}

// AirTravel returns the length in millimetres the pen travels with no ink
// down: from the origin to the first stroke, and between the strokes.
func AirTravel(paths []geom.Path) float64 {
	var total float64
	at := geom.Vec{}
	for _, p := range paths {
		if len(p.Points) == 0 {
			continue
		}
		total += at.Dist(p.Points[0])
		at = p.Points[len(p.Points)-1]
	}
	return total
}
