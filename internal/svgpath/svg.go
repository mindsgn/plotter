// Package svgpath reads the strokes out of an SVG file, for a pen plotter.
//
// It understands <path>, <line>, <rect>, <circle>, <ellipse>, <polyline>,
// <polygon> and the <g> groups and transform attributes around them. Curves
// are flattened to short straight segments, because the plotter draws
// straight moves. Text and bitmaps are not strokes: convert text to paths in
// the editor that made the file.
package svgpath

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/mindsgn/lyplotter/internal/geom"
)

// ErrNoStrokes is returned when the file holds no drawable element.
var ErrNoStrokes = errors.New("svg: no drawable strokes")

// ParseFile reads the SVG at path.
func ParseFile(path string) (geom.Drawing, error) {
	f, err := os.Open(path)
	if err != nil {
		return geom.Drawing{}, err
	}
	defer f.Close()
	return Parse(f)
}

// Parse reads an SVG and returns its strokes as layers, one layer per stroke
// colour, in the order the colours appear in the file. The result is in
// page coordinates with Y up, at the file's own scale.
func Parse(r io.Reader) (geom.Drawing, error) {
	var root node
	if err := xml.NewDecoder(r).Decode(&root); err != nil {
		return geom.Drawing{}, fmt.Errorf("svg: %w", err)
	}
	if root.Name != "svg" {
		return geom.Drawing{}, errors.New("svg: not an SVG document")
	}
	w := &walker{order: map[string]int{}}
	if err := w.walk(&root, geom.Identity(), "", penUnset); err != nil {
		return geom.Drawing{}, err
	}
	if len(w.paths) == 0 {
		return geom.Drawing{}, ErrNoStrokes
	}
	// Flip Y: SVG counts down from the top, the plotter counts up from the
	// bottom of the page.
	all := make([]geom.Path, 0, len(w.paths))
	for _, stroke := range w.paths {
		all = append(all, stroke.paths...)
	}
	box, _ := geom.Bounds(all)
	flipped := make([]stroke, len(w.paths))
	for i, s := range w.paths {
		paths := make([]geom.Path, len(s.paths))
		for j, p := range s.paths {
			paths[j] = p.Transform(func(v geom.Vec) geom.Vec {
				return geom.Vec{X: v.X - box.X, Y: box.Y + box.H - v.Y}
			})
		}
		flipped[i] = stroke{color: s.color, paths: paths}
	}
	d := geom.Drawing{}
	for i, s := range flipped {
		name := fmt.Sprintf("Pen %d", i+1)
		d.Layers = append(d.Layers, geom.Layer{Name: name, Color: s.color, Paths: s.paths})
	}
	return d, nil
}

type stroke struct {
	color string
	paths []geom.Path
}

// node is one element of the document, with its attributes and children.
type node struct {
	Name  string
	Attrs map[string]string
	Kids  []*node
}

// UnmarshalXML fills n from the decoder, so that any element is kept.
func (n *node) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	n.Name = start.Name.Local
	n.Attrs = make(map[string]string, len(start.Attr))
	for _, a := range start.Attr {
		n.Attrs[a.Name.Local] = a.Value
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			kid := &node{}
			if err := kid.UnmarshalXML(d, t); err != nil {
				return err
			}
			n.Kids = append(n.Kids, kid)
		case xml.EndElement:
			return nil
		}
	}
}

type walker struct {
	paths []stroke
	order map[string]int
}

// layer returns the stroke list of the colour, making it on first use.
func (w *walker) layer(color string) *stroke {
	if i, ok := w.order[color]; ok {
		return &w.paths[i]
	}
	w.order[color] = len(w.paths)
	w.paths = append(w.paths, stroke{color: color})
	return &w.paths[len(w.paths)-1]
}

// penState says what an element and the groups around it say about the pen.
type penState int

const (
	// penUnset means nothing said yet: SVG's default is black.
	penUnset penState = iota
	// penSet means a stroke or fill colour is set, in its own layer.
	penSet
	// penNone means the element is invisible and draws nothing.
	penNone
)

// walk reads one element and its children through the transform m and the
// inherited pen colour color.
func (w *walker) walk(n *node, m geom.Matrix, color string, st penState) error {
	if local, ok := n.Attrs["transform"]; ok {
		t, err := ParseTransform(local)
		if err != nil {
			return err
		}
		m = m.Mul(t)
	}
	if n.Name == "defs" || n.Name == "title" || n.Name == "desc" || n.Name == "metadata" {
		return nil
	}
	color, st = penColor(n.Attrs, color, st)
	if n.Name == "svg" {
		// The viewBox's origin is the canvas's top left; shift it to 0.
		var vx, vy float64
		if vb, ok := n.Attrs["viewBox"]; ok {
			f := splitNumbers(vb)
			if len(f) == 4 {
				vx, vy = f[0], f[1]
			}
		}
		if vx != 0 || vy != 0 {
			m = m.Mul(geom.TranslateM(-vx, -vy))
		}
	}
	if paths, ok, err := elementPaths(n); err != nil {
		return err
	} else if ok && st != penNone {
		if st == penUnset {
			// A shape with no colour is filled black, as SVG draws it.
			color, st = "#000000", penSet
		}
		l := w.layer(color)
		for _, p := range paths {
			l.paths = append(l.paths, p.Transform(m.Apply))
		}
	}
	for _, kid := range n.Kids {
		if err := w.walk(kid, m, color, st); err != nil {
			return err
		}
	}
	return nil
}

// penColor returns the colour the element is drawn with and what that says
// about the pen. A stroke wins over a fill, "none" hides the element, and a
// gradient or pattern reference keeps what the group set.
func penColor(attrs map[string]string, color string, st penState) (string, penState) {
	if v, ok := attrs["stroke"]; ok {
		v = strings.TrimSpace(v)
		switch strings.ToLower(v) {
		case "none", "transparent":
			return color, penNone
		case "":
		default:
			if !strings.HasPrefix(v, "url(") {
				return v, penSet
			}
		}
	}
	if v, ok := attrs["fill"]; ok {
		v = strings.TrimSpace(v)
		l := strings.ToLower(v)
		switch {
		case l == "none", l == "transparent", l == "", strings.HasPrefix(l, "url("):
		case st == penNone:
			return color, penNone
		default:
			return v, penSet
		}
	}
	return color, st
}

// elementPaths returns the strokes an element draws, if it draws any.
func elementPaths(n *node) ([]geom.Path, bool, error) {
	switch n.Name {
	case "path":
		d := n.Attrs["d"]
		if strings.TrimSpace(d) == "" {
			return nil, false, nil
		}
		paths, err := ParsePathData(d)
		return paths, err == nil, err
	case "line":
		f := attrNumbers(n.Attrs, "x1", "y1", "x2", "y2")
		return []geom.Path{{Points: []geom.Vec{{X: f[0], Y: f[1]}, {X: f[2], Y: f[3]}}}}, true, nil
	case "rect":
		f := attrNumbers(n.Attrs, "x", "y", "width", "height")
		if f[2] <= 0 || f[3] <= 0 {
			return nil, false, nil
		}
		return []geom.Path{{Points: []geom.Vec{
			{X: f[0], Y: f[1]}, {X: f[0] + f[2], Y: f[1]},
			{X: f[0] + f[2], Y: f[1] + f[3]}, {X: f[0], Y: f[1] + f[3]},
			{X: f[0], Y: f[1]},
		}}}, true, nil
	case "circle":
		cx, cy := attrFloat(n.Attrs, "cx"), attrFloat(n.Attrs, "cy")
		r := attrFloat(n.Attrs, "r")
		return []geom.Path{ellipse(cx, cy, r, r)}, true, nil
	case "ellipse":
		cx, cy := attrFloat(n.Attrs, "cx"), attrFloat(n.Attrs, "cy")
		return []geom.Path{ellipse(cx, cy, attrFloat(n.Attrs, "rx"), attrFloat(n.Attrs, "ry"))}, true, nil
	case "polyline":
		pts := polyPoints(n.Attrs["points"])
		if len(pts) < 2 {
			return nil, false, nil
		}
		return []geom.Path{{Points: pts}}, true, nil
	case "polygon":
		pts := polyPoints(n.Attrs["points"])
		if len(pts) < 3 {
			return nil, false, nil
		}
		return []geom.Path{{Points: append(pts, pts[0])}}, true, nil
	}
	return nil, false, nil
}

// ellipse returns a closed circle of n points.
func ellipse(cx, cy, rx, ry float64) geom.Path {
	const n = 96
	out := make([]geom.Vec, 0, n+1)
	for i := 0; i <= n; i++ {
		a := 2 * 3.141592653589793 * float64(i) / n
		out = append(out, geom.Vec{X: cx + rx*cos(a), Y: cy + ry*sin(a)})
	}
	return geom.Path{Points: out}
}

func polyPoints(s string) []geom.Vec {
	f := splitNumbers(s)
	if len(f) < 4 {
		return nil
	}
	out := make([]geom.Vec, 0, len(f)/2)
	for i := 0; i+1 < len(f); i += 2 {
		out = append(out, geom.Vec{X: f[i], Y: f[i+1]})
	}
	return out
}

func attrFloat(attrs map[string]string, name string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(attrs[name]), 64)
	if err != nil {
		return 0
	}
	return v
}

func attrNumbers(attrs map[string]string, names ...string) []float64 {
	out := make([]float64, len(names))
	for i, n := range names {
		out[i] = attrFloat(attrs, n)
	}
	return out
}
