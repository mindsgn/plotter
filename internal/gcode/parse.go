package gcode

import (
	"math"
	"strconv"
	"strings"

	"github.com/mindsgn/plotter/internal/geom"
)

// Segment is one motion (or dwell) of a program.
type Segment struct {
	A, B  geom.Point
	Draw  bool    // pen was down
	Feed  float64 // mm/min
	Line  int     // index into the cleaned lines
	Dwell float64 // seconds; non-zero only for G4 (A == B)
}

// Length of the segment in mm.
func (s Segment) Length() float64 { return s.A.Dist(s.B) }

// Seconds is the ideal duration (no acceleration).
func (s Segment) Seconds() float64 {
	if s.Dwell > 0 {
		return s.Dwell
	}
	if s.Feed <= 0 {
		return 0
	}
	return s.Length() / s.Feed * 60
}

// Program is a parsed job.
type Program struct {
	Lines    []string
	Segments []Segment
	Bounds   geom.Rect
	HasBound bool
	Stats    Stats
}

// Stats summarise a program.
type Stats struct {
	Strokes   int
	DrawLen   float64
	TravelLen float64
	Seconds   float64
}

// State is the modal state after executing some prefix of a program.
type State struct {
	Pos     geom.Point
	PenDown bool
	PenCmd  string // the last M3/M4/M5 line
	Feed    float64
}

type parser struct {
	st       State
	absolute bool
	scale    float64 // to mm
	rapid    float64
}

// Parse interprets cleaned lines. rapidFeed is the speed assumed for G0.
func Parse(lines []string, rapidFeed float64) *Program {
	if rapidFeed <= 0 {
		rapidFeed = 3000
	}
	p := &parser{absolute: true, scale: 1, rapid: rapidFeed}
	prog := &Program{Lines: lines}
	inStroke := false
	for i, l := range lines {
		segs := p.exec(i, l)
		for _, s := range segs {
			prog.Segments = append(prog.Segments, s)
			if s.Dwell > 0 {
				prog.Stats.Seconds += s.Dwell
				continue
			}
			prog.Stats.Seconds += s.Seconds()
			if s.Draw {
				prog.Stats.DrawLen += s.Length()
				if !inStroke {
					prog.Stats.Strokes++
					inStroke = true
				}
				prog.extend(s.A)
				prog.extend(s.B)
			} else {
				prog.Stats.TravelLen += s.Length()
				inStroke = false
			}
		}
	}
	return prog
}

func (p *Program) extend(pt geom.Point) {
	if !p.HasBound {
		p.Bounds = geom.Rect{Min: pt, Max: pt}
		p.HasBound = true
		return
	}
	p.Bounds.Min.X, p.Bounds.Min.Y = math.Min(p.Bounds.Min.X, pt.X), math.Min(p.Bounds.Min.Y, pt.Y)
	p.Bounds.Max.X, p.Bounds.Max.Y = math.Max(p.Bounds.Max.X, pt.X), math.Max(p.Bounds.Max.Y, pt.Y)
}

// StateAt returns the modal state after executing lines[:n].
func StateAt(lines []string, n int, rapidFeed float64) State {
	if n > len(lines) {
		n = len(lines)
	}
	p := &parser{absolute: true, scale: 1, rapid: rapidFeed}
	for i := 0; i < n; i++ {
		p.exec(i, lines[i])
	}
	return p.st
}

// ResumeLines returns the lines to send to continue a job at line n: a short
// preamble that restores units, pen and position, then the rest of the program.
func ResumeLines(lines []string, n int, travelFeed float64) []string {
	if n <= 0 {
		return lines
	}
	st := StateAt(lines, n, travelFeed)
	pre := []string{"G21", "G90", "M5",
		"G1 X" + ftoa(st.Pos.X) + " Y" + ftoa(st.Pos.Y) + " F" + ftoa(travelFeed)}
	if st.PenDown && st.PenCmd != "" {
		pre = append(pre, st.PenCmd)
	}
	if st.Feed > 0 {
		pre = append(pre, "F"+ftoa(st.Feed))
	}
	return append(pre, lines[n:]...)
}

func ftoa(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }

// words splits "G1 X10 Y5.5 F300" or "G1X10Y5.5" into letter/value pairs.
func words(l string) (map[byte][]float64, []byte) {
	m := map[byte][]float64{}
	var order []byte
	l = strings.ToUpper(l)
	i := 0
	for i < len(l) {
		c := l[i]
		if c < 'A' || c > 'Z' {
			i++
			continue
		}
		j := i + 1
		for j < len(l) && (l[j] == '-' || l[j] == '+' || l[j] == '.' || (l[j] >= '0' && l[j] <= '9')) {
			j++
		}
		v, err := strconv.ParseFloat(l[i+1:j], 64)
		if err == nil {
			m[c] = append(m[c], v)
			order = append(order, c)
		}
		i = j
	}
	return m, order
}

func (p *parser) exec(idx int, line string) []Segment {
	w, _ := words(line)
	var out []Segment
	for _, g := range w['G'] {
		switch int(g) {
		case 20:
			p.scale = 25.4
		case 21:
			p.scale = 1
		case 90:
			p.absolute = true
		case 91:
			p.absolute = false
		}
	}
	for _, m := range w['M'] {
		switch int(m) {
		case 3, 4:
			p.st.PenDown, p.st.PenCmd = true, line
		case 5:
			p.st.PenDown, p.st.PenCmd = false, ""
		}
	}
	if f, ok := w['F']; ok {
		p.st.Feed = f[0] * p.scale
	}
	for _, g := range w['G'] {
		switch int(g) {
		case 4:
			secs := 0.0
			if v, ok := w['P']; ok {
				secs = v[0]
			}
			if v, ok := w['S']; ok {
				secs = v[0]
			}
			if secs > 0 {
				out = append(out, Segment{A: p.st.Pos, B: p.st.Pos, Line: idx, Dwell: secs})
			}
		case 0, 1, 2, 3:
			target := p.st.Pos
			if v, ok := w['X']; ok {
				target.X = p.coord(p.st.Pos.X, v[0])
			}
			if v, ok := w['Y']; ok {
				target.Y = p.coord(p.st.Pos.Y, v[0])
			}
			feed := p.st.Feed
			if int(g) == 0 {
				feed = p.rapid
			}
			if feed <= 0 {
				feed = p.rapid
			}
			if int(g) >= 2 {
				i, j := 0.0, 0.0
				if v, ok := w['I']; ok {
					i = v[0] * p.scale
				}
				if v, ok := w['J']; ok {
					j = v[0] * p.scale
				}
				for _, pt := range arcPoints(p.st.Pos, target, i, j, int(g) == 2) {
					out = append(out, Segment{A: p.st.Pos, B: pt, Draw: p.st.PenDown, Feed: feed, Line: idx})
					p.st.Pos = pt
				}
				continue
			}
			if target != p.st.Pos {
				out = append(out, Segment{A: p.st.Pos, B: target, Draw: p.st.PenDown, Feed: feed, Line: idx})
				p.st.Pos = target
			}
		}
	}
	return out
}

func (p *parser) coord(cur, v float64) float64 {
	v *= p.scale
	if p.absolute {
		return v
	}
	return cur + v
}

// arcPoints flattens a G2 (cw) / G3 (ccw) arc with centre offset (i, j).
func arcPoints(from, to geom.Point, i, j float64, cw bool) []geom.Point {
	c := geom.Point{X: from.X + i, Y: from.Y + j}
	r := from.Dist(c)
	a0 := math.Atan2(from.Y-c.Y, from.X-c.X)
	a1 := math.Atan2(to.Y-c.Y, to.X-c.X)
	d := a1 - a0
	if cw {
		for d >= 0 {
			d -= 2 * math.Pi
		}
	} else {
		for d <= 0 {
			d += 2 * math.Pi
		}
	}
	if from == to {
		if cw {
			d = -2 * math.Pi
		} else {
			d = 2 * math.Pi
		}
	}
	n := int(math.Ceil(math.Abs(d) * r / 0.5))
	if n < 8 {
		n = 8
	}
	pts := make([]geom.Point, 0, n)
	for k := 1; k < n; k++ {
		a := a0 + d*float64(k)/float64(n)
		pts = append(pts, geom.Point{X: c.X + r*math.Cos(a), Y: c.Y + r*math.Sin(a)})
	}
	return append(pts, to)
}

// LocateLine finds the program line the machine was executing when it stood at
// wpos after an abort. GRBL acknowledges a line when it is queued, not when it
// has run, so the last acknowledged line is ahead of the pen by the planner
// contents (up to ~25 lines). The segment nearest to wpos among the `window`
// lines up to `acked` is where the pen really was; ties prefer the earlier
// line so a resume repeats a little ink rather than skipping any.
func (p *Program) LocateLine(wpos geom.Point, acked, window int) int {
	lo := acked - window
	if lo < 0 {
		lo = 0
	}
	best, bestD := acked, math.Inf(1)
	for _, s := range p.Segments {
		if s.Line < lo || s.Line > acked || s.Dwell > 0 {
			continue
		}
		if d := distToSegment(wpos, s.A, s.B); d < bestD-1e-9 {
			best, bestD = s.Line, d
		}
	}
	return best
}

func distToSegment(p, a, b geom.Point) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return p.Dist(a)
	}
	t := math.Max(0, math.Min(1, ((p.X-a.X)*dx+(p.Y-a.Y)*dy)/l2))
	return p.Dist(geom.Point{X: a.X + t*dx, Y: a.Y + t*dy})
}
