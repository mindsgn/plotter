package sim

import (
	"math"
	"testing"
	"time"

	"github.com/mindsgn/plotter/internal/gcode"
	"github.com/mindsgn/plotter/internal/geom"
)

func prog() []gcode.Segment {
	return gcode.Parse([]string{"G90", "M3 S1000", "G1 X60 Y0 F60", "G1 X60 Y60"}, 3000).Segments
}

func TestPlayAdvanceAndFinish(t *testing.T) {
	s := New(prog())
	if s.Total() != 120 {
		t.Fatalf("total %v", s.Total())
	}
	s.Advance(10 * time.Second)
	if s.Time() != 0 {
		t.Fatal("must not move while paused")
	}
	s.Play()
	s.Advance(30 * time.Second)
	v := s.View()
	if math.Abs(v.Pos.X-30) > 1e-9 || !v.PenDown || v.Current != 0 {
		t.Fatalf("view %+v", v)
	}
	s.Advance(45 * time.Second)
	if v := s.View(); math.Abs(v.Pos.Y-15) > 1e-9 || v.Current != 1 {
		t.Fatalf("view %+v", v)
	}
	s.Advance(time.Hour)
	if !s.Done() || s.Playing() || s.Progress() != 1 {
		t.Fatal("should be done and stopped")
	}
	if v := s.View(); v.Pos != (geom.Point{X: 60, Y: 60}) || v.Current != -1 {
		t.Fatalf("end view %+v", v)
	}
	s.Play()
	if s.Time() != 0 {
		t.Fatal("Play at the end restarts")
	}
}

func TestSpeedSeekReset(t *testing.T) {
	s := New(prog())
	s.SetSpeed(10)
	s.Play()
	s.Advance(3 * time.Second)
	if s.Time() != 30 {
		t.Fatalf("time %v", s.Time())
	}
	s.Seek(0.25)
	if s.Time() != 30 {
		t.Fatalf("seek %v", s.Time())
	}
	s.Reset()
	if s.Time() != 0 || s.Playing() {
		t.Fatal("reset")
	}
	s.SetSpeed(0)
	if s.Speed() != 0.1 {
		t.Fatal("speed clamp")
	}
}

func TestEmptyProgram(t *testing.T) {
	s := New(nil)
	s.Play()
	s.Advance(time.Second)
	if v := s.View(); v.Current != -1 || s.Progress() != 0 {
		t.Fatal("empty program")
	}
}
