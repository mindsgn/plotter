// Package e2e drives complete user journeys through the real stack — SQLite,
// pipeline, GRBL controller, serial protocol — against a simulated GRBL
// plotter. Run with: go test ./e2e/...   (or ./scripts/e2e.sh)
package e2e

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mindsgn/plotter/internal/generative"
	"github.com/mindsgn/plotter/internal/geom"
	"github.com/mindsgn/plotter/internal/grbl"
	"github.com/mindsgn/plotter/internal/grbl/fakegrbl"
	"github.com/mindsgn/plotter/internal/raster"
	"github.com/mindsgn/plotter/internal/store"
	"github.com/mindsgn/plotter/internal/workspace"
)

const twoPenSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="120mm" height="80mm" viewBox="0 0 120 80">
<rect x="5" y="5" width="110" height="70" stroke="#000000" fill="none"/>
<circle cx="60" cy="40" r="25" stroke="#cc0000" fill="none"/>
<path d="M5 5 L115 75" stroke="#000000"/></svg>`

type machine struct {
	hub *fakegrbl.Hub
	dev *fakegrbl.Device
}

func newMachine(speedup float64) *machine {
	hub := fakegrbl.NewHub()
	dev := fakegrbl.NewDevice(fakegrbl.Options{Speedup: speedup, StartupDelay: 5 * time.Millisecond})
	hub.Add("COM-demo", dev)
	return &machine{hub, dev}
}

func (m *machine) app(t *testing.T, st *store.Store) *workspace.Workspace {
	t.Helper()
	w, err := workspace.New(workspace.Config{Store: st, List: m.hub.List, Open: m.hub.Open, Ctl: grbl.Options{
		StatusInterval: 10 * time.Millisecond, ResponseTimeout: 400 * time.Millisecond, NotifyInterval: 10 * time.Millisecond,
		PresenceInterval: 20 * time.Millisecond, StopSettle: 10 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func connect(t *testing.T, w *workspace.Workspace) {
	t.Helper()
	if err := w.Ctl.Connect("COM-demo", 115200); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "connected and idle", 2*time.Second, func() bool {
		s := w.Ctl.Snapshot()
		return s.Conn == grbl.Connected && s.Status.State == grbl.StateIdle
	})
}

func waitFor(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func ink(ss []geom.Polyline) (n float64) {
	for _, s := range ss {
		n += s.Length()
	}
	return
}

func covered(drawn []geom.Polyline, v geom.Point) bool {
	for _, s := range drawn {
		for _, q := range s {
			if q.Dist(v) < 0.02 {
				return true
			}
		}
	}
	return false
}

// Journey 1: import an SVG, set the paper, set home, plot with a pen swap.
func TestJourneySVGToPaperWithPenChange(t *testing.T) {
	m := newMachine(4000)
	defer m.dev.Shutdown()
	st, _ := store.Open(":memory:")
	defer st.Close()
	w := m.app(t, st)
	defer w.Close()

	if p := w.Page(); p.Name != "A4" || p.W != 210 || p.H != 297 {
		t.Fatalf("A4 must be the default page, got %+v", p)
	}
	if err := w.ImportSVG("two-pens.svg", []byte(twoPenSVG)); err != nil {
		t.Fatal(err)
	}
	if got := len(w.Build().Layers); got != 2 {
		t.Fatalf("one layer per stroke colour, got %d", got)
	}
	connect(t, w)
	w.Ctl.Jog(20, 30, 3000)
	waitFor(t, "jog", 2*time.Second, func() bool { return m.dev.MPos() == (geom.Point{X: 20, Y: 30}) })
	w.Ctl.SetHome()
	waitFor(t, "home set", 2*time.Second, func() bool { return m.dev.WPos() == (geom.Point{}) })

	if err := w.StartPlot(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "pause for the red pen", 10*time.Second, func() bool { return w.Ctl.Snapshot().Job.ProgramPause })
	if m.dev.PenDown() {
		t.Fatal("pen must be up while the pen is changed")
	}
	if err := w.Continue(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "job done", 10*time.Second, func() bool { return w.Ctl.Snapshot().Job.State == grbl.JobDone })

	prog := w.Build().Program
	if math.Abs(ink(m.dev.Strokes())-prog.Stats.DrawLen) > 0.05 {
		t.Fatalf("machine inked %.2f mm, program has %.2f mm", ink(m.dev.Strokes()), prog.Stats.DrawLen)
	}
	// Everything stayed inside A4 (work coordinates), margins respected.
	for _, s := range m.dev.Strokes() {
		for _, p := range s {
			if p.X < 5-1e-3 || p.X > 205+1e-3 || p.Y < 5-1e-3 || p.Y > 292+1e-3 {
				t.Fatalf("point %v is outside the printable A4 area", p)
			}
		}
	}
}

// Journey 2: a photo becomes line art and plots completely.
func TestJourneyPhotoToLineArt(t *testing.T) {
	m := newMachine(8000)
	defer m.dev.Shutdown()
	st, _ := store.Open(":memory:")
	defer st.Close()
	w := m.app(t, st)
	defer w.Close()
	img := image.NewGray(image.Rect(0, 0, 60, 60))
	for y := 0; y < 60; y++ {
		for x := 0; x < 60; x++ {
			img.SetGray(x, y, color.Gray{Y: uint8(255 - (x+y)*2)})
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	if err := w.ImportImage("gradient.png", buf.Bytes(), raster.Squiggle, 3); err != nil {
		t.Fatal(err)
	}
	connect(t, w)
	if err := w.StartPlot(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "done", 20*time.Second, func() bool { return w.Ctl.Snapshot().Job.State == grbl.JobDone })
	if math.Abs(ink(m.dev.Strokes())-w.Build().Program.Stats.DrawLen) > 0.1 {
		t.Fatal("ink mismatch")
	}
}

// Journey 3: close the app in the middle of a plot, reopen it, and finish.
func TestJourneyAppRestartResumesPlot(t *testing.T) {
	m := newMachine(40)
	defer m.dev.Shutdown()
	dbPath := filepath.Join(t.TempDir(), "plotter.db")

	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	w := m.app(t, st)
	if err := w.Generate(generative.Spirograph, generative.Defaults(generative.Spirograph), 7); err != nil {
		t.Fatal(err)
	}
	reference := w.Build()
	connect(t, w)
	if err := w.StartPlot(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a third of the plot done", 20*time.Second, func() bool {
		return w.Progress(w.Ctl.Snapshot()).Line > len(reference.GCode)/3 && m.dev.PenDown()
	})
	w.Stop()
	waitFor(t, "stopped safely", 5*time.Second, func() bool {
		s := w.Ctl.Snapshot()
		return s.Job.State == grbl.JobIdle && !m.dev.PenDown() && !m.dev.Busy() && s.Status.State == grbl.StateIdle
	})
	w.Close() // the app quits
	st.Close()

	// --- new session on the same database file
	st2, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	w2 := m.app(t, st2)
	defer w2.Close()
	job, ok := w2.FindResumable()
	if !ok || job.Acked <= 0 || job.Acked >= job.Total {
		t.Fatalf("the unfinished job must survive a restart: %v %+v", ok, job)
	}
	connect(t, w2)
	m.dev.SetSpeedup(5000)
	if err := w2.ResumePlot(job); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed plot done", 20*time.Second, func() bool { return w2.Ctl.Snapshot().Job.State == grbl.JobDone })
	if _, ok := w2.FindResumable(); ok {
		waitFor(t, "job marked done", time.Second, func() bool { _, ok := w2.FindResumable(); return !ok })
	}
	drawn := m.dev.Strokes()
	for _, l := range reference.Layers {
		for _, p := range l.Paths {
			for _, v := range p {
				if !covered(drawn, v) {
					t.Fatalf("vertex %v was never inked", v)
				}
			}
		}
	}
	if m.dev.PenDown() {
		t.Fatal("pen left down")
	}
}

// Journey 4: the USB cable is pulled mid-plot, the app shows it at once, and
// the plot can be resumed after plugging back in.
func TestJourneyUnplugMidPlotThenReplug(t *testing.T) {
	m := newMachine(40)
	defer m.dev.Shutdown()
	st, _ := store.Open(":memory:")
	defer st.Close()
	w := m.app(t, st)
	defer w.Close()
	w.ImportSVG("s.svg", []byte(strings.ReplaceAll(twoPenSVG, "#cc0000", "#000000")))
	connect(t, w)
	w.StartPlot()
	waitFor(t, "progress", 10*time.Second, func() bool { return w.Progress(w.Ctl.Snapshot()).Line > 10 })
	m.hub.Remove("COM-demo")
	waitFor(t, "disconnected", 2*time.Second, func() bool { return w.Ctl.Snapshot().Conn == grbl.Disconnected })
	s := w.Ctl.Snapshot()
	if s.Job.State != grbl.JobFailed || s.Reason == "" {
		t.Fatalf("job must fail with a reason: %+v reason %q", s.Job, s.Reason)
	}
	waitFor(t, "job saved as failed", 2*time.Second, func() bool {
		j, ok := w.FindResumable()
		return ok && j.Status == store.JobFailed
	})

	m.hub.Add("COM-demo", m.dev) // replug
	connect(t, w)
	m.dev.SetSpeedup(5000)
	j, _ := w.FindResumable()
	if err := w.ResumePlot(j); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "done", 20*time.Second, func() bool { return w.Ctl.Snapshot().Job.State == grbl.JobDone })
}
