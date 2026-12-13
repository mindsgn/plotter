package app

import (
	"fmt"

	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/mindsgn/lyplotter/internal/geom"
)

// viewport maps page millimetres to the window, with the page's bottom-left at
// (x, y) and Y counting up.
type viewport struct {
	x, y float32
	page geom.Size
	sc   float32
}

// fitPage returns the viewport that puts the page in r with a padding.
func fitPage(r ui.Rect, page geom.Size, pad float32) viewport {
	w, h := r.W-2*pad, r.H-2*pad
	if w <= 0 || h <= 0 {
		w, h = 1, 1
	}
	sc := w / float32(page.W)
	if v := h / float32(page.H); v < sc {
		sc = v
	}
	pw, ph := float32(page.W)*sc, float32(page.H)*sc
	return viewport{
		x:    r.X + (r.W-pw)/2,
		y:    r.Y + (r.H-ph)/2,
		page: page,
		sc:   sc,
	}
}

// paper returns the page's rectangle in the window.
func (v viewport) paper() ui.Rect {
	return ui.Rect{X: v.x, Y: v.y, W: float32(v.page.W) * v.sc, H: float32(v.page.H) * v.sc}
}

// pt returns where a page point is drawn.
func (v viewport) pt(p geom.Vec) (float32, float32) {
	return v.x + float32(p.X)*v.sc, v.y + float32(v.page.H-p.Y)*v.sc
}

// pageAt returns the page point drawn at window point (x, y), the inverse of
// pt.
func (v viewport) pageAt(x, y float32) geom.Vec {
	if v.sc <= 0 {
		return geom.Vec{}
	}
	return geom.Vec{
		X: float64((x - v.x) / v.sc),
		Y: float64(v.page.H) - float64((y-v.y)/v.sc),
	}
}

// screen returns the points of a path in the window.
func (v viewport) screen(p geom.Path) [][2]float32 {
	out := make([][2]float32, 0, len(p.Points))
	for _, pt := range p.Points {
		x, y := v.pt(pt)
		out = append(out, [2]float32{x, y})
	}
	return out
}

// dragCanvas moves the drawing while the pointer drags on the canvas. bounds
// is the canvas box in the window, where the page is drawn, so a pointer move
// becomes a move in millimetres.
func (a *App) dragCanvas(ev ui.PointerEvent, bounds ui.Rect) {
	v := fitPage(bounds, geom.PageSize(a.pageName.Peek()), 14)
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 || a.artwork.Peek().Empty() {
			return
		}
		a.dragging = true
		a.dragAt = v.pageAt(ev.Window.X, ev.Window.Y)
	case ui.PointerMove:
		if !a.dragging {
			return
		}
		at := v.pageAt(ev.Window.X, ev.Window.Y)
		d := at.Sub(a.dragAt)
		a.dragAt = at
		if d.X == 0 && d.Y == 0 {
			return
		}
		a.showArt(a.artwork.Peek().Map(func(p geom.Vec) geom.Vec { return p.Add(d) }))
	case ui.PointerRelease, ui.PointerCancel:
		if !a.dragging {
			return
		}
		a.dragging = false
		a.message.Set("Drawing moved. Generate the G-code again to plot it.")
	}
}

// paintDraw paints the page and the plot so far, on the Draw page.
func (a *App) paintDraw(p *ui.Painter, r ui.Rect) {
	a.paintPlot(p, r, a.plotted.Get(), a.penAt.Get(), a.penIsDown.Get())
}

// paintSim paints the page and the simulated strokes, on the Simulate page.
func (a *App) paintSim(p *ui.Painter, r ui.Rect) {
	a.paintPlot(p, r, a.simPlotted.Get(), a.simPen.Get(), a.simDown.Get())
}

// paintPlot paints the page, the artwork and the strokes drawn so far. The
// plot and the simulator each pass their own strokes and pen, so the two
// pages never show each other's work.
func (a *App) paintPlot(p *ui.Painter, r ui.Rect, plotted []geom.Path, pen geom.Vec, down bool) {
	page := geom.PageSize(a.pageName.Get())
	art := a.artwork.Get()
	margin := floatSetting(a.marginTxt, 5)

	v := fitPage(r, page, 14)
	paper := v.paper()

	// The sheet, its outline, and a faint grid every 10 mm.
	p.Fill(paper, s.Palette.Surface, 3)
	p.Border(paper, s.Palette.Border, 1, 3)
	for mm := 10.0; mm < page.W; mm += 10 {
		x, _ := v.pt(geom.Vec{X: mm})
		p.Line(x, paper.Y, x, paper.Y+paper.H, 1, s.Palette.Border)
	}
	for mm := 10.0; mm < page.H; mm += 10 {
		_, y := v.pt(geom.Vec{Y: mm})
		p.Line(paper.X, y, paper.X+paper.W, y, 1, s.Palette.Border)
	}
	// The margin, where the plot may go.
	if margin > 0 {
		mx, my := v.pt(geom.Vec{X: margin, Y: margin})
		mx2, my2 := v.pt(geom.Vec{X: page.W - margin, Y: page.H - margin})
		p.StrokeDashed(ui.Rect{X: mx, Y: my2, W: mx2 - mx, H: my - my2}, s.Palette.BorderStrong, 0, 1)
	}

	// The artwork, in faint ink.
	for _, layer := range art.Layers {
		for _, path := range layer.Paths {
			if pts := v.screen(path); len(pts) > 1 {
				p.StrokePolyline(pts, 1.2, s.Palette.TextMuted)
			}
		}
	}
	// What has been plotted, in the accent colour.
	for _, path := range plotted {
		if pts := v.screen(path); len(pts) > 1 {
			p.StrokePolyline(pts, 2, s.Palette.Accent)
		}
	}
	// The pen, and a ring when it is up.
	px, py := v.pt(pen)
	c := s.Palette.Accent
	if !down {
		c = s.Palette.Text
	}
	p.Fill(ui.Rect{X: px - 4, Y: py - 4, W: 8, H: 8}, c, 4)
	if !down {
		p.Border(ui.Rect{X: px - 7, Y: py - 7, W: 14, H: 14}, c, 1, 7)
	}
	// Say so in the corner when the pen is off the sheet.
	if px < paper.X-1 || py < paper.Y-1 || px > paper.X+paper.W+1 || py > paper.Y+paper.H+1 {
		a.paintNote(p, r, "pen off the page")
	}
}

// paintNote draws a small warning in the corner of a canvas.
func (a *App) paintNote(p *ui.Painter, r ui.Rect, msg string) {
	box := ui.Rect{X: r.X + 10, Y: r.Y + 10, W: 130, H: 22}
	p.Fill(box, s.Palette.Warning, 4)
	label := ui.Span{Text: msg, Style: s.Of(s.FontSize(11), s.TextColor(s.Palette.Background))}
	p.RichText(box.X+8, box.Y+4, 0, label)
}

// pageLabel names a page size for the text of the window.
func pageLabel(page geom.Size) string {
	return fmt.Sprintf("%.0f × %.0f mm", page.W, page.H)
}

// styleOf returns attributes shared by panels.
func styleOf(attrs ...style.Attr) style.Attr { return style.Of(attrs...) }
