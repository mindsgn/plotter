// Package raster converts photos into plottable line art (squiggle scanlines,
// hatching and stippling). It uses only the standard library image decoders.
package raster

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg" // register decoders
	_ "image/png"
	"math"

	"github.com/mindsgn/plotter/internal/geom"
)

// Mode selects the conversion style.
type Mode string

const (
	Squiggle Mode = "Squiggle"
	Hatch    Mode = "Hatch"
	Stipple  Mode = "Stipple"
)

// Modes lists the styles in UI order.
func Modes() []string { return []string{string(Squiggle), string(Hatch), string(Stipple)} }

// Options control the conversion.
type Options struct {
	Mode    Mode
	W, H    float64 // target size in mm
	Spacing float64 // distance between lines/dots in mm (default 1.5)
	Invert  bool
}

// Convert decodes PNG/JPEG data and turns it into strokes sized to fit W×H.
func Convert(data []byte, o Options) ([]geom.Polyline, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("image: %w", err)
	}
	return FromImage(img, o)
}

// FromImage converts an already decoded image.
func FromImage(img image.Image, o Options) ([]geom.Polyline, error) {
	if o.W <= 0 || o.H <= 0 {
		return nil, fmt.Errorf("target size must be positive")
	}
	if o.Spacing <= 0 {
		o.Spacing = 1.5
	}
	b := img.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 {
		return nil, fmt.Errorf("empty image")
	}
	// Fit inside W×H keeping aspect ratio, centred.
	k := math.Min(o.W/float64(b.Dx()), o.H/float64(b.Dy()))
	w, h := float64(b.Dx())*k, float64(b.Dy())*k
	ox, oy := (o.W-w)/2, (o.H-h)/2
	// darkness in [0,1] at mm coordinates (x right, y up).
	dark := func(x, y float64) float64 {
		px := b.Min.X + int(math.Min(float64(b.Dx()-1), math.Max(0, x/k)))
		py := b.Min.Y + int(math.Min(float64(b.Dy()-1), math.Max(0, (h-y)/k)))
		r, g, bl, a := img.At(px, py).RGBA()
		lum := (0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(bl)) / 65535
		lum = lum*float64(a)/65535 + (1 - float64(a)/65535) // transparent = white
		d := 1 - lum
		if o.Invert {
			d = 1 - d
		}
		return d
	}
	var out []geom.Polyline
	switch o.Mode {
	case Hatch:
		out = hatch(dark, w, h, o.Spacing)
	case Stipple:
		out = stipple(dark, w, h, o.Spacing)
	default:
		out = squiggle(dark, w, h, o.Spacing)
	}
	return geom.Transform(out, geom.Translate(ox, oy)), nil
}

// squiggle draws horizontal lines whose wave amplitude grows with darkness.
func squiggle(dark func(x, y float64) float64, w, h, sp float64) []geom.Polyline {
	var out []geom.Polyline
	step := sp / 6
	for y := sp / 2; y < h; y += sp {
		var line geom.Polyline
		phase := 0.0
		for x := 0.0; x <= w; x += step {
			d := dark(x, y)
			phase += 0.9 + 2.2*d
			line = append(line, geom.Point{X: x, Y: y + math.Sin(phase)*d*sp*0.48})
		}
		out = append(out, line)
	}
	return out
}

// hatch draws diagonal lines, adding a second and third direction where it is darker.
func hatch(dark func(x, y float64) float64, w, h, sp float64) []geom.Polyline {
	var out []geom.Polyline
	dirs := []struct{ dx, dy, thr float64 }{{1, 1, 0.15}, {1, -1, 0.45}, {1, 0, 0.7}}
	for _, d := range dirs {
		diag := w + h
		for off := -h; off < w+h; off += sp * 1.41 {
			var cur geom.Polyline
			for t := 0.0; t <= diag*1.5; t += sp / 3 {
				x, y := off+t*d.dx, t*d.dy
				if d.dy < 0 {
					y = h - t*(-d.dy)
				}
				if d.dy == 0 {
					x, y = t, off
				}
				if x < 0 || x > w || y < 0 || y > h || dark(x, y) < d.thr {
					if len(cur) > 1 {
						out = append(out, cur)
					}
					cur = nil
					continue
				}
				cur = append(cur, geom.Point{X: x, Y: y})
			}
			if len(cur) > 1 {
				out = append(out, cur)
			}
		}
	}
	return out
}

// stipple places tiny crosses on a jittered grid, denser where darker.
func stipple(dark func(x, y float64) float64, w, h, sp float64) []geom.Polyline {
	var out []geom.Polyline
	r := sp * 0.18
	i := 0
	for y := sp / 2; y < h; y += sp / 2 {
		for x := sp / 2; x < w; x += sp / 2 {
			i++
			// ordered dithering threshold from a 4x4 Bayer-like pattern
			th := float64((i*7+int(y/sp)*3)%16) / 16
			if dark(x, y) > th {
				out = append(out, geom.Polyline{{X: x - r, Y: y}, {X: x + r, Y: y}}, geom.Polyline{{X: x, Y: y - r}, {X: x, Y: y + r}})
			}
		}
	}
	return out
}
