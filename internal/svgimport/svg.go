// Package svgimport reads SVG artwork into plotter layers measured in millimetres.
//
// Supported: path, rect, circle, ellipse, line, polyline, polygon, nested
// groups with transforms, viewBox and mm/cm/in/pt/px units. Strokes are grouped
// into one layer per stroke colour (or per Inkscape layer). Bitmaps and text are
// ignored: convert text to paths first.
package svgimport

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/mindsgn/plotter/internal/geom"
)

// Result is the imported artwork.
type Result struct {
	Layers   []geom.Layer
	Warnings []string
}

type state struct {
	m      geom.Matrix
	stroke string
	layer  string
	hidden bool
}

// Parse reads SVG data. Output is y-up, with the artwork's top-left corner at
// (0, height) so that it keeps its on-screen orientation.
func Parse(r io.Reader) (*Result, error) {
	dec := xml.NewDecoder(r)
	dec.Strict = false
	res := &Result{}
	layers := map[string]*geom.Layer{}
	var order []string
	add := func(key, name, color string, ps []geom.Polyline) {
		if len(ps) == 0 {
			return
		}
		l, ok := layers[key]
		if !ok {
			l = &geom.Layer{Name: name, Color: color, Visible: true}
			layers[key] = l
			order = append(order, key)
		}
		l.Paths = append(l.Paths, ps...)
	}

	stack := []state{{m: geom.Identity, stroke: "#000000"}}
	rootSeen := false
	var height float64
	skipDepth := 0
	warned := map[string]bool{}
	warn := func(s string) {
		if !warned[s] {
			warned[s] = true
			res.Warnings = append(res.Warnings, s)
		}
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("svg: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			name := t.Name.Local
			attrs := map[string]string{}
			for _, a := range t.Attr {
				attrs[a.Name.Local] = a.Value
			}
			if name == "defs" || name == "clipPath" || name == "mask" || name == "symbol" || name == "metadata" || name == "style" || name == "title" || name == "desc" {
				skipDepth = 1
				continue
			}
			parent := stack[len(stack)-1]
			st := parent
			if tr, ok := attrs["transform"]; ok {
				m, err := parseTransform(tr)
				if err != nil {
					warn("bad transform: " + err.Error())
				}
				st.m = parent.m.Mul(m)
			}
			applyStyle(&st, attrs)
			if attrs["groupmode"] == "layer" {
				st.layer = attrs["label"]
			}
			if name == "svg" && !rootSeen {
				rootSeen = true
				m, h := rootTransform(attrs)
				st.m = parent.m.Mul(m)
				height = h
			}
			stack = append(stack, st)
			if st.hidden {
				continue
			}
			var ps []geom.Polyline
			switch name {
			case "path":
				p, err := ParsePathData(attrs["d"], 0.05)
				if err != nil {
					warn("path skipped: " + err.Error())
				}
				ps = p
			case "rect":
				ps = rectPaths(attrs)
			case "circle":
				r := num(attrs["r"])
				ps = ellipsePaths(num(attrs["cx"]), num(attrs["cy"]), r, r)
			case "ellipse":
				ps = ellipsePaths(num(attrs["cx"]), num(attrs["cy"]), num(attrs["rx"]), num(attrs["ry"]))
			case "line":
				ps = []geom.Polyline{{{X: num(attrs["x1"]), Y: num(attrs["y1"])}, {X: num(attrs["x2"]), Y: num(attrs["y2"])}}}
			case "polyline", "polygon":
				pl := pointsAttr(attrs["points"])
				if name == "polygon" && len(pl) > 0 {
					pl = append(pl, pl[0])
				}
				if len(pl) > 1 {
					ps = []geom.Polyline{pl}
				}
			case "text", "image", "use":
				warn("<" + name + "> ignored (convert text to paths; bitmaps are not plotted)")
			}
			if len(ps) > 0 {
				ps = geom.Transform(ps, st.m)
				key, nm := st.stroke, st.stroke
				if st.layer != "" {
					key, nm = "L:"+st.layer, st.layer
				}
				add(key, nm, st.stroke, ps)
			}
		case xml.EndElement:
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	for i, k := range order {
		l := layers[k]
		l.Pen = i + 1
		l.Paths = geom.Transform(l.Paths, geom.Matrix{1, 0, 0, -1, 0, height})
		res.Layers = append(res.Layers, *l)
	}
	if len(res.Layers) == 0 {
		return res, fmt.Errorf("svg: no drawable paths found")
	}
	return res, nil
}

// rootTransform maps user units to millimetres and returns the artwork height in mm.
func rootTransform(a map[string]string) (geom.Matrix, float64) {
	w, wok := lengthMM(a["width"])
	h, hok := lengthMM(a["height"])
	vb := strings.Fields(strings.ReplaceAll(a["viewBox"], ",", " "))
	if len(vb) == 4 {
		x, y, vw, vh := num(vb[0]), num(vb[1]), num(vb[2]), num(vb[3])
		if vw > 0 && vh > 0 {
			if !wok {
				w = vw * 25.4 / 96
			}
			if !hok {
				h = vh * 25.4 / 96
			}
			return geom.Scale(w/vw, h/vh).Mul(geom.Translate(-x, -y)), h
		}
	}
	if !wok {
		w = 210
	}
	if !hok {
		h = 297
	}
	k := 25.4 / 96
	return geom.Scale(k, k), h
}

var unitRe = regexp.MustCompile(`^\s*([-+0-9.eE]+)\s*(mm|cm|in|pt|pc|px|)\s*$`)

func lengthMM(s string) (float64, bool) {
	m := unitRe.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	switch m[2] {
	case "mm":
	case "cm":
		v *= 10
	case "in":
		v *= 25.4
	case "pt":
		v *= 25.4 / 72
	case "pc":
		v *= 25.4 / 6
	default:
		v *= 25.4 / 96
	}
	return v, true
}

func num(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "px")), 64)
	return v
}

func applyStyle(st *state, a map[string]string) {
	props := map[string]string{}
	for _, kv := range strings.Split(a["style"], ";") {
		if i := strings.Index(kv, ":"); i > 0 {
			props[strings.TrimSpace(kv[:i])] = strings.TrimSpace(kv[i+1:])
		}
	}
	get := func(k string) string {
		if v, ok := props[k]; ok {
			return v
		}
		return a[k]
	}
	if get("display") == "none" || get("visibility") == "hidden" {
		st.hidden = true
	}
	if s := get("stroke"); s != "" && s != "none" && s != "inherit" {
		st.stroke = strings.ToLower(s)
	}
}

func rectPaths(a map[string]string) []geom.Polyline {
	x, y, w, h := num(a["x"]), num(a["y"]), num(a["width"]), num(a["height"])
	if w <= 0 || h <= 0 {
		return nil
	}
	return []geom.Polyline{{{X: x, Y: y}, {X: x + w, Y: y}, {X: x + w, Y: y + h}, {X: x, Y: y + h}, {X: x, Y: y}}}
}

func ellipsePaths(cx, cy, rx, ry float64) []geom.Polyline {
	if rx <= 0 || ry <= 0 {
		return nil
	}
	n := 96
	p := make(geom.Polyline, 0, n+1)
	for i := 0; i <= n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		p = append(p, geom.Point{X: cx + rx*math.Cos(a), Y: cy + ry*math.Sin(a)})
	}
	return []geom.Polyline{p}
}

func pointsAttr(s string) geom.Polyline {
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ',' || r == '\n' || r == '\t' })
	var p geom.Polyline
	for i := 0; i+1 < len(f); i += 2 {
		p = append(p, geom.Point{X: num(f[i]), Y: num(f[i+1])})
	}
	return p
}

var trRe = regexp.MustCompile(`(matrix|translate|scale|rotate|skewX|skewY)\s*\(([^)]*)\)`)

func parseTransform(s string) (geom.Matrix, error) {
	m := geom.Identity
	for _, g := range trRe.FindAllStringSubmatch(s, -1) {
		f := strings.FieldsFunc(g[2], func(r rune) bool { return r == ' ' || r == ',' })
		v := make([]float64, len(f))
		for i := range f {
			v[i] = num(f[i])
		}
		get := func(i int, d float64) float64 {
			if i < len(v) {
				return v[i]
			}
			return d
		}
		var t geom.Matrix
		switch g[1] {
		case "matrix":
			if len(v) != 6 {
				return m, fmt.Errorf("matrix needs 6 values")
			}
			t = geom.Matrix{v[0], v[1], v[2], v[3], v[4], v[5]}
		case "translate":
			t = geom.Translate(get(0, 0), get(1, 0))
		case "scale":
			t = geom.Scale(get(0, 1), get(1, get(0, 1)))
		case "rotate":
			t = geom.Rotate(get(0, 0))
			if len(v) == 3 {
				t = geom.Translate(v[1], v[2]).Mul(t).Mul(geom.Translate(-v[1], -v[2]))
			}
		case "skewX":
			t = geom.Matrix{1, 0, math.Tan(get(0, 0) * math.Pi / 180), 1, 0, 0}
		case "skewY":
			t = geom.Matrix{1, math.Tan(get(0, 0) * math.Pi / 180), 0, 1, 0, 0}
		}
		m = m.Mul(t)
	}
	return m, nil
}
