package svgpath

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/mindsgn/lyplotter/internal/geom"
)

// maxStep is the longest straight segment a curve is cut into, in user
// units. The plotter draws straight moves, so curves become short ones.
const maxStep = 0.6

// ParseTransform reads an SVG transform attribute, such as
// "translate(10 20) rotate(45)". It returns the matrix they add up to.
func ParseTransform(s string) (geom.Matrix, error) {
	m := geom.Identity()
	for {
		s = strings.TrimLeft(s, " \t\r\n,")
		if s == "" {
			return m, nil
		}
		i := strings.IndexByte(s, '(')
		if i < 0 {
			return m, fmt.Errorf("transform: missing ( in %q", s)
		}
		name := strings.TrimSpace(s[:i])
		j := strings.IndexByte(s[i:], ')')
		if j < 0 {
			return m, fmt.Errorf("transform: missing ) in %q", s)
		}
		args := splitNumbers(s[i+1 : i+j])
		s = s[i+j+1:]
		var t geom.Matrix
		switch name {
		case "translate":
			t = geom.TranslateM(arg(args, 0), arg(args, 1))
		case "scale":
			if len(args) == 1 {
				t = geom.ScaleM(args[0], args[0])
			} else {
				t = geom.ScaleM(arg(args, 0), arg(args, 1))
			}
		case "rotate":
			t = geom.RotateM(arg(args, 0))
			if len(args) >= 3 {
				cx, cy := args[1], args[2]
				// Turn about (cx, cy): move it to 0, turn, move it back.
				t = geom.TranslateM(cx, cy).Mul(t).Mul(geom.TranslateM(-cx, -cy))
			}
		case "matrix":
			if len(args) < 6 {
				return m, errors.New("transform: matrix needs six numbers")
			}
			t = geom.Matrix{A: args[0], B: args[1], C: args[2], D: args[3], E: args[4], F: args[5]}
		case "skewX":
			t = geom.Matrix{A: 1, D: 1, C: math.Tan(arg(args, 0) * math.Pi / 180)}
		case "skewY":
			t = geom.Matrix{A: 1, D: 1, B: math.Tan(arg(args, 0) * math.Pi / 180)}
		default:
			return m, fmt.Errorf("transform: unknown %q", name)
		}
		m = m.Mul(t)
	}
}

func arg(a []float64, i int) float64 {
	if i < len(a) {
		return a[i]
	}
	return 0
}

// ParsePathData reads SVG path data, the d attribute of a <path>, into
// strokes. It returns one stroke per subpath, and gives up with an error that
// says where the data stops making sense.
func ParsePathData(d string) ([]geom.Path, error) {
	p := &pathParser{s: d}
	return p.parse()
}

type pathParser struct {
	s string
	i int
	// cur is the current point, start the subpath's first point, and ctrl
	// the last control point for the S and T commands.
	cur, start, ctrl geom.Vec
	has              bool
	paths            []geom.Path
	cmd              byte
}

func (p *pathParser) parse() ([]geom.Path, error) {
	for {
		p.skip()
		if p.i >= len(p.s) {
			break
		}
		c := p.s[p.i]
		if isCommand(c) {
			if !p.has && c != 'M' && c != 'm' {
				return nil, fmt.Errorf("path data: starts with %q, not a move", c)
			}
			p.cmd = c
			p.i++
		} else if p.cmd == 0 {
			return nil, fmt.Errorf("path data: starts with %q, not a command", c)
		} else if p.cmd == 'M' {
			p.cmd = 'L'
		} else if p.cmd == 'm' {
			p.cmd = 'l'
		}
		if err := p.run(); err != nil {
			return nil, err
		}
	}
	if len(p.paths) == 0 {
		return nil, errors.New("path data: nothing to draw")
	}
	return p.paths, nil
}

func isCommand(c byte) bool {
	switch c {
	case 'M', 'm', 'L', 'l', 'H', 'h', 'V', 'v', 'C', 'c', 'S', 's',
		'Q', 'q', 'T', 't', 'A', 'a', 'Z', 'z':
		return true
	}
	return false
}

// run reads the numbers of the current command and draws it.
func (p *pathParser) run() error {
	rel := p.cmd >= 'a' && p.cmd <= 'z'
	base := p.cur
	if !p.has {
		base = geom.Vec{}
	}
	switch p.cmd {
	case 'M', 'm':
		v, err := p.vec()
		if err != nil {
			return err
		}
		if rel {
			v = base.Add(v)
		}
		p.cur, p.start, p.has = v, v, true
		p.paths = append(p.paths, geom.Path{Points: []geom.Vec{v}})
	case 'L', 'l':
		v, err := p.vec()
		if err != nil {
			return err
		}
		if rel {
			v = p.cur.Add(v)
		}
		p.lineTo(v)
	case 'H', 'h':
		x, err := p.num()
		if err != nil {
			return err
		}
		if rel {
			x += p.cur.X
		}
		p.lineTo(geom.Vec{X: x, Y: p.cur.Y})
	case 'V', 'v':
		y, err := p.num()
		if err != nil {
			return err
		}
		if rel {
			y += p.cur.Y
		}
		p.lineTo(geom.Vec{X: p.cur.X, Y: y})
	case 'C', 'c', 'S', 's':
		var c1, c2, end geom.Vec
		var err error
		if p.cmd == 'C' || p.cmd == 'c' {
			if c1, err = p.vec(); err != nil {
				return err
			}
			if c2, err = p.vec(); err != nil {
				return err
			}
			if end, err = p.vec(); err != nil {
				return err
			}
			if rel {
				c1, c2, end = p.cur.Add(c1), p.cur.Add(c2), p.cur.Add(end)
			}
		} else {
			// S: the first control point mirrors the last one.
			c1 = p.cur.Add(p.cur.Sub(p.lastCtrl()))
			if c2, err = p.vec(); err != nil {
				return err
			}
			if end, err = p.vec(); err != nil {
				return err
			}
			if rel {
				c2, end = p.cur.Add(c2), p.cur.Add(end)
			}
		}
		p.curveTo(c1, c2, end)
		p.ctrl = c2
	case 'Q', 'q', 'T', 't':
		var c, end geom.Vec
		var err error
		if p.cmd == 'Q' || p.cmd == 'q' {
			if c, err = p.vec(); err != nil {
				return err
			}
			if end, err = p.vec(); err != nil {
				return err
			}
			if rel {
				c, end = p.cur.Add(c), p.cur.Add(end)
			}
		} else {
			c = p.cur.Add(p.cur.Sub(p.lastCtrl()))
			if end, err = p.vec(); err != nil {
				return err
			}
			if rel {
				end = p.cur.Add(end)
			}
		}
		// A quadratic is the cubic with both controls two thirds of the way.
		c1 := p.cur.Add(c.Sub(p.cur).Mul(2.0 / 3.0))
		c2 := end.Add(c.Sub(end).Mul(2.0 / 3.0))
		p.curveTo(c1, c2, end)
		p.ctrl = c
	case 'A', 'a':
		rx, err := p.num()
		if err != nil {
			return err
		}
		ry, err := p.num()
		if err != nil {
			return err
		}
		rot, err := p.num()
		if err != nil {
			return err
		}
		large, err := p.flag()
		if err != nil {
			return err
		}
		sweep, err := p.flag()
		if err != nil {
			return err
		}
		end, err := p.vec()
		if err != nil {
			return err
		}
		if rel {
			end = p.cur.Add(end)
		}
		p.arcTo(rx, ry, rot, large, sweep, end)
	case 'Z', 'z':
		if p.has {
			p.lineTo(p.start)
			p.cur = p.start
		}
	default:
		return fmt.Errorf("path data: unknown command %q", p.cmd)
	}
	return nil
}

// ctrl is the last control point, for S and T.
func (p *pathParser) lastCtrl() geom.Vec {
	return p.ctrl
}

func (p *pathParser) lineTo(v geom.Vec) {
	if !p.has || len(p.paths) == 0 {
		p.paths = append(p.paths, geom.Path{Points: []geom.Vec{v}})
		p.cur, p.has = v, true
		return
	}
	last := &p.paths[len(p.paths)-1]
	if n := len(last.Points); n > 0 && last.Points[n-1] == v {
		return
	}
	last.Points = append(last.Points, v)
	p.cur = v
}

// curveTo adds a cubic Bézier from the current point to end.
func (p *pathParser) curveTo(c1, c2, end geom.Vec) {
	from := p.cur
	n := steps(from, c1, c2, end)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		p.lineTo(cubicAt(from, c1, c2, end, t))
	}
}

func cubicAt(p0, p1, p2, p3 geom.Vec, t float64) geom.Vec {
	u := 1 - t
	a, b, c, d := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
	return geom.Vec{
		X: a*p0.X + b*p1.X + c*p2.X + d*p3.X,
		Y: a*p0.Y + b*p1.Y + c*p2.Y + d*p3.Y,
	}
}

// steps returns how many straight pieces a curve needs to stay within
// maxStep.
func steps(pts ...geom.Vec) int {
	var n float64
	for i := 1; i < len(pts); i++ {
		n += pts[i-1].Dist(pts[i])
	}
	s := int(math.Ceil(n / maxStep))
	return min(max(s, 2), 400)
}

// arcTo adds an elliptical arc, as SVG's A command draws it, sampled into
// straight pieces.
func (p *pathParser) arcTo(rx, ry, rot float64, large, sweep bool, end geom.Vec) {
	from := p.cur
	if rx == 0 || ry == 0 || (from.X == end.X && from.Y == end.Y) {
		p.lineTo(end)
		return
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	phi := rot * math.Pi / 180
	cosPhi, sinPhi := math.Cos(phi), math.Sin(phi)
	dx2, dy2 := (from.X-end.X)/2, (from.Y-end.Y)/2
	x1 := cosPhi*dx2 + sinPhi*dy2
	y1 := -sinPhi*dx2 + cosPhi*dy2
	// Scale the radii up when they are too small to span the endpoints.
	lambda := (x1*x1)/(rx*rx) + (y1*y1)/(ry*ry)
	if lambda > 1 {
		s := math.Sqrt(lambda)
		rx, ry = rx*s, ry*s
	}
	num := rx*rx*ry*ry - rx*rx*y1*y1 - ry*ry*x1*x1
	den := rx*rx*y1*y1 + ry*ry*x1*x1
	coef := 0.0
	if den != 0 {
		coef = math.Sqrt(math.Max(0, num/den))
	}
	if large == sweep {
		coef = -coef
	}
	cx1 := coef * rx * y1 / ry
	cy1 := -coef * ry * x1 / rx
	cx := cosPhi*cx1 - sinPhi*cy1 + (from.X+end.X)/2
	cy := sinPhi*cx1 + cosPhi*cy1 + (from.Y+end.Y)/2
	theta1 := angle(1, 0, (x1-cx1)/rx, (y1-cy1)/ry)
	dTheta := angle((x1-cx1)/rx, (y1-cy1)/ry, (-x1-cx1)/rx, (-y1-cy1)/ry)
	if !sweep && dTheta > 0 {
		dTheta -= 2 * math.Pi
	}
	if sweep && dTheta < 0 {
		dTheta += 2 * math.Pi
	}
	n := steps(geom.Vec{X: from.X, Y: from.Y}, geom.Vec{X: end.X, Y: end.Y})
	n = max(n, int(math.Abs(dTheta)/(math.Pi/8))+1)
	n = min(n, 400)
	for i := 1; i <= n; i++ {
		t := theta1 + dTheta*float64(i)/float64(n)
		ex, ey := rx*math.Cos(t), ry*math.Sin(t)
		p.lineTo(geom.Vec{X: cosPhi*ex - sinPhi*ey + cx, Y: sinPhi*ex + cosPhi*ey + cy})
	}
	p.cur = end
}

// angle returns the signed angle between two vectors.
func angle(ux, uy, vx, vy float64) float64 {
	dot := ux*vx + uy*vy
	n := math.Hypot(ux, uy) * math.Hypot(vx, vy)
	if n == 0 {
		return 0
	}
	a := math.Acos(math.Max(-1, math.Min(1, dot/n)))
	if ux*vy-uy*vx < 0 {
		return -a
	}
	return a
}

func (p *pathParser) skip() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\r', '\n', ',':
			p.i++
		default:
			return
		}
	}
}

func (p *pathParser) num() (float64, error) {
	p.skip()
	start := p.i
	if p.i < len(p.s) && (p.s[p.i] == '-' || p.s[p.i] == '+') {
		p.i++
	}
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		p.i++
	}
	if p.i < len(p.s) && p.s[p.i] == '.' {
		p.i++
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			p.i++
		}
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '-' || p.s[p.i] == '+') {
			p.i++
		}
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			p.i++
		}
	}
	if start == p.i {
		return 0, fmt.Errorf("path data: expected a number at %d in %q", start, p.s)
	}
	v, err := strconv.ParseFloat(p.s[start:p.i], 64)
	if err != nil {
		return 0, fmt.Errorf("path data: %w", err)
	}
	return v, nil
}

func (p *pathParser) vec() (geom.Vec, error) {
	x, err := p.num()
	if err != nil {
		return geom.Vec{}, err
	}
	y, err := p.num()
	if err != nil {
		return geom.Vec{}, err
	}
	return geom.Vec{X: x, Y: y}, nil
}

func (p *pathParser) flag() (bool, error) {
	p.skip()
	if p.i < len(p.s) && (p.s[p.i] == '0' || p.s[p.i] == '1') {
		v := p.s[p.i] == '1'
		p.i++
		return v, nil
	}
	return false, fmt.Errorf("path data: expected a flag at %d in %q", p.i, p.s)
}

// splitNumbers reads every number in s, ignoring separators.
func splitNumbers(s string) []float64 {
	var out []float64
	for i := 0; i < len(s); {
		c := s[i]
		if (c >= '0' && c <= '9') || c == '-' || c == '+' || c == '.' {
			j := i
			if c == '-' || c == '+' {
				j++
			}
			for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == '.') {
				j++
			}
			if j < len(s) && (s[j] == 'e' || s[j] == 'E') {
				k := j + 1
				if k < len(s) && (s[k] == '-' || s[k] == '+') {
					k++
				}
				for k < len(s) && s[k] >= '0' && s[k] <= '9' {
					k++
				}
				if k > j+1 {
					j = k
				}
			}
			if v, err := strconv.ParseFloat(s[i:j], 64); err == nil {
				out = append(out, v)
				i = j
				continue
			}
		}
		i++
	}
	return out
}

func cos(a float64) float64 { return math.Cos(a) }
func sin(a float64) float64 { return math.Sin(a) }
