package view

import (
	"sort"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/mindsgn/plotter/internal/gcode"
	"github.com/mindsgn/plotter/internal/geom"
	"github.com/mindsgn/plotter/internal/page"
)

// canvas caches the vector paths of a program so repainting at 20 Hz while a
// plot runs only extends the "already drawn" path instead of rebuilding it.
type canvas struct {
	prog   *gcode.Program
	ink    ui.Path // every pen-down move
	travel ui.Path // every pen-up move
	done   ui.Path // pen-down moves of segments [0, doneN)
	doneN  int
	pg     page.Size
}

// project maps millimetres (y up) into the DIP rectangle r, keeping the page's
// aspect ratio and centring it.
type project struct {
	ox, oy, k float32
	h         float32
}

func fitPage(r ui.Rect, pg page.Size) project {
	const pad = 16
	kx := (r.W - 2*pad) / float32(pg.W)
	ky := (r.H - 2*pad) / float32(pg.H)
	k := kx
	if ky < k {
		k = ky
	}
	if k < 0.01 {
		k = 0.01
	}
	w, h := float32(pg.W)*k, float32(pg.H)*k
	return project{ox: r.X + (r.W-w)/2, oy: r.Y + (r.H-h)/2, k: k, h: h}
}

func (p project) pt(m geom.Point) (float32, float32) {
	return p.ox + float32(m.X)*p.k, p.oy + p.h - float32(m.Y)*p.k
}

// set replaces the program, rebuilding the cached paths in unit "mm" space; the
// painter scales them with a transform so a resize costs nothing.
func (c *canvas) set(prog *gcode.Program, pg page.Size) {
	c.prog, c.pg = prog, pg
	c.ink.Reset()
	c.travel.Reset()
	c.done.Reset()
	c.doneN = 0
	if prog == nil {
		return
	}
	lastInk, lastTravel := geom.Point{X: -1e9}, geom.Point{X: -1e9}
	for _, sg := range prog.Segments {
		if sg.Dwell > 0 || sg.A == sg.B {
			continue
		}
		if sg.Draw {
			if sg.A != lastInk {
				c.ink.MoveTo(float32(sg.A.X), float32(sg.A.Y))
			}
			c.ink.LineTo(float32(sg.B.X), float32(sg.B.Y))
			lastInk = sg.B
		} else {
			if sg.A != lastTravel {
				c.travel.MoveTo(float32(sg.A.X), float32(sg.A.Y))
			}
			c.travel.LineTo(float32(sg.B.X), float32(sg.B.Y))
			lastTravel = sg.B
		}
	}
}

// segsBefore returns how many segments belong to program lines < line.
func (c *canvas) segsBefore(line int) int {
	if c.prog == nil {
		return 0
	}
	return sort.Search(len(c.prog.Segments), func(i int) bool { return c.prog.Segments[i].Line >= line })
}

// advanceDone extends (or rebuilds) the drawn path to cover n segments.
func (c *canvas) advanceDone(n int) *ui.Path {
	if c.prog == nil {
		return &c.done
	}
	if n < c.doneN {
		c.done.Reset()
		c.doneN = 0
	}
	if n > len(c.prog.Segments) {
		n = len(c.prog.Segments)
	}
	var last geom.Point
	have := false
	if c.doneN > 0 {
		last, have = c.prog.Segments[c.doneN-1].B, true
	}
	for i := c.doneN; i < n; i++ {
		sg := c.prog.Segments[i]
		if !sg.Draw || sg.Dwell > 0 || sg.A == sg.B {
			continue
		}
		if !have || sg.A != last {
			c.done.MoveTo(float32(sg.A.X), float32(sg.A.Y))
		}
		c.done.LineTo(float32(sg.B.X), float32(sg.B.Y))
		last, have = sg.B, true
	}
	c.doneN = n
	return &c.done
}

var (
	paperFill   = s.Hex("#fbfaf7")
	paperEdge   = s.Hex("#b8b5ad")
	inkColor    = s.Hex("#2b2b2b")
	travelColor = s.Hex("#c9a227")
	penColor    = s.Hex("#e5484d")
)

// paint draws the page, the program and the pen. doneSegs segments are shown in
// the accent colour as already plotted; head (optional) is the pen position.
func (c *canvas) paint(p *ui.Painter, r ui.Rect, showTravel bool, doneSegs int, head, partialFrom *geom.Point) {
	pr := fitPage(r, c.pg)
	paper := ui.Rect{X: pr.ox, Y: pr.oy, W: float32(c.pg.W) * pr.k, H: pr.h}
	p.Shadow(paper, 2, 0, 2, 10, 0, s.Hex("#00000040"))
	p.Fill(paper, paperFill, 2)
	p.Border(paper, paperEdge, 1, 2)
	// origin marker
	ox, oy := pr.pt(geom.Point{})
	p.Line(ox-6, oy, ox+6, oy, 1, penColor)
	p.Line(ox, oy-6, ox, oy+6, 1, penColor)
	if c.prog == nil {
		return
	}
	// The cached paths are in mm; scale them into the page rectangle.
	p.Transform(ui.Matrix{A: pr.k, D: -pr.k, X: pr.ox, Y: pr.oy + pr.h}, func() {
		if showTravel {
			p.StrokePath(&c.travel, 0.2, travelColor)
		}
		p.StrokePath(&c.ink, 0.35, inkColor)
		if doneSegs > 0 {
			p.StrokePath(c.advanceDone(doneSegs), 0.45, s.Palette.Accent)
		}
		if partialFrom != nil && head != nil {
			var part ui.Path
			part.MoveTo(float32(partialFrom.X), float32(partialFrom.Y)).LineTo(float32(head.X), float32(head.Y))
			p.StrokePath(&part, 0.45, s.Palette.Accent)
		}
	})
	if head != nil {
		x, y := pr.pt(*head)
		var dot ui.Path
		dot.Circle(x, y, 5)
		p.FillPath(&dot, penColor)
	}
}
