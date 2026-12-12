package svgimport

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/mindsgn/plotter/internal/geom"
)

// ParsePathData turns SVG path data into polylines in the path's own (y-down) units.
// Curves are flattened so the deviation stays under tol units.
func ParsePathData(d string, tol float64) ([]geom.Polyline, error) {
	if tol <= 0 {
		tol = 0.05
	}
	t := &tokenizer{s: d}
	var (
		out        []geom.Polyline
		cur        geom.Polyline
		pos, start geom.Point
		lastCmd    byte
		lastCtrl   geom.Point
	)
	flush := func() {
		if len(cur) > 1 {
			out = append(out, cur)
		}
		cur = nil
	}
	for {
		cmd, ok := t.command(lastCmd)
		if !ok {
			break
		}
		rel := cmd >= 'a'
		up := cmd &^ 0x20
		num := func(n int) ([]float64, error) {
			v := make([]float64, n)
			for i := range v {
				f, err := t.number()
				if err != nil {
					return nil, fmt.Errorf("path command %c: %w", cmd, err)
				}
				v[i] = f
			}
			return v, nil
		}
		abs := func(x, y float64) geom.Point {
			if rel {
				return geom.Point{X: pos.X + x, Y: pos.Y + y}
			}
			return geom.Point{X: x, Y: y}
		}
		switch up {
		case 'M':
			v, err := num(2)
			if err != nil {
				return out, err
			}
			flush()
			pos = abs(v[0], v[1])
			start = pos
			cur = geom.Polyline{pos}
			if rel {
				cmd = 'l'
			} else {
				cmd = 'L'
			}
		case 'L':
			v, err := num(2)
			if err != nil {
				return out, err
			}
			pos = abs(v[0], v[1])
			cur = append(cur, pos)
		case 'H':
			v, err := num(1)
			if err != nil {
				return out, err
			}
			if rel {
				pos.X += v[0]
			} else {
				pos.X = v[0]
			}
			cur = append(cur, pos)
		case 'V':
			v, err := num(1)
			if err != nil {
				return out, err
			}
			if rel {
				pos.Y += v[0]
			} else {
				pos.Y = v[0]
			}
			cur = append(cur, pos)
		case 'C':
			v, err := num(6)
			if err != nil {
				return out, err
			}
			c1, c2, p := abs(v[0], v[1]), abs(v[2], v[3]), abs(v[4], v[5])
			cur = append(cur, cubic(pos, c1, c2, p, tol)...)
			pos, lastCtrl = p, c2
		case 'S':
			v, err := num(4)
			if err != nil {
				return out, err
			}
			c1 := pos
			if strings.ContainsRune("CcSs", rune(lastCmd)) {
				c1 = geom.Point{X: 2*pos.X - lastCtrl.X, Y: 2*pos.Y - lastCtrl.Y}
			}
			c2, p := abs(v[0], v[1]), abs(v[2], v[3])
			cur = append(cur, cubic(pos, c1, c2, p, tol)...)
			pos, lastCtrl = p, c2
		case 'Q':
			v, err := num(4)
			if err != nil {
				return out, err
			}
			c, p := abs(v[0], v[1]), abs(v[2], v[3])
			cur = append(cur, quad(pos, c, p, tol)...)
			pos, lastCtrl = p, c
		case 'T':
			v, err := num(2)
			if err != nil {
				return out, err
			}
			c := pos
			if strings.ContainsRune("QqTt", rune(lastCmd)) {
				c = geom.Point{X: 2*pos.X - lastCtrl.X, Y: 2*pos.Y - lastCtrl.Y}
			}
			p := abs(v[0], v[1])
			cur = append(cur, quad(pos, c, p, tol)...)
			pos, lastCtrl = p, c
		case 'A':
			rx, err := t.number()
			if err != nil {
				return out, err
			}
			ry, _ := t.number()
			rot, _ := t.number()
			la, _ := t.flag()
			sw, _ := t.flag()
			x, _ := t.number()
			y, err := t.number()
			if err != nil {
				return out, fmt.Errorf("path command A: %w", err)
			}
			p := abs(x, y)
			cur = append(cur, arc(pos, p, rx, ry, rot, la, sw, tol)...)
			pos = p
		case 'Z':
			if len(cur) > 0 {
				cur = append(cur, start)
			}
			pos = start
			flush()
			cur = geom.Polyline{pos}
		default:
			return out, fmt.Errorf("unknown path command %q", cmd)
		}
		lastCmd = cmd
	}
	flush()
	return out, nil
}

type tokenizer struct {
	s string
	i int
}

func (t *tokenizer) skip() {
	for t.i < len(t.s) && (t.s[t.i] == ' ' || t.s[t.i] == ',' || t.s[t.i] == '\n' || t.s[t.i] == '\t' || t.s[t.i] == '\r') {
		t.i++
	}
}

// command returns the next command letter, or repeats the previous one when
// numbers follow it (implicit repetition).
func (t *tokenizer) command(prev byte) (byte, bool) {
	t.skip()
	if t.i >= len(t.s) {
		return 0, false
	}
	c := t.s[t.i]
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
		t.i++
		return c, true
	}
	if prev == 0 || prev == 'z' || prev == 'Z' {
		return 0, false
	}
	return prev, true
}

func (t *tokenizer) flag() (bool, error) {
	t.skip()
	if t.i < len(t.s) && (t.s[t.i] == '0' || t.s[t.i] == '1') {
		t.i++
		return t.s[t.i-1] == '1', nil
	}
	return false, fmt.Errorf("bad arc flag")
}

func (t *tokenizer) number() (float64, error) {
	t.skip()
	j := t.i
	if j < len(t.s) && (t.s[j] == '+' || t.s[j] == '-') {
		j++
	}
	dot, digits := false, false
	for j < len(t.s) {
		c := t.s[j]
		if c >= '0' && c <= '9' {
			digits = true
			j++
		} else if c == '.' && !dot {
			dot = true
			j++
		} else if (c == 'e' || c == 'E') && digits {
			j++
			if j < len(t.s) && (t.s[j] == '+' || t.s[j] == '-') {
				j++
			}
		} else {
			break
		}
	}
	if !digits {
		return 0, fmt.Errorf("expected number at %d", t.i)
	}
	f, err := strconv.ParseFloat(t.s[t.i:j], 64)
	t.i = j
	return f, err
}

func steps(length, tol float64) int {
	n := int(math.Ceil(math.Sqrt(length / (8 * tol))))
	if n < 4 {
		n = 4
	}
	if n > 200 {
		n = 200
	}
	return n
}

func cubic(p0, p1, p2, p3 geom.Point, tol float64) geom.Polyline {
	n := steps(p0.Dist(p1)+p1.Dist(p2)+p2.Dist(p3), tol)
	out := make(geom.Polyline, 0, n)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		out = append(out, geom.Point{
			X: u*u*u*p0.X + 3*u*u*t*p1.X + 3*u*t*t*p2.X + t*t*t*p3.X,
			Y: u*u*u*p0.Y + 3*u*u*t*p1.Y + 3*u*t*t*p2.Y + t*t*t*p3.Y,
		})
	}
	return out
}

func quad(p0, p1, p2 geom.Point, tol float64) geom.Polyline {
	n := steps(p0.Dist(p1)+p1.Dist(p2), tol)
	out := make(geom.Polyline, 0, n)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		out = append(out, geom.Point{X: u*u*p0.X + 2*u*t*p1.X + t*t*p2.X, Y: u*u*p0.Y + 2*u*t*p1.Y + t*t*p2.Y})
	}
	return out
}

// arc implements the SVG endpoint-to-centre arc conversion (F.6.5).
func arc(p0, p1 geom.Point, rx, ry, rotDeg float64, large, sweep bool, tol float64) geom.Polyline {
	if p0 == p1 {
		return nil
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		return geom.Polyline{p1}
	}
	phi := rotDeg * math.Pi / 180
	cp, sp := math.Cos(phi), math.Sin(phi)
	dx, dy := (p0.X-p1.X)/2, (p0.Y-p1.Y)/2
	x1, y1 := cp*dx+sp*dy, -sp*dx+cp*dy
	if l := x1*x1/(rx*rx) + y1*y1/(ry*ry); l > 1 {
		s := math.Sqrt(l)
		rx, ry = rx*s, ry*s
	}
	num := rx*rx*ry*ry - rx*rx*y1*y1 - ry*ry*x1*x1
	den := rx*rx*y1*y1 + ry*ry*x1*x1
	co := 0.0
	if den != 0 && num > 0 {
		co = math.Sqrt(num / den)
	}
	if large == sweep {
		co = -co
	}
	cxp, cyp := co*rx*y1/ry, -co*ry*x1/rx
	cx := cp*cxp - sp*cyp + (p0.X+p1.X)/2
	cy := sp*cxp + cp*cyp + (p0.Y+p1.Y)/2
	ang := func(ux, uy, vx, vy float64) float64 {
		a := math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
		return a
	}
	th1 := ang(1, 0, (x1-cxp)/rx, (y1-cyp)/ry)
	dth := ang((x1-cxp)/rx, (y1-cyp)/ry, (-x1-cxp)/rx, (-y1-cyp)/ry)
	if !sweep && dth > 0 {
		dth -= 2 * math.Pi
	} else if sweep && dth < 0 {
		dth += 2 * math.Pi
	}
	n := steps(math.Abs(dth)*math.Max(rx, ry), tol)
	if n < 8 {
		n = 8
	}
	out := make(geom.Polyline, 0, n)
	for i := 1; i <= n; i++ {
		a := th1 + dth*float64(i)/float64(n)
		ca, sa := math.Cos(a), math.Sin(a)
		out = append(out, geom.Point{X: cp*rx*ca - sp*ry*sa + cx, Y: sp*rx*ca + cp*ry*sa + cy})
	}
	out[len(out)-1] = p1
	return out
}
