package app

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/mindsgn/lyplotter/internal/geom"
	"github.com/mindsgn/lyplotter/internal/grbl"
	"github.com/mindsgn/lyplotter/internal/machine"
	"github.com/mindsgn/lyplotter/internal/store"
	"github.com/mindsgn/lyplotter/internal/virtual"
)

const squareSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
  <rect x="10" y="10" width="80" height="80" stroke="#000000"/>
  <circle cx="50" cy="50" r="20" stroke="#ff0000"/>
</svg>`

// newTestApp returns the window's app with a store in a temporary folder and a
// virtual plotter behind the machine.
func newTestApp(t *testing.T) (*App, *virtual.Plotter) {
	t.Helper()
	vp := virtual.New()
	st, err := store.Open(filepath.Join(t.TempDir(), "plotter.db"))
	if err != nil {
		t.Fatal(err)
	}
	m := machine.NewWith(func(string, int) (grbl.Port, error) { return vp, nil })
	a := New(st, m)
	t.Cleanup(func() {
		m.Disconnect()
		st.Close()
	})
	return a, vp
}

// writeSVG writes a small drawing and returns its path.
func writeSVG(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "square.svg")
	if err := os.WriteFile(p, []byte(squareSVG), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// waitFor runs frames until cond holds, so the goroutines of the app and the
// posts they make reach the window.
func waitFor(t *testing.T, tt *ui.Tester, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestImportAndGenerate(t *testing.T) {
	a, _ := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)

	if err := tt.Click("SVG file"); err != nil {
		t.Fatal(err)
	}
	tt.Type(writeSVG(t))
	if err := tt.Click("Import"); err != nil {
		t.Fatal(err)
	}
	if a.artName.Peek() != "square.svg" {
		t.Fatalf("drawing %q, want square.svg", a.artName.Peek())
	}
	if got := len(a.artwork.Peek().Layers); got != 2 {
		t.Errorf("%d pen layers, want 2 (black and red)", got)
	}
	if !tt.HasText("square.svg") {
		t.Errorf("the window does not name the drawing: %q", tt.Texts())
	}

	if err := tt.Click("Generate G-code"); err != nil {
		t.Fatal(err)
	}
	if len(a.lines) == 0 {
		t.Fatal("no G-code made")
	}
	if !strings.Contains(a.jobInfo.Peek(), "strokes") {
		t.Errorf("job info %q", a.jobInfo.Peek())
	}
	// The job is kept in SQLite so it can be opened and resumed.
	if list, err := a.store.Drawings(); err != nil || len(list) != 1 {
		t.Fatalf("saved drawings %v (%v), want one", list, err)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside a binding, at %v", u)
	}
}

func TestFilePickerImportsSVG(t *testing.T) {
	a, _ := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	path := writeSVG(t)
	a.pick = func() (string, error) { return path, nil }

	if err := tt.Click("Open SVG…"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, "the picked SVG to load", func() bool { return a.artName.Peek() == "square.svg" })
	if !tt.HasText("square.svg") {
		t.Errorf("the window does not name the picked drawing: %q", tt.Texts())
	}
}

func TestFilePickerErrorIsShown(t *testing.T) {
	a, _ := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	a.pick = func() (string, error) { return "", errors.New("no permission") }

	if err := tt.Click("Open SVG…"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, "the picker error", func() bool {
		return strings.Contains(a.message.Peek(), "no permission")
	})
}

func TestSizeSliderScalesDrawing(t *testing.T) {
	a, _ := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	a.ImportSVG(writeSVG(t))
	before, ok := a.artwork.Peek().Bounds()
	if !ok {
		t.Fatal("the imported drawing has no bounds")
	}

	if err := tt.Focus("Drawing size"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	after, _ := a.artwork.Peek().Bounds()
	if after.W <= before.W || after.H <= before.H {
		t.Errorf("bounds %v after one step up, want them bigger than %v", after, before)
	}
	if got := a.scalePct.Peek(); got <= 100 {
		t.Errorf("size %v%%, want it above 100", got)
	}
	if !tt.HasText("110%") && !tt.HasText("109%") {
		t.Errorf("the window does not show the new size: %q", tt.Texts())
	}

	// Down again returns to the size it started at.
	tt.Key(0, ui.KeyLeft)
	back, _ := a.artwork.Peek().Bounds()
	if math.Abs(back.W-before.W) > 0.01 || math.Abs(back.H-before.H) > 0.01 {
		t.Errorf("bounds %v after going back, want %v", back, before)
	}
}

func TestDragMovesDrawing(t *testing.T) {
	a, _ := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	a.ImportSVG(writeSVG(t))
	before, ok := a.artwork.Peek().Bounds()
	if !ok {
		t.Fatal("the imported drawing has no bounds")
	}
	r, ok := tt.Find("Drawing canvas")
	if !ok {
		t.Fatal("no element labeled Drawing canvas")
	}

	from := r.Center()
	tt.Drag(from, ui.Point{X: from.X + 60, Y: from.Y})
	after, _ := a.artwork.Peek().Bounds()
	if after.X <= before.X {
		t.Errorf("bounds %v after dragging right, want them right of %v", after, before)
	}
	if math.Abs(after.Y-before.Y) > 0.5 {
		t.Errorf("bounds %v after dragging right, want Y to stay at %v", after, before.Y)
	}
	if after.W != before.W {
		t.Errorf("the drag changed the width: %v, want %v", after.W, before.W)
	}
}

func TestPlotNeedsAConnection(t *testing.T) {
	a, vp := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	a.ImportSVG(writeSVG(t))
	a.Generate()
	if err := tt.Click("Plot"); err != nil {
		t.Fatal(err)
	}
	if a.jobStatus.Peek() != "READY" {
		t.Errorf("job status %q, want READY", a.jobStatus.Peek())
	}
	if !strings.Contains(a.message.Peek(), "not connected") {
		t.Errorf("message %q, want it to say the plotter is not connected", a.message.Peek())
	}
	if got := len(vp.Sent()); got != 0 {
		t.Errorf("%d lines sent with no connection", got)
	}
	if !tt.HasText("DISCONNECTED") {
		t.Errorf("the header does not show DISCONNECTED: %q", tt.Texts())
	}
}

func TestConnectPlotAndFinish(t *testing.T) {
	a, vp := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	a.port.Set("/dev/virtual")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	if !a.conn.Peek() {
		t.Fatalf("not connected: %s", a.message.Peek())
	}
	if !tt.HasText("CONNECTED") {
		t.Errorf("the header does not show CONNECTED: %q", tt.Texts())
	}

	a.ImportSVG(writeSVG(t))
	a.Generate()
	if err := tt.Click("Plot"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, "the plot to finish", func() bool { return a.jobStatus.Peek() == "DONE" })
	if got := a.progress.Peek(); got < 99 {
		t.Errorf("progress %v, want 100", got)
	}
	sent := strings.Join(vp.Sent(), "\n")
	if !strings.Contains(sent, "M3 S1000") || !strings.Contains(sent, "G21") {
		t.Errorf("the plotter did not get the pen commands:\n%s", sent)
	}
	if !tt.HasText("DONE") {
		t.Errorf("the window does not show DONE: %q", tt.Texts())
	}
}

func TestPlotShowsStrokesAsItRuns(t *testing.T) {
	a, vp := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	a.port.Set("/dev/virtual")
	a.Connect()
	a.ImportSVG(writeSVG(t))
	a.Generate()
	vp.SetDelay(5 * time.Millisecond)
	if err := tt.Click("Plot"); err != nil {
		t.Fatal(err)
	}
	// The Draw page shows each stroke while the job is still running, not
	// only after it ends.
	waitFor(t, tt, "the first stroke on the Draw page", func() bool {
		return a.jobStatus.Peek() == "PLOTTING" && len(a.plotted.Peek()) > 0
	})
	if err := tt.Click("Stop"); err != nil {
		t.Fatal(err)
	}
}

func TestPauseAndStop(t *testing.T) {
	a, vp := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	a.port.Set("/dev/virtual")
	a.Connect()
	a.ImportSVG(writeSVG(t))
	a.Generate()
	vp.SetDelay(time.Millisecond)
	if err := tt.Click("Plot"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, "the plot to start", func() bool { return a.jobStatus.Peek() == "PLOTTING" })
	time.Sleep(10 * time.Millisecond)
	if err := tt.Click("Pause"); err != nil {
		t.Fatal(err)
	}
	if a.jobStatus.Peek() != "PAUSED" {
		t.Fatalf("job status %q, want PAUSED", a.jobStatus.Peek())
	}
	if err := tt.Click("Continue"); err != nil {
		t.Fatal(err)
	}
	if a.jobStatus.Peek() != "PLOTTING" {
		t.Fatalf("job status %q after continuing, want PLOTTING", a.jobStatus.Peek())
	}
	if err := tt.Click("Stop"); err != nil {
		t.Fatal(err)
	}
	if a.jobStatus.Peek() != "STOPPED" {
		t.Fatalf("job status %q, want STOPPED", a.jobStatus.Peek())
	}
	sent := strings.Join(vp.Sent(), "\n")
	if !strings.Contains(sent, "M5") {
		t.Error("the pen was not lifted when the plot stopped")
	}
}

func TestSimulatorDrawsTheJob(t *testing.T) {
	a, _ := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	a.ImportSVG(writeSVG(t))
	a.Generate()
	// Five times the job's own speed, so a few seconds of frames draw a
	// good part of it.
	a.simSpeed.Set(5)

	if err := tt.Click("Simulate"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Sim play"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(3 * time.Second)
	if got := a.simProg.Peek(); got <= 0 {
		t.Errorf("simulated progress %v after two seconds", got)
	}
	if got := len(a.simPlotted.Peek()); got == 0 {
		t.Error("the simulator drew nothing")
	}
	// The simulator paints its own page only: the Draw page keeps its own
	// plot strokes.
	if got := len(a.plotted.Peek()); got != 0 {
		t.Errorf("the simulator painted %d strokes on the Draw page", got)
	}
	if err := tt.Click("Sim pause"); err != nil {
		t.Fatal(err)
	}
	if a.simPlaying.Peek() {
		t.Error("the simulator kept playing after pause")
	}
	if err := tt.Click("Sim restart"); err != nil {
		t.Fatal(err)
	}
	if got := a.simProg.Peek(); got != 0 {
		t.Errorf("progress %v after restart, want 0", got)
	}
}

func TestGoHome(t *testing.T) {
	a, vp := newTestApp(t)
	a.port.Set("/dev/virtual")
	a.Connect()
	a.GoHome()
	sent := strings.Join(vp.Sent(), "\n")
	if !strings.Contains(sent, "G0 X0.000 Y0.000") {
		t.Errorf("home not sent:\n%s", sent)
	}
	if !strings.Contains(sent, "M5") {
		t.Error("the pen was not lifted before going home")
	}
}

func TestConsoleHistoryIsShown(t *testing.T) {
	a, _ := newTestApp(t)
	a.store.LogConsole(">", "G21 ; from an earlier run")
	a.loadConsole()
	tt := ui.NewTester(a.View, 1180, 820)
	if err := tt.Click("Console"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("> G21 ; from an earlier run") {
		t.Errorf("the console log does not show the old line: %q", tt.Texts())
	}
}

func TestMachineJogAndZero(t *testing.T) {
	a, vp := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	a.port.Set("/dev/virtual")
	a.Connect()
	if err := tt.Click("Machine"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Jog right 10"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Set zero"); err != nil {
		t.Fatal(err)
	}
	sent := strings.Join(vp.Sent(), "\n")
	if !strings.Contains(sent, "G0 X10.00 Y0.00 F3000") {
		t.Errorf("jog not sent:\n%s", sent)
	}
	if !strings.Contains(sent, "G92 X0 Y0") {
		t.Errorf("zero not set:\n%s", sent)
	}
	if !strings.Contains(sent, "M5") {
		t.Error("the pen was not lifted before the jog")
	}
}

func TestSettingsSaved(t *testing.T) {
	a, _ := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	a.pageName.Set("A3")
	a.feedTxt.Set("1200")
	if err := tt.Click("Save settings"); err != nil {
		t.Fatal(err)
	}
	s, err := a.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if s.Page != "A3" || s.DrawFeed != 1200 {
		t.Errorf("saved %+v, want A3 at 1200 mm/min", s)
	}
}

func TestRotateAndMirror(t *testing.T) {
	a, _ := newTestApp(t)
	tt := ui.NewTester(a.View, 1180, 820)
	a.ImportText(`<svg viewBox="0 0 100 40"><rect x="0" y="0" width="100" height="40" stroke="#000000"/></svg>`)
	before, ok := a.artwork.Peek().Bounds()
	if !ok || before.W <= before.H {
		t.Fatalf("bounds %v, want a drawing wider than it is tall", before)
	}
	if err := tt.Click("Rotate 90°"); err != nil {
		t.Fatal(err)
	}
	after, _ := a.artwork.Peek().Bounds()
	if after.H <= after.W {
		t.Errorf("bounds %v after a quarter turn, want it taller than wide", after)
	}
	if after.Max().X > geom.A4.W+1e-6 || after.Max().Y > geom.A4.H+1e-6 {
		t.Errorf("bounds %v leave the page after turning", after)
	}
	if err := tt.Click("Mirror"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Mirrored.") {
		t.Errorf("the window does not say it mirrored: %q", tt.Texts())
	}
}

func TestPageDefaultsToA4(t *testing.T) {
	a, _ := newTestApp(t)
	if got := a.pageName.Peek(); got != "A4" {
		t.Errorf("page %q, want A4", got)
	}
	if got := a.marginTxt.Peek(); got != "5" {
		t.Errorf("margin %q, want 5", got)
	}
}
