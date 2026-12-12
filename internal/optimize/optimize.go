// Package optimize prepares strokes for plotting: fit to the page, simplify,
// join touching strokes and reorder them to cut pen-up travel (as vpype's
// linesort/linemerge/linesimplify do).
package optimize

import (
	"math"

	"github.com/mindsgn/plotter/internal/geom"
	"github.com/mindsgn/plotter/internal/page"
)

// Options select the optimisation passes.
type Options struct {
	Simplify     float64    // RDP tolerance in mm; 0 disables
	JoinTol      float64    // join strokes whose ends are closer than this; 0 disables
	MinLength    float64    // drop strokes shorter than this
	Reorder      bool       // nearest-neighbour ordering
	AllowReverse bool       // let the sorter draw a stroke backwards
	Start        geom.Point // where the pen starts (usually 0,0)
}

// Default is a sensible starting point for most artwork.
func Default() Options {
	return Options{Simplify: 0.05, JoinTol: 0.1, MinLength: 0.2, Reorder: true, AllowReverse: true}
}

// Stats describe a set of strokes.
type Stats struct {
	Strokes   int
	DrawLen   float64
	TravelLen float64
}

// Measure computes drawing and pen-up travel length when plotting in order from start.
func Measure(paths []geom.Polyline, start geom.Point) Stats {
	s := Stats{Strokes: len(paths)}
	pos := start
	for _, p := range paths {
		if len(p) == 0 {
			continue
		}
		s.TravelLen += pos.Dist(p[0])
		s.DrawLen += p.Length()
		pos = p[len(p)-1]
	}
	return s
}

// Optimize returns new, optimised strokes; the input is not modified.
func Optimize(in []geom.Polyline, o Options) []geom.Polyline {
	paths := make([]geom.Polyline, 0, len(in))
	for _, p := range in {
		if len(p) < 2 {
			continue
		}
		q := append(geom.Polyline(nil), p...)
		if o.Simplify > 0 {
			q = geom.Simplify(q, o.Simplify)
		}
		if q.Length() < o.MinLength {
			continue
		}
		paths = append(paths, q)
	}
	if o.Reorder {
		return sortAndJoin(paths, o)
	}
	if o.JoinTol > 0 {
		return joinInOrder(paths, o.JoinTol)
	}
	return paths
}

// sortAndJoin walks the strokes greedily: from the pen position take the
// nearest unused stroke end; if it is within JoinTol of the pen, continue the
// current stroke instead of lifting the pen.
func sortAndJoin(paths []geom.Polyline, o Options) []geom.Polyline {
	if len(paths) == 0 {
		return paths
	}
	idx := newIndex(paths, o.AllowReverse)
	var out []geom.Polyline
	pos := o.Start
	var cur geom.Polyline
	remaining := len(paths)
	for remaining > 0 {
		id, rev, d := idx.nearest(pos)
		if id < 0 {
			break
		}
		idx.remove(id)
		remaining--
		p := paths[id]
		if rev {
			p = p.Reversed()
		}
		if len(cur) > 0 && o.JoinTol > 0 && d <= o.JoinTol {
			cur = append(cur, p...)
		} else {
			if len(cur) > 0 {
				out = append(out, cur)
			}
			cur = append(geom.Polyline(nil), p...)
		}
		pos = p[len(p)-1]
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// index is a uniform grid over stroke endpoints.
type index struct {
	cell     float64
	cells    map[[2]int][]int32 // endpoint ids (stroke*2 + end)
	paths    []geom.Polyline
	used     []bool
	reverse  bool
	minX     float64
	minY     float64
	nx, ny   int
	liveEnds int
}

func newIndex(paths []geom.Polyline, reverse bool) *index {
	r, _ := geom.BoundsOf(paths)
	cell := math.Max(2, math.Sqrt(math.Max(r.W()*r.H(), 1)/float64(len(paths)*2)))
	ix := &index{cell: cell, cells: map[[2]int][]int32{}, paths: paths, used: make([]bool, len(paths)), reverse: reverse,
		minX: r.Min.X, minY: r.Min.Y}
	ix.nx, ix.ny = int(r.W()/cell)+1, int(r.H()/cell)+1
	for i, p := range paths {
		ix.add(int32(i*2), p[0])
		if reverse {
			ix.add(int32(i*2+1), p[len(p)-1])
		}
	}
	return ix
}

func (ix *index) key(p geom.Point) [2]int {
	return [2]int{int((p.X - ix.minX) / ix.cell), int((p.Y - ix.minY) / ix.cell)}
}
func (ix *index) add(id int32, p geom.Point) {
	k := ix.key(p)
	ix.cells[k] = append(ix.cells[k], id)
	ix.liveEnds++
}
func (ix *index) remove(stroke int) { ix.used[stroke] = true }

func (ix *index) endpoint(id int32) geom.Point {
	p := ix.paths[id/2]
	if id%2 == 0 {
		return p[0]
	}
	return p[len(p)-1]
}

// nearest finds the closest unused endpoint to pos, searching outwards ring by ring.
func (ix *index) nearest(pos geom.Point) (stroke int, rev bool, dist float64) {
	c := ix.key(pos)
	best, bestD := int32(-1), math.Inf(1)
	maxRing := ix.nx
	if ix.ny > maxRing {
		maxRing = ix.ny
	}
	maxRing += int(math.Abs(float64(c[0]))+math.Abs(float64(c[1]))) + 2
	for ring := 0; ring <= maxRing; ring++ {
		for dx := -ring; dx <= ring; dx++ {
			for dy := -ring; dy <= ring; dy++ {
				if ring > 0 && abs(dx) != ring && abs(dy) != ring {
					continue
				}
				k := [2]int{c[0] + dx, c[1] + dy}
				ids := ix.cells[k]
				live := ids[:0]
				for _, id := range ids {
					if ix.used[id/2] {
						continue
					}
					live = append(live, id)
					if d := pos.Dist(ix.endpoint(id)); d < bestD {
						best, bestD = id, d
					}
				}
				if len(ids) > 0 {
					if len(live) == 0 {
						delete(ix.cells, k)
					} else {
						ix.cells[k] = live
					}
				}
			}
		}
		// Anything found within `ring` cells can only be beaten by a point in
		// the next ring if it is further than ring*cell away.
		if best >= 0 && bestD <= float64(ring)*ix.cell {
			break
		}
	}
	if best < 0 {
		return -1, false, 0
	}
	return int(best / 2), best%2 == 1, bestD
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

// Fit scales every layer by one common factor to fit the printable area of the
// page (page minus margin) and, if centre is set, centres the artwork. Layers
// stay aligned with each other. When scaleUp is false small art is never enlarged.
func Fit(layers []geom.Layer, pg page.Size, margin float64, centre, scaleUp bool) []geom.Layer {
	r, ok := geom.LayersBounds(layers)
	if !ok {
		return layers
	}
	aw, ah := pg.W-2*margin, pg.H-2*margin
	s := 1.0
	if r.W() > 0 || r.H() > 0 {
		s = math.Min(aw/math.Max(r.W(), 1e-9), ah/math.Max(r.H(), 1e-9))
	}
	if !scaleUp && s > 1 {
		s = 1
	}
	ox, oy := margin, margin
	if centre {
		ox += (aw - r.W()*s) / 2
		oy += (ah - r.H()*s) / 2
	}
	m := geom.Translate(ox, oy).Mul(geom.Scale(s, s)).Mul(geom.Translate(-r.Min.X, -r.Min.Y))
	out := make([]geom.Layer, len(layers))
	for i, l := range layers {
		out[i] = l
		out[i].Paths = geom.Transform(l.Paths, m)
	}
	return out
}

// joinInOrder merges consecutive strokes whose end meets the next start.
func joinInOrder(paths []geom.Polyline, tol float64) []geom.Polyline {
	var out []geom.Polyline
	for _, p := range paths {
		if n := len(out); n > 0 && out[n-1][len(out[n-1])-1].Dist(p[0]) <= tol {
			out[n-1] = append(out[n-1], p...)
			continue
		}
		out = append(out, p)
	}
	return out
}
