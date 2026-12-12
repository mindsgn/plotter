// Package sim plays a job without a plotter, so the drawing can be watched on
// screen before the paper goes in.
package sim

import (
	"time"

	"github.com/mindsgn/lyplotter/internal/gcode"
	"github.com/mindsgn/lyplotter/internal/geom"
)

// Simulator moves a pen through a job at the job's own feeds. It holds no
// timers: the interface calls Step with the time that passed.
type Simulator struct {
	segs []gcode.Segment
	// total is how long the whole job takes at speed 1.
	total time.Duration

	at   int
	done float64
	pos  geom.Vec
	// speed multiplies the job's own feed.
	speed    float64
	playing  bool
	elapsed  time.Duration
	finished bool
}

// New returns a simulator ready at the start of the job.
func New(segs []gcode.Segment) *Simulator {
	s := &Simulator{segs: segs, speed: 1, total: gcode.Estimate(segs)}
	if len(segs) > 0 {
		s.pos = segs[0].From
	}
	return s
}

// Segments returns the job the simulator plays.
func (s *Simulator) Segments() []gcode.Segment { return s.segs }

// Total returns how long the job takes at speed 1.
func (s *Simulator) Total() time.Duration { return s.total }

// Position returns where the pen is, in page millimetres.
func (s *Simulator) Position() geom.Vec { return s.pos }

// PenDown reports whether the simulated pen touches the page.
func (s *Simulator) PenDown() bool {
	if s.at >= len(s.segs) {
		return false
	}
	return s.segs[s.at].Draw
}

// Playing reports whether the clock runs.
func (s *Simulator) Playing() bool { return s.playing }

// Finished reports whether the whole job has played.
func (s *Simulator) Finished() bool { return s.finished || len(s.segs) == 0 }

// Play starts or resumes the job.
func (s *Simulator) Play() {
	if s.Finished() {
		s.Restart()
	}
	s.playing = true
}

// Pause stops the clock; Play picks it up where it stopped.
func (s *Simulator) Pause() { s.playing = false }

// Toggle plays a paused job and pauses a playing one.
func (s *Simulator) Toggle() {
	if s.playing {
		s.Pause()
	} else {
		s.Play()
	}
}

// Restart puts the pen back at the start and pauses.
func (s *Simulator) Restart() {
	s.at, s.done, s.elapsed, s.finished = 0, 0, 0, false
	s.pos = geom.Vec{}
	if len(s.segs) > 0 {
		s.pos = s.segs[0].From
	}
	s.playing = false
}

// SetSpeed sets the multiplier of the job's feeds; 0.1 is ten times slower.
func (s *Simulator) SetSpeed(v float64) {
	if v > 0 {
		s.speed = v
	}
}

// Speed returns the multiplier.
func (s *Simulator) Speed() float64 { return s.speed }

// Elapsed returns how much of the job has played, at speed 1.
func (s *Simulator) Elapsed() time.Duration { return s.elapsed }

// Progress returns how much of the job's time has passed, from 0 to 1.
func (s *Simulator) Progress() float64 {
	if s.finished {
		return 1
	}
	if s.total <= 0 {
		if s.at >= len(s.segs) {
			return 1
		}
		return float64(s.at) / float64(len(s.segs))
	}
	p := float64(s.elapsed) / float64(s.total)
	return min(max(p, 0), 1)
}

// Step moves the pen by the time that passed, while the job plays. It returns
// whether anything moved.
func (s *Simulator) Step(dt time.Duration) bool {
	if !s.playing || dt <= 0 || s.Finished() {
		return false
	}
	before := s.pos
	left := dt.Seconds() * s.speed
	for left > 0 && s.at < len(s.segs) {
		seg := s.segs[s.at]
		feed := seg.Feed
		if feed <= 0 {
			feed = 1000
		}
		per := feed / 60 // millimetres a second
		length := seg.From.Dist(seg.To)
		rest := length - s.done
		if per*left >= rest {
			left -= rest / per
			s.at++
			s.done = 0
			s.pos = seg.To
			if s.at >= len(s.segs) {
				s.finished = true
				s.playing = false
				break
			}
			continue
		}
		s.done += per * left
		left = 0
		if length > 0 {
			f := s.done / length
			s.pos = geom.Vec{
				X: seg.From.X + (seg.To.X-seg.From.X)*f,
				Y: seg.From.Y + (seg.To.Y-seg.From.Y)*f,
			}
		}
	}
	s.elapsed += dt
	return s.pos != before
}

// Drawn returns the strokes of the job that have played, for the view: each
// stretch of pen-down moves becomes one path, and the stroke under the pen
// ends where the pen is.
func (s *Simulator) Drawn() []geom.Path {
	var (
		out []geom.Path
		cur geom.Path
		on  bool
	)
	flush := func() {
		if on && len(cur.Points) > 1 {
			out = append(out, cur)
		}
		cur, on = geom.Path{}, false
	}
	for i := 0; i < min(s.at, len(s.segs)); i++ {
		seg := s.segs[i]
		if !seg.Draw {
			flush()
			continue
		}
		if !on {
			cur = geom.Path{Points: []geom.Vec{seg.From}}
			on = true
		}
		cur.Points = append(cur.Points, seg.To)
	}
	if s.at < len(s.segs) && s.segs[s.at].Draw && s.done > 0 {
		seg := s.segs[s.at]
		if !on {
			cur = geom.Path{Points: []geom.Vec{seg.From}}
			on = true
		}
		cur.Points = append(cur.Points, s.pos)
	}
	flush()
	return out
}

// Seek moves the pen to a fraction of the job's time, as dragging the progress
// bar does, and keeps playing or paused as it was.
func (s *Simulator) Seek(f float64) {
	f = min(max(f, 0), 1)
	s.Restart()
	if f <= 0 {
		return
	}
	want := time.Duration(float64(s.total) * f)
	s.playing = true
	s.Step(want)
	s.elapsed = want
	if f >= 1 {
		s.finished = true
		s.playing = false
	}
}
