// Package sim replays a parsed program in simulated time so the UI can show
// the pen moving without a machine attached.
package sim

import (
	"sort"
	"time"

	"github.com/mindsgn/plotter/internal/gcode"
	"github.com/mindsgn/plotter/internal/geom"
)

// Sim is a play/pause/seek clock over a program's segments.
type Sim struct {
	segs    []gcode.Segment
	cum     []float64 // cumulative end time of each segment, seconds
	t       float64
	speed   float64
	playing bool
}

// New prepares a simulation. Speed 1 is real time.
func New(segs []gcode.Segment) *Sim {
	s := &Sim{segs: segs, speed: 1, cum: make([]float64, len(segs))}
	var t float64
	for i, g := range segs {
		t += g.Seconds()
		s.cum[i] = t
	}
	return s
}

// Total simulated duration in seconds.
func (s *Sim) Total() float64 {
	if len(s.cum) == 0 {
		return 0
	}
	return s.cum[len(s.cum)-1]
}

// Time is the current position on the timeline in seconds.
func (s *Sim) Time() float64 { return s.t }

// Progress is Time/Total in [0,1].
func (s *Sim) Progress() float64 {
	if s.Total() == 0 {
		return 0
	}
	return s.t / s.Total()
}

// Done reports whether the end was reached.
func (s *Sim) Done() bool { return s.t >= s.Total() }

// Playing reports whether Advance moves time.
func (s *Sim) Playing() bool { return s.playing }

// Play starts, or restarts from the beginning when the end was reached.
func (s *Sim) Play() {
	if s.Done() {
		s.t = 0
	}
	s.playing = true
}

// Pause freezes the clock.
func (s *Sim) Pause() { s.playing = false }

// Reset rewinds and pauses.
func (s *Sim) Reset() { s.t, s.playing = 0, false }

// SetSpeed sets the playback multiplier (clamped to 0.1…1000).
func (s *Sim) SetSpeed(x float64) {
	if x < 0.1 {
		x = 0.1
	}
	if x > 1000 {
		x = 1000
	}
	s.speed = x
}

// Speed returns the playback multiplier.
func (s *Sim) Speed() float64 { return s.speed }

// Seek moves to a fraction of the timeline.
func (s *Sim) Seek(frac float64) {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	s.t = frac * s.Total()
}

// Advance moves the clock by dt (scaled by speed) while playing.
func (s *Sim) Advance(dt time.Duration) {
	if !s.playing {
		return
	}
	s.t += dt.Seconds() * s.speed
	if s.t >= s.Total() {
		s.t = s.Total()
		s.playing = false
	}
}

// View is the machine state at the current time.
type View struct {
	Pos     geom.Point
	PenDown bool
	Done    int        // segments fully executed
	Head    geom.Point // end of the partial segment drawn so far (== Pos)
	From    geom.Point // start of the current partial segment
	Current int        // index of the segment in progress, -1 if none
}

// View reports where the pen is.
func (s *Sim) View() View {
	if len(s.segs) == 0 {
		return View{Current: -1}
	}
	i := sort.Search(len(s.cum), func(k int) bool { return s.cum[k] > s.t })
	if i >= len(s.segs) {
		last := s.segs[len(s.segs)-1]
		return View{Pos: last.B, Head: last.B, From: last.B, Done: len(s.segs), Current: -1}
	}
	g := s.segs[i]
	start := 0.0
	if i > 0 {
		start = s.cum[i-1]
	}
	frac := 0.0
	if d := s.cum[i] - start; d > 0 {
		frac = (s.t - start) / d
	}
	pos := geom.Point{X: g.A.X + (g.B.X-g.A.X)*frac, Y: g.A.Y + (g.B.Y-g.A.Y)*frac}
	return View{Pos: pos, Head: pos, From: g.A, PenDown: g.Draw, Done: i, Current: i}
}
