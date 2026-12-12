// Package gcode generates GRBL pen-plotter G-code from strokes and parses G-code
// back into segments for the viewer, the simulator and time estimates.
package gcode

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/mindsgn/plotter/internal/geom"
)

// Config describes how the pen is driven. Defaults match the LY Drawbot
// (Arduino Uno + CNC shield V3, GRBL, servo pen on the spindle PWM output).
type Config struct {
	PenUp         string  // e.g. "M5"
	PenDown       string  // e.g. "M3 S1000"
	TravelFeed    float64 // mm/min with the pen up
	DrawFeed      float64 // mm/min with the pen down
	DwellUp       float64 // seconds to wait after lifting
	DwellDown     float64 // seconds to wait after lowering
	Header        []string
	Footer        []string
	Decimals      int
	PausePerLayer bool // M0 between layers so the pen can be swapped
}

// Default returns the LY Drawbot configuration.
func Default() Config {
	return Config{
		PenUp: "M5", PenDown: "M3 S1000",
		TravelFeed: 3000, DrawFeed: 1000,
		DwellUp: 0.1, DwellDown: 0.2,
		Header:   []string{"G21", "G90", "M5"},
		Footer:   []string{"M5", "G1 X0 Y0 F3000"},
		Decimals: 3, PausePerLayer: true,
	}
}

// Generate writes G-code for the visible layers, in order.
func Generate(layers []geom.Layer, c Config) []string {
	if c.Decimals <= 0 {
		c.Decimals = 3
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', c.Decimals, 64) }
	out := append([]string(nil), c.Header...)
	penDown := false
	feed := 0.0
	move := func(p geom.Point, fd float64) {
		s := "G1 X" + f(p.X) + " Y" + f(p.Y)
		if fd != feed {
			s += " F" + f(fd)
			feed = fd
		}
		out = append(out, s)
	}
	lift := func() {
		if penDown {
			out = append(out, c.PenUp)
			if c.DwellUp > 0 {
				out = append(out, "G4 P"+f(c.DwellUp))
			}
			penDown = false
		}
	}
	first := true
	for _, l := range layers {
		if !l.Visible || len(l.Paths) == 0 {
			continue
		}
		if !first && c.PausePerLayer {
			lift()
			out = append(out, "G1 X0 Y0 F"+f(c.TravelFeed), fmt.Sprintf("(change pen: %s)", sanitize(l.Name)), "M0")
			feed = c.TravelFeed
		}
		first = false
		out = append(out, fmt.Sprintf("(layer %s pen %d)", sanitize(l.Name), l.Pen))
		for _, p := range l.Paths {
			if len(p) < 2 {
				continue
			}
			lift()
			move(p[0], c.TravelFeed)
			out = append(out, c.PenDown)
			if c.DwellDown > 0 {
				out = append(out, "G4 P"+f(c.DwellDown))
			}
			penDown = true
			for _, pt := range p[1:] {
				move(pt, c.DrawFeed)
			}
		}
	}
	lift()
	out = append(out, c.Footer...)
	return out
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '(' || r == ')' || r == ';' || r < 32 {
			return '_'
		}
		return r
	}, s)
}

// Clean removes comments, blank lines and surrounding space, producing the
// exact lines that are streamed to the controller. Line numbers used by
// segments, progress and resume refer to this slice.
func Clean(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if i := strings.IndexByte(l, ';'); i >= 0 {
			l = l[:i]
		}
		for {
			a := strings.IndexByte(l, '(')
			if a < 0 {
				break
			}
			b := strings.IndexByte(l[a:], ')')
			if b < 0 {
				l = l[:a]
				break
			}
			l = l[:a] + l[a+b+1:]
		}
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Split breaks text into lines (any line ending).
func Split(text string) []string {
	return strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
}
