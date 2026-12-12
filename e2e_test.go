package main

// This is the end-to-end test of the app: it takes an SVG file, fits it to A4,
// optimizes the strokes, makes the G-code, streams every line to a virtual
// plotter that answers like GRBL, and checks that SQLite holds the job and
// where it stopped. No hardware and no window are needed.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mindsgn/lyplotter/internal/app"
	"github.com/mindsgn/lyplotter/internal/gcode"
	"github.com/mindsgn/lyplotter/internal/geom"
	"github.com/mindsgn/lyplotter/internal/grbl"
	"github.com/mindsgn/lyplotter/internal/machine"
	"github.com/mindsgn/lyplotter/internal/optimize"
	"github.com/mindsgn/lyplotter/internal/store"
	"github.com/mindsgn/lyplotter/internal/svgpath"
	"github.com/mindsgn/lyplotter/internal/virtual"
)

const artwork = `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 200" width="200mm" height="200mm">
  <g stroke="#000000" fill="none">
    <rect x="20" y="20" width="160" height="160"/>
    <path d="M100 40 L112 76 L150 76 L120 98 L132 134 L100 112 L68 134 L80 98 L50 76 L88 76 Z"/>
  </g>
  <g stroke="#cc0000" fill="none">
    <circle cx="100" cy="100" r="30"/>
    <path d="M60 160 Q100 190 140 160"/>
  </g>
</svg>`

func TestEndToEndPlot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LYPLOTTER_HOME", home)
	svg := filepath.Join(home, "artwork.svg")
	if err := os.WriteFile(svg, []byte(artwork), 0o644); err != nil {
		t.Fatal(err)
	}

	// The database the app uses, in the temporary home.
	st, err := store.Open(app.StorePath())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	settings, err := st.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if settings.Page != "A4" {
		t.Fatalf("default page %q, want A4", settings.Page)
	}

	// 1. Read the SVG, which comes with two pens.
	d, err := svgpath.ParseFile(svg)
	if err != nil {
		t.Fatalf("read the SVG: %v", err)
	}
	if len(d.Layers) != 2 {
		t.Fatalf("%d layers, want 2", len(d.Layers))
	}

	// 2. Fit it to A4 with the 5 mm margin, then optimize the strokes.
	page := geom.PageSize(settings.Page)
	fitted := d.FitPage(page, settings.Margin)
	box, ok := fitted.Bounds()
	if !ok {
		t.Fatal("the fitted drawing has no bounds")
	}
	if box.X < settings.Margin-1e-6 || box.Y < settings.Margin-1e-6 ||
		box.Max().X > page.W-settings.Margin+1e-6 || box.Max().Y > page.H-settings.Margin+1e-6 {
		t.Errorf("bounds %v leave the A4 margin", box)
	}
	if w := box.Max().X - box.X; w < page.W-2*settings.Margin-0.5 {
		t.Errorf("the drawing is %.1f mm wide, want it to fill the page", w)
	}

	quick := optimize.Apply(fitted, optimize.Default())
	// Each pen is sorted on its own, because a pen change costs more than
	// the travel between the layers.
	for i := range fitted.Layers {
		before := optimize.AirTravel(fitted.Layers[i].Paths)
		after := optimize.AirTravel(quick.Layers[i].Paths)
		if after > before+1e-6 {
			t.Errorf("pen %d: the sort made the air travel longer: %.1f after, %.1f before", i+1, after, before)
		}
	}

	// 3. Make the G-code and check its shape.
	opt := gcode.Default(page)
	opt.DrawFeed = settings.DrawFeed
	opt.TravelFeed = settings.TravelFeed
	opt.PenDownCmd = settings.PenDown
	opt.PenUpCmd = settings.PenUp
	lines, err := gcode.Generate(quick, opt)
	if err != nil {
		t.Fatal(err)
	}
	segs := gcode.Segments(lines)
	if len(segs) == 0 {
		t.Fatal("the job has no moves")
	}
	sum := gcode.Summarize(segs)
	if sum.Strokes < 2 {
		t.Errorf("%d strokes, want the drawn ones", sum.Strokes)
	}
	if sum.DrawMM <= 0 || sum.Time <= 0 {
		t.Errorf("summary %+v", sum)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "M3 S1000") {
		t.Error("no pen-down command in the job")
	}

	// 4. Keep the job, as the app does after generating it.
	saved, err := st.SaveDrawing(store.Drawing{
		Name: filepath.Base(svg), GCode: lines, Strokes: sum.Strokes, DrawMM: sum.DrawMM,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 5. Write the G-code file the user can keep.
	out := filepath.Join(home, "artwork.gcode")
	if err := gcode.Save(out, lines); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(out); err != nil || info.Size() == 0 {
		t.Fatalf("the G-code file: %v", err)
	}

	// 6. Stream it to a plotter that answers like GRBL.
	vp := virtual.New()
	m := machine.NewWith(func(string, int) (grbl.Port, error) { return vp, nil })
	defer m.Disconnect()
	if err := m.Connect("/dev/virtual", 115200); err != nil {
		t.Fatal(err)
	}
	if !m.Connected() {
		t.Fatal("the plotter does not show as connected")
	}
	last := 0
	if err := m.Run(lines, 0, func(i int) { last = i + 1 }); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if last != len(lines) {
		t.Errorf("streamed %d of %d lines", last, len(lines))
	}
	sent := strings.Join(vp.Sent(), "\n")
	for _, want := range []string{"G21", "G90", "M3 S1000", "M5", "; end"} {
		if !strings.Contains(sent, want) {
			t.Errorf("the plotter did not get %q", want)
		}
	}
	if got, want := strings.Count(sent, "M3 S1000"), sum.Strokes; got != want {
		t.Errorf("%d pen drops for %d strokes", got, want)
	}
	if err := st.SetProgress(saved.ID, len(lines), 0, 0, store.StatusDone); err != nil {
		t.Fatal(err)
	}

	// 7. Reload it, as the app does when the user opens the history.
	reloaded, err := st.LoadDrawing(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.GCode) != len(lines) || reloaded.GCode[0] != lines[0] {
		t.Error("the stored job does not match what was streamed")
	}
	if reloaded.Status != store.StatusDone {
		t.Errorf("status %q, want done", reloaded.Status)
	}
}

func TestEndToEndResume(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LYPLOTTER_HOME", home)

	d, err := svgpath.Parse(strings.NewReader(artwork))
	if err != nil {
		t.Fatal(err)
	}
	lines, err := gcode.Generate(d.FitPage(geom.A4, 5), gcode.Default(geom.A4))
	if err != nil {
		t.Fatal(err)
	}

	vp := virtual.New()
	m := machine.NewWith(func(string, int) (grbl.Port, error) { return vp, nil })
	defer m.Disconnect()
	if err := m.Connect("/dev/virtual", 115200); err != nil {
		t.Fatal(err)
	}
	// A paused plot goes on from the line it stopped at, not from the start.
	start := len(lines) / 2
	if err := m.Run(lines, start, nil); err != nil {
		t.Fatal(err)
	}
	sent := vp.Sent()
	if len(sent) != len(lines)-start {
		t.Fatalf("%d lines sent, want %d", len(sent), len(lines)-start)
	}
	if sent[0] != lines[start] {
		t.Errorf("resumed with %q, want %q", sent[0], lines[start])
	}

	// A plot that stops leaves the pen up and the machine idle.
	m2vp := virtual.New()
	m2 := machine.NewWith(func(string, int) (grbl.Port, error) { return m2vp, nil })
	defer m2.Disconnect()
	if err := m2.Connect("/dev/virtual2", 115200); err != nil {
		t.Fatal(err)
	}
	m2vp.SetDelay(time.Millisecond)
	done := make(chan error, 1)
	go func() { done <- m2.Run(lines, 0, nil) }()
	time.Sleep(20 * time.Millisecond)
	if err := m2.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != machine.ErrStopped {
			t.Errorf("the stopped job ended with %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the job did not stop")
	}
	if sent := strings.Join(m2vp.Sent(), "\n"); !strings.Contains(sent, "M5") {
		t.Error("the pen was not lifted after the stop")
	}
}
