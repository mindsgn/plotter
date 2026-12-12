package sim

import (
	"math"
	"testing"
	"time"

	"github.com/mindsgn/lyplotter/internal/gcode"
	"github.com/mindsgn/lyplotter/internal/geom"
)

// job is a square drawn at 600 mm a minute: 40 mm of ink, 20 mm of air.
func job() []gcode.Segment {
	return []gcode.Segment{
		{From: geom.Vec{}, To: geom.Vec{X: 10}, Draw: false, Feed: 600},
		{From: geom.Vec{X: 10}, To: geom.Vec{X: 20, Y: 0}, Draw: true, Feed: 600},
		{From: geom.Vec{X: 20}, To: geom.Vec{X: 20, Y: 10}, Draw: true, Feed: 600},
	}
}

func TestStepMovesThroughTheJob(t *testing.T) {
	s := New(job())
	if s.Finished() {
		t.Fatal("new simulator is finished")
	}
	s.Play()
	// 600 mm a minute is 10 mm a second: one second for the 10 mm air move,
	// one for the 10 mm stroke, one for the last 10 mm.
	s.Step(time.Second)
	if got := s.Position(); got != (geom.Vec{X: 10}) {
		t.Errorf("position %v after 1 s of air, want (10,0)", got)
	}
	s.Step(time.Second)
	got := s.Position()
	if math.Abs(got.X-20) > 1e-9 || math.Abs(got.Y) > 1e-9 {
		t.Errorf("position %v after 2 s, want (20,0)", got)
	}
	if !s.PenDown() {
		t.Error("pen should be down at the second move")
	}
	s.Step(time.Second)
	if !s.Finished() || s.Progress() != 1 {
		t.Errorf("finished %v progress %v", s.Finished(), s.Progress())
	}
	if s.Playing() {
		t.Error("a finished job keeps playing")
	}
}

func TestPauseStopsTheClock(t *testing.T) {
	s := New(job())
	s.Play()
	s.Step(500 * time.Millisecond)
	at := s.Position()
	s.Pause()
	if s.Step(time.Second) {
		t.Error("paused simulator moved")
	}
	if s.Position() != at {
		t.Errorf("position moved to %v, want %v", s.Position(), at)
	}
	s.Toggle()
	if !s.Playing() {
		t.Error("toggle did not resume")
	}
	if !s.Step(100 * time.Millisecond) {
		t.Error("resumed simulator did not move")
	}
}

func TestSpeedChangesThePace(t *testing.T) {
	fast := New(job())
	fast.Play()
	fast.SetSpeed(5)
	fast.Step(time.Second)
	if p := fast.Position(); p.X < 20 {
		t.Errorf("fast run at %v, want it past the first corner", p)
	}
	if !fast.Finished() {
		t.Error("five times as fast should finish the 3 s job in one")
	}
	slow := New(job())
	slow.Play()
	slow.SetSpeed(0.5)
	slow.Step(time.Second)
	if p := slow.Position(); p.X > 10 {
		t.Errorf("slow run at %v, want it in the air move", p)
	}
}

func TestDrawnGrows(t *testing.T) {
	s := New(job())
	s.Play()
	s.Step(2 * time.Second)
	drawn := s.Drawn()
	if len(drawn) != 1 {
		t.Fatalf("drawn %d paths, want 1", len(drawn))
	}
	if got := drawn[0].Length(); math.Abs(got-10) > 1e-9 {
		t.Errorf("drawn length %v, want 10", got)
	}
	s.Step(time.Second)
	if got := s.Drawn()[0].Length(); math.Abs(got-20) > 1e-9 {
		t.Errorf("drawn length %v after the second move, want 20", got)
	}
}

func TestRestartAndSeek(t *testing.T) {
	s := New(job())
	s.Play()
	s.Step(2 * time.Second)
	s.Restart()
	if s.Position() != (geom.Vec{}) || s.Finished() || s.Playing() {
		t.Errorf("restart left %v", s.Position())
	}
	s.Seek(0.5)
	if s.Progress() < 0.45 || s.Progress() > 0.55 {
		t.Errorf("progress %v after seeking half way", s.Progress())
	}
	if s.Position().X < 10 {
		t.Errorf("position %v, want it past the first move", s.Position())
	}
	s.Seek(1)
	if !s.Finished() {
		t.Error("seeking to the end did not finish the job")
	}
}

func TestEmptyJob(t *testing.T) {
	s := New(nil)
	if !s.Finished() || s.Progress() != 1 {
		t.Error("an empty job should be finished at once")
	}
	if s.Step(time.Second) {
		t.Error("an empty job moved")
	}
	if s.Drawn() != nil {
		t.Error("an empty job drew something")
	}
}
