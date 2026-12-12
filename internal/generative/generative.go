// Package generative creates algorithmic line art (spirographs, rings, flow
// fields, L-systems, Lissajous curves) sized to a drawing area in millimetres.
package generative

import (
	"fmt"
	"math"
	"math/rand"

	"github.com/mindsgn/plotter/internal/geom"
)

// Kind names a generator.
type Kind string

const (
	Spirograph Kind = "Spirograph"
	Rings      Kind = "Concentric rings"
	FlowField  Kind = "Flow field"
	LSystem    Kind = "L-system"
	Lissajous  Kind = "Lissajous"
)

// Kinds lists generators in UI order.
func Kinds() []string {
	return []string{string(Spirograph), string(Rings), string(FlowField), string(LSystem), string(Lissajous)}
}

// Params are generator inputs. Unknown keys are ignored; missing keys use defaults.
type Params map[string]float64

func (p Params) get(k string, d float64) float64 {
	if v, ok := p[k]; ok {
		return v
	}
	return d
}

// Defaults returns the parameters (and defaults) a generator understands.
func Defaults(k Kind) Params {
	switch k {
	case Spirograph:
		return Params{"R": 50, "r": 17, "d": 30, "turns": 17}
	case Rings:
		return Params{"count": 24, "wobble": 2}
	case FlowField:
		return Params{"lines": 400, "steps": 60, "step": 1.2, "scale": 0.02}
	case LSystem:
		return Params{"iterations": 5, "angle": 25}
	case Lissajous:
		return Params{"a": 3, "b": 4, "phase": 90}
	}
	return Params{}
}

// Generate makes strokes inside a w×h box starting at the origin. The same seed
// always gives the same drawing.
func Generate(k Kind, p Params, seed int64, w, h float64) ([]geom.Polyline, error) {
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("drawing area must be positive")
	}
	rng := rand.New(rand.NewSource(seed))
	switch k {
	case Spirograph:
		return spirograph(p, w, h), nil
	case Rings:
		return rings(p, rng, w, h), nil
	case FlowField:
		return flowField(p, rng, w, h), nil
	case LSystem:
		return lsystem(p, w, h), nil
	case Lissajous:
		return lissajous(p, w, h), nil
	}
	return nil, fmt.Errorf("unknown generator %q", k)
}

func spirograph(p Params, w, h float64) []geom.Polyline {
	R, r, d := p.get("R", 50), p.get("r", 17), p.get("d", 30)
	turns := p.get("turns", 17)
	if r <= 0 || R <= 0 {
		return nil
	}
	n := int(turns*2*math.Pi/0.02) + 1
	line := make(geom.Polyline, 0, n)
	for i := 0; i < n; i++ {
		t := float64(i) * 0.02
		line = append(line, geom.Point{
			X: (R-r)*math.Cos(t) + d*math.Cos((R-r)/r*t),
			Y: (R-r)*math.Sin(t) - d*math.Sin((R-r)/r*t),
		})
	}
	return fit([]geom.Polyline{line}, w, h)
}

func rings(p Params, rng *rand.Rand, w, h float64) []geom.Polyline {
	count, wob := int(p.get("count", 24)), p.get("wobble", 2)
	cx, cy := w/2, h/2
	rmax := math.Min(w, h)/2 - math.Abs(wob)
	var out []geom.Polyline
	for i := 1; i <= count; i++ {
		r := rmax * float64(i) / float64(count)
		ph1, ph2 := rng.Float64()*2*math.Pi, rng.Float64()*2*math.Pi
		ring := make(geom.Polyline, 0, 181)
		for j := 0; j <= 180; j++ {
			a := 2 * math.Pi * float64(j) / 180
			rr := r + wob*float64(i)/float64(count)*math.Sin(3*a+ph1)*math.Sin(2*a+ph2)
			ring = append(ring, geom.Point{X: cx + rr*math.Cos(a), Y: cy + rr*math.Sin(a)})
		}
		out = append(out, ring)
	}
	return out
}

// noise is smooth 2D value noise in [0,1).
func noise(seed int64) func(x, y float64) float64 {
	hash := func(ix, iy int) float64 {
		n := int64(ix)*374761393 + int64(iy)*668265263 + seed*2147483647
		n = (n ^ (n >> 13)) * 1274126177
		n ^= n >> 16
		return float64(uint32(n)%100000) / 100000
	}
	sm := func(t float64) float64 { return t * t * (3 - 2*t) }
	return func(x, y float64) float64 {
		ix, iy := int(math.Floor(x)), int(math.Floor(y))
		fx, fy := sm(x-float64(ix)), sm(y-float64(iy))
		a, b := hash(ix, iy), hash(ix+1, iy)
		c, d := hash(ix, iy+1), hash(ix+1, iy+1)
		return a + (b-a)*fx + (c-a)*fy + (a-b-c+d)*fx*fy
	}
}

func flowField(p Params, rng *rand.Rand, w, h float64) []geom.Polyline {
	lines, steps := int(p.get("lines", 400)), int(p.get("steps", 60))
	step, scale := p.get("step", 1.2), p.get("scale", 0.02)
	nz := noise(rng.Int63())
	var out []geom.Polyline
	for i := 0; i < lines; i++ {
		pt := geom.Point{X: rng.Float64() * w, Y: rng.Float64() * h}
		line := geom.Polyline{pt}
		for s := 0; s < steps; s++ {
			a := nz(pt.X*scale, pt.Y*scale) * 4 * math.Pi
			pt = geom.Point{X: pt.X + step*math.Cos(a), Y: pt.Y + step*math.Sin(a)}
			if pt.X < 0 || pt.X > w || pt.Y < 0 || pt.Y > h {
				break
			}
			line = append(line, pt)
		}
		if len(line) > 2 {
			out = append(out, line)
		}
	}
	return out
}

func lsystem(p Params, w, h float64) []geom.Polyline {
	iters, angle := int(p.get("iterations", 5)), p.get("angle", 25)
	s := "X"
	rules := map[rune]string{'X': "F+[[X]-X]-F[-FX]+X", 'F': "FF"}
	for i := 0; i < iters && len(s) < 400000; i++ {
		var nx []rune
		for _, c := range s {
			if r, ok := rules[c]; ok {
				nx = append(nx, []rune(r)...)
			} else {
				nx = append(nx, c)
			}
		}
		s = string(nx)
	}
	type st struct {
		pos geom.Point
		dir float64
	}
	pos, dir := geom.Point{}, 90.0
	var stack []st
	var out []geom.Polyline
	cur := geom.Polyline{pos}
	for _, c := range s {
		switch c {
		case 'F':
			rad := dir * math.Pi / 180
			pos = geom.Point{X: pos.X + math.Cos(rad), Y: pos.Y + math.Sin(rad)}
			cur = append(cur, pos)
		case '+':
			dir += angle
		case '-':
			dir -= angle
		case '[':
			stack = append(stack, st{pos, dir})
		case ']':
			if len(cur) > 1 {
				out = append(out, cur)
			}
			if n := len(stack); n > 0 {
				pos, dir = stack[n-1].pos, stack[n-1].dir
				stack = stack[:n-1]
			}
			cur = geom.Polyline{pos}
		}
	}
	if len(cur) > 1 {
		out = append(out, cur)
	}
	return fit(out, w, h)
}

func lissajous(p Params, w, h float64) []geom.Polyline {
	a, b, ph := p.get("a", 3), p.get("b", 4), p.get("phase", 90)*math.Pi/180
	line := make(geom.Polyline, 0, 2001)
	for i := 0; i <= 2000; i++ {
		t := 2 * math.Pi * float64(i) / 2000
		line = append(line, geom.Point{X: math.Sin(a*t + ph), Y: math.Sin(b * t)})
	}
	return fit([]geom.Polyline{line}, w, h)
}

// fit scales paths uniformly to fill the box and centres them.
func fit(ps []geom.Polyline, w, h float64) []geom.Polyline {
	r, ok := geom.BoundsOf(ps)
	if !ok || (r.W() == 0 && r.H() == 0) {
		return ps
	}
	s := math.Min(w/math.Max(r.W(), 1e-9), h/math.Max(r.H(), 1e-9))
	m := geom.Translate((w-r.W()*s)/2, (h-r.H()*s)/2).Mul(geom.Scale(s, s)).Mul(geom.Translate(-r.Min.X, -r.Min.Y))
	return geom.Transform(ps, m)
}
