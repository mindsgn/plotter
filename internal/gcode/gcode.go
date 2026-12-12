// Package gcode turns a drawing into GRBL G-code with servo pen commands, and
// reads G-code back into the straight moves the plotter and the simulator
// draw.
//
// The LY Drawbot has no Z axis: the pen is a servo on the spindle output. Pen
// down is M3 S1000 and pen up is M5, with a short dwell so the pen settles.
package gcode

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mindsgn/lyplotter/internal/geom"
)

// Options are the machine and pen settings a job is written with. Feeds are
// in millimetres a minute and dwells in seconds.
type Options struct {
	TravelFeed float64
	DrawFeed   float64
	PenDownCmd string
	PenUpCmd   string
	PenDwell   float64
	LiftDwell  float64
	Page       geom.Size
	Decimals   int
}

// Default returns options for the LY Drawbot: fast travel, a slower drawing
// feed, and the servo commands the kit uses.
func Default(page geom.Size) Options {
	return Options{
		TravelFeed: 3000,
		DrawFeed:   750,
		PenDownCmd: "M3 S1000",
		PenUpCmd:   "M5",
		PenDwell:   0.2,
		LiftDwell:  0.1,
		Page:       page,
		Decimals:   3,
	}
}

// Validate reports whether the options can make a job.
func (o Options) Validate() error {
	if o.DrawFeed <= 0 {
		return fmt.Errorf("gcode: draw feed must be more than 0")
	}
	if o.TravelFeed <= 0 {
		return fmt.Errorf("gcode: travel feed must be more than 0")
	}
	return nil
}

// Generate returns the G-code for d, one line per command. Each layer starts
// with a comment naming the pen, so a multi-pen drawing is clear in the file.
func Generate(d geom.Drawing, opt Options) ([]string, error) {
	if err := opt.Validate(); err != nil {
		return nil, err
	}
	if d.Empty() {
		return nil, fmt.Errorf("gcode: the drawing is empty")
	}
	if opt.Decimals <= 0 || opt.Decimals > 6 {
		opt.Decimals = 3
	}
	var lines []string
	add := func(s string) { lines = append(lines, s) }
	add("; LY plotter job")
	add(fmt.Sprintf("; page %.0f x %.0f mm", opt.Page.W, opt.Page.H))
	add("G21 ; millimetres")
	add("G90 ; absolute moves")
	add(opt.PenUpCmd + " ; pen up")
	add("G0 X0 Y0 F" + num(opt.TravelFeed, 0))
	for li, layer := range d.Layers {
		paths := layer.Paths
		if len(paths) == 0 {
			continue
		}
		if li > 0 {
			add(fmt.Sprintf("; change to pen %d (%s)", li+1, layer.Color))
		}
		add(fmt.Sprintf("; pen %d %s", li+1, layer.Name))
		for _, p := range paths {
			if len(p.Points) < 2 {
				continue
			}
			start := p.Points[0]
			add(fmt.Sprintf("G0 X%s Y%s", num(start.X, opt.Decimals), num(start.Y, opt.Decimals)))
			add(opt.PenDownCmd + " ; pen down")
			if opt.PenDwell > 0 {
				add("G4 P" + num(opt.PenDwell, 2))
			}
			for _, v := range p.Points[1:] {
				add(fmt.Sprintf("G1 X%s Y%s F%s",
					num(v.X, opt.Decimals), num(v.Y, opt.Decimals), num(opt.DrawFeed, 0)))
			}
			add(opt.PenUpCmd + " ; pen up")
			if opt.LiftDwell > 0 {
				add("G4 P" + num(opt.LiftDwell, 2))
			}
		}
	}
	add("G0 X0 Y0 ; back to the origin")
	add("; end")
	return lines, nil
}

// num formats v with decimals places, without a trailing zero run.
func num(v float64, decimals int) string {
	s := strconv.FormatFloat(v, 'f', decimals, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
	}
	if s == "-0" {
		s = "0"
	}
	return s
}

// Save writes lines to path, one per line.
func Save(path string, lines []string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	for _, l := range lines {
		if _, err := w.WriteString(l + "\n"); err != nil {
			f.Close()
			return err
		}
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Segment is one straight move of a job.
type Segment struct {
	From, To geom.Vec
	// Draw is true while the pen is down.
	Draw bool
	// Feed is the speed of the move in millimetres a minute.
	Feed float64
}

// Segments reads G-code lines back into the moves they make. It follows G0,
// G1, G92, M3 and M5, which is what this app writes; other commands are
// ignored, arc moves included.
func Segments(lines []string) []Segment {
	segs, _ := LineMoves(lines)
	return segs
}

// LineMoves reads G-code lines into the moves they make, and says which move
// each line starts. at[i] is the index of the move line i makes in segs, or -1
// when the line makes no move. The window uses it to follow a job line by
// line as it is streamed.
func LineMoves(lines []string) (segs []Segment, at []int) {
	var (
		pos  geom.Vec
		down bool
		feed float64
	)
	at = make([]int, len(lines))
	for i := range at {
		at[i] = -1
	}
	for i, raw := range lines {
		line := stripComment(raw)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		code := strings.ToUpper(fields[0])
		args := parseArgs(fields[1:])
		if f, ok := args["F"]; ok && f > 0 {
			feed = f
		}
		switch code {
		case "G0", "G1", "G00", "G01":
			next := pos
			if x, ok := args["X"]; ok {
				next.X = x
			}
			if y, ok := args["Y"]; ok {
				next.Y = y
			}
			if next != pos {
				at[i] = len(segs)
				segs = append(segs, Segment{From: pos, To: next, Draw: down, Feed: feed})
				pos = next
			}
		case "G92":
			if x, ok := args["X"]; ok {
				pos.X = x
			}
			if y, ok := args["Y"]; ok {
				pos.Y = y
			}
		case "M3", "M03":
			s, ok := args["S"]
			down = !ok || s > 0
		case "M5", "M05":
			down = false
		}
	}
	return segs, at
}

// stripComment removes a comment and the spaces around what is left.
func stripComment(s string) string {
	if i := strings.IndexByte(s, ';'); i >= 0 {
		s = s[:i]
	}
	if i := strings.IndexByte(s, '('); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// parseArgs reads the letter and number pairs of a G-code command.
func parseArgs(fields []string) map[string]float64 {
	out := make(map[string]float64, len(fields))
	for _, f := range fields {
		if len(f) < 2 {
			continue
		}
		v, err := strconv.ParseFloat(f[1:], 64)
		if err != nil {
			continue
		}
		out[strings.ToUpper(f[:1])] = v
	}
	return out
}

// Estimate returns how long the job takes at its feeds: the drawn moves at
// the drawing feed and the rest at travel.
func Estimate(segs []Segment) time.Duration {
	var secs float64
	for _, s := range segs {
		feed := s.Feed
		if feed <= 0 {
			feed = 1000
		}
		secs += s.From.Dist(s.To) / feed * 60
	}
	return time.Duration(secs * float64(time.Second))
}

// DrawLength returns how much of the job puts ink on the page.
func DrawLength(segs []Segment) float64 {
	var n float64
	for _, s := range segs {
		if s.Draw {
			n += s.From.Dist(s.To)
		}
	}
	return n
}

// Summary describes a job for the interface: the number of strokes, the drawn
// length and the time it takes.
type Summary struct {
	Strokes int
	DrawMM  float64
	AirMM   float64
	Time    time.Duration
}

// Summarize measures the segments of a job. A stroke starts when the pen goes
// down.
func Summarize(segs []Segment) Summary {
	var s Summary
	var wasDown bool
	for _, seg := range segs {
		if seg.Draw {
			s.DrawMM += seg.From.Dist(seg.To)
			if !wasDown {
				s.Strokes++
			}
		} else {
			s.AirMM += seg.From.Dist(seg.To)
		}
		wasDown = seg.Draw
	}
	s.Time = Estimate(segs)
	return s
}

// Duration is a readable length of time, as "3 min 20 s".
func Duration(d time.Duration) string {
	if d < time.Second {
		return "<1 s"
	}
	d = d.Round(time.Second)
	h := d / time.Hour
	m := (d % time.Hour) / time.Minute
	s := (d % time.Minute) / time.Second
	switch {
	case h > 0:
		return fmt.Sprintf("%d h %d min", h, m)
	case m > 0:
		return fmt.Sprintf("%d min %d s", m, s)
	}
	return fmt.Sprintf("%d s", s)
}

// Round returns v rounded to the nearest millimetre, for display.
func Round(v float64) float64 { return math.Round(v*10) / 10 }
