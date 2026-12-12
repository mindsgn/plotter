package workspace

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/mindsgn/plotter/internal/generative"
	"github.com/mindsgn/plotter/internal/geom"
	"github.com/mindsgn/plotter/internal/grbl"
	"github.com/mindsgn/plotter/internal/grbl/fakegrbl"
	"github.com/mindsgn/plotter/internal/raster"
	"github.com/mindsgn/plotter/internal/store"
)

const sampleSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="100mm" height="100mm" viewBox="0 0 100 100">
<rect x="10" y="10" width="80" height="80" stroke="#000"/>
<circle cx="50" cy="50" r="20" stroke="#f00"/>
<path d="M10 10 L90 90" stroke="#000"/></svg>`

type env struct {
	w   *Workspace
	dev *fakegrbl.Device
	hub *fakegrbl.Hub
	st  *store.Store
}

func newEnv(t *testing.T, speedup float64) *env {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	hub := fakegrbl.NewHub()
	dev := fakegrbl.NewDevice(fakegrbl.Options{Speedup: speedup, StartupDelay: 5 * time.Millisecond})
	hub.Add("demo", dev)
	w, err := New(Config{Store: st, List: hub.List, Open: hub.Open, Ctl: grbl.Options{
		StatusInterval: 10 * time.Millisecond, ResponseTimeout: 300 * time.Millisecond, NotifyInterval: 10 * time.Millisecond,
		PresenceInterval: 20 * time.Millisecond, StopSettle: 10 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); dev.Shutdown(); st.Close() })
	return &env{w, dev, hub, st}
}

func (e *env) connect(t *testing.T) {
	t.Helper()
	if err := e.w.Ctl.Connect("demo", 115200); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", time.Second, func() bool { return e.w.Ctl.Snapshot().Status.State == grbl.StateIdle })
}

func waitFor(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestDefaultsAreA4(t *testing.T) {
	e := newEnv(t, 1000)
	s := e.w.Settings()
	if s.PageName != "A4" || s.Landscape {
		t.Fatalf("%+v", s)
	}
	if p := e.w.Page(); p.W != 210 || p.H != 297 {
		t.Fatalf("%+v", p)
	}
	if len(e.w.Build().GCode) != 0 {
		t.Fatal("empty workspace has no program")
	}
	if err := e.w.StartPlot(); err != ErrNothingToPlot {
		t.Fatalf("%v", err)
	}
}

func TestImportSVGBuildsFittedOptimisedProgram(t *testing.T) {
	e := newEnv(t, 1000)
	if err := e.w.ImportSVG("sample.svg", []byte(sampleSVG)); err != nil {
		t.Fatal(err)
	}
	b := e.w.Build()
	if len(b.Layers) != 2 || b.Program == nil || len(b.GCode) < 10 {
		t.Fatalf("layers %d lines %d", len(b.Layers), len(b.GCode))
	}
	if !b.Program.HasBound || b.Program.Bounds.Min.X < 5-1e-6 || b.Program.Bounds.Max.X > 205+1e-6 || b.Program.Bounds.Max.Y > 292+1e-6 {
		t.Fatalf("artwork must sit inside the 5mm margins of A4: %v", b.Program.Bounds)
	}
	if b.After.TravelLen > b.Before.TravelLen {
		t.Fatalf("optimising made travel worse: %.1f -> %.1f", b.Before.TravelLen, b.After.TravelLen)
	}
	if b.Program.Stats.Seconds <= 0 {
		t.Fatal("time estimate missing")
	}
	if !strings.Contains(e.w.GCodeText(), "M3 S1000") {
		t.Fatal("gcode text")
	}
	if len(e.w.Warnings()) != 0 {
		t.Fatalf("warnings %v", e.w.Warnings())
	}
}

func TestLayerVisibilityAndPageChangeRebuild(t *testing.T) {
	e := newEnv(t, 1000)
	e.w.ImportSVG("s.svg", []byte(sampleSVG))
	all := e.w.Build().Program.Stats.DrawLen
	if err := e.w.SetLayer(1, false, 2); err != nil {
		t.Fatal(err)
	}
	if hidden := e.w.Build().Program.Stats.DrawLen; hidden >= all {
		t.Fatalf("hiding a layer must shorten the plot: %.1f vs %.1f", hidden, all)
	}
	if err := e.w.SetLayer(9, true, 1); err == nil {
		t.Fatal("bad layer index")
	}
	s := e.w.Settings()
	s.PageName, s.Landscape = "A5", true
	if err := e.w.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	b := e.w.Build()
	if b.Page.W != 210 || b.Page.H != 148 {
		t.Fatalf("A5 landscape: %+v", b.Page)
	}
	if b.Program.Bounds.Max.X > 205+1e-6 || b.Program.Bounds.Max.Y > 143+1e-6 {
		t.Fatalf("artwork must refit the new page: %v", b.Program.Bounds)
	}
}

func TestSettingsValidationAndPersistence(t *testing.T) {
	e := newEnv(t, 1000)
	s := e.w.Settings()
	bad := s
	bad.PageName = "Tabloid"
	if e.w.SetSettings(bad) == nil {
		t.Error("unknown page")
	}
	bad = s
	bad.Gcode.PenDown = " "
	if e.w.SetSettings(bad) == nil {
		t.Error("empty pen command")
	}
	bad = s
	bad.Gcode.DrawFeed = 0
	if e.w.SetSettings(bad) == nil {
		t.Error("zero feed")
	}
	s.Gcode.DrawFeed = 1500
	s.Gcode.PenDown = "M3 S800"
	if err := e.w.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	// A second workspace on the same database sees the saved settings.
	w2, err := New(Config{Store: e.st, List: e.hub.List, Open: e.hub.Open})
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()
	if got := w2.Settings(); got.Gcode.DrawFeed != 1500 || got.Gcode.PenDown != "M3 S800" {
		t.Fatalf("%+v", got.Gcode)
	}
}

func TestGenerateAndImageImport(t *testing.T) {
	e := newEnv(t, 1000)
	if err := e.w.Generate(generative.Spirograph, generative.Defaults(generative.Spirograph), 1); err != nil {
		t.Fatal(err)
	}
	if e.w.Build().Program.Stats.DrawLen <= 0 {
		t.Fatal("no drawing")
	}
	img := image.NewGray(image.Rect(0, 0, 40, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			img.SetGray(x, y, color.Gray{Y: uint8(x * 6)})
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	if err := e.w.ImportImage("grad.png", buf.Bytes(), raster.Squiggle, 2); err != nil {
		t.Fatal(err)
	}
	if e.w.Name() != "grad.png" || e.w.Build().Program.Stats.Strokes == 0 {
		t.Fatal("image import")
	}
	if err := e.w.ImportImage("bad", []byte("nope"), raster.Hatch, 2); err == nil {
		t.Fatal("bad image")
	}
	if err := e.w.ImportSVG("bad", []byte("<svg")); err == nil {
		t.Fatal("bad svg")
	}
}

func TestLibrarySaveLoadRoundTrip(t *testing.T) {
	e := newEnv(t, 1000)
	if _, err := e.w.SaveDrawing(); err == nil {
		t.Fatal("nothing to save")
	}
	e.w.ImportSVG("sample.svg", []byte(sampleSVG))
	want := e.w.GCodeText()
	id, err := e.w.SaveDrawing()
	if err != nil || id == 0 {
		t.Fatal(err)
	}
	id2, _ := e.w.SaveDrawing() // saving again updates, not duplicates
	if id2 != id {
		t.Fatal("second save must update the same row")
	}
	e.w.Generate(generative.Rings, nil, 3)
	if e.w.GCodeText() == want {
		t.Fatal("setup")
	}
	if err := e.w.LoadDrawing(id); err != nil {
		t.Fatal(err)
	}
	if e.w.GCodeText() != want || e.w.Name() != "sample.svg" {
		t.Fatal("loaded drawing must reproduce the same G-code")
	}
	if err := e.w.LoadDrawing(999); err == nil {
		t.Fatal("missing drawing")
	}
}

func TestLoadGCodeFileAndSaveInLibrary(t *testing.T) {
	e := newEnv(t, 1000)
	if err := e.w.LoadGCode("x", "  \n(comment)\n"); err == nil {
		t.Fatal("empty file")
	}
	if err := e.w.LoadGCode("hand.nc", "G21\nG90\nM3 S1000\nG1 X50 Y0 F1000\nM5\n"); err != nil {
		t.Fatal(err)
	}
	b := e.w.Build()
	if b.Program.Stats.DrawLen != 50 || len(b.GCode) != 5 {
		t.Fatalf("%+v", b.Program.Stats)
	}
	id, err := e.w.SaveDrawing()
	if err != nil {
		t.Fatal(err)
	}
	e.w.ImportSVG("s", []byte(sampleSVG))
	if err := e.w.LoadDrawing(id); err != nil || len(e.w.Build().GCode) != 5 {
		t.Fatalf("%v", err)
	}
}

func TestPlotEndToEndAndJobHistory(t *testing.T) {
	e := newEnv(t, 3000)
	e.connect(t)
	e.w.ImportSVG("sample.svg", []byte(sampleSVG))
	if err := e.w.StartPlot(); err != nil {
		t.Fatal(err)
	}
	if err := e.w.StartPlot(); err == nil {
		t.Fatal("a second plot while one runs must be refused")
	}
	// Two layers: the program pauses (M0) so the pen can be swapped.
	waitFor(t, "pen change pause", 10*time.Second, func() bool { return e.w.Ctl.Snapshot().Job.ProgramPause })
	if err := e.w.Continue(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "done", 15*time.Second, func() bool { return e.w.Ctl.Snapshot().Job.State == grbl.JobDone })
	b := e.w.Build()
	// What the machine drew must have the same ink length as the program.
	var drawn float64
	for _, s := range e.dev.Strokes() {
		drawn += s.Length()
	}
	if math.Abs(drawn-b.Program.Stats.DrawLen) > 0.01 {
		t.Fatalf("machine drew %.3f mm of ink, program has %.3f", drawn, b.Program.Stats.DrawLen)
	}
	waitFor(t, "job recorded as done", time.Second, func() bool {
		jobs, _ := e.st.ListJobs(5)
		return len(jobs) == 1 && jobs[0].Status == store.JobDone && jobs[0].Acked == jobs[0].Total
	})
	if _, ok := e.w.FindResumable(); ok {
		t.Fatal("finished job is not resumable")
	}
	p := e.w.Progress(e.w.Ctl.Snapshot())
	if p.Line != p.Total || p.Total != len(b.GCode) {
		t.Fatalf("%+v", p)
	}
}

func TestStopThenResumeFinishesTheDrawing(t *testing.T) {
	e := newEnv(t, 40)
	e.connect(t)
	e.w.ImportSVG("sample.svg", []byte(strings.ReplaceAll(sampleSVG, "#f00", "#000")))
	b := e.w.Build()
	e.w.StartPlot()
	waitFor(t, "mid-plot", 15*time.Second, func() bool {
		return e.w.Progress(e.w.Ctl.Snapshot()).Line > len(b.GCode)/3 && e.dev.PenDown()
	})
	if err := e.w.Stop(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "stopped and saved", 5*time.Second, func() bool {
		jobs, _ := e.st.ListJobs(5)
		return e.w.Ctl.Snapshot().Job.State == grbl.JobIdle && e.w.Ctl.Snapshot().Status.State == grbl.StateIdle && !e.dev.Busy() && len(jobs) == 1 && jobs[0].Status == store.JobStopped
	})
	j, ok := e.w.FindResumable()
	if !ok || j.Acked <= 0 || j.Acked >= j.Total {
		t.Fatalf("resumable job: %v %+v", ok, j)
	}

	e.dev.SetSpeedup(4000)
	if err := e.w.ResumePlot(j); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resume done", 15*time.Second, func() bool { return e.w.Ctl.Snapshot().Job.State == grbl.JobDone })
	waitFor(t, "recorded done", time.Second, func() bool { _, ok := e.w.FindResumable(); return !ok })

	// Every vertex of the original drawing was inked at some point.
	drawn := e.dev.Strokes()
	for _, l := range b.Layers {
		for _, p := range l.Paths {
			for _, v := range p {
				found := false
				for _, s := range drawn {
					for _, q := range s {
						if q.Dist(v) < 1e-2 {
							found = true
						}
					}
				}
				if !found {
					t.Fatalf("vertex %v was never drawn after stop+resume", v)
				}
			}
		}
	}
}

func TestMacroRunsOnMachine(t *testing.T) {
	e := newEnv(t, 1000)
	if err := e.w.RunMacro(store.Macro{Body: "M5"}); err != grbl.ErrNotConnected {
		t.Fatalf("%v", err)
	}
	e.connect(t)
	ms, _ := e.st.ListMacros()
	var down store.Macro
	for _, m := range ms {
		if m.Name == "Pen down" {
			down = m
		}
	}
	if err := e.w.RunMacro(down); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "pen down", time.Second, func() bool { return e.dev.PenDown() })
	_ = geom.Point{}
}

func TestTransformRotateAndMirrorKeepInk(t *testing.T) {
	e := newEnv(t, 1000)
	if err := e.w.Transform(Rotate90); err == nil {
		t.Fatal("no artwork yet")
	}
	keep := e.w.Settings()
	keep.ScaleUp = false // keep real size so rotating cannot change the ink length
	e.w.SetSettings(keep)
	e.w.ImportSVG("wide.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100mm" height="50mm" viewBox="0 0 100 50"><path d="M0 0 L100 0 L100 50" stroke="#000"/></svg>`))
	before := e.w.Build().Program.Bounds
	ink := e.w.Build().Program.Stats.DrawLen
	if err := e.w.Transform(Rotate90); err != nil {
		t.Fatal(err)
	}
	after := e.w.Build().Program
	if math.Abs(after.Stats.DrawLen-ink) > 1e-6 {
		t.Fatalf("ink changed %.3f -> %.3f", ink, after.Stats.DrawLen)
	}
	// a 2:1 landscape drawing becomes 1:2 portrait
	if before.W() < before.H() || after.Bounds.W() > after.Bounds.H() {
		t.Fatalf("aspect: before %v after %v", before, after.Bounds)
	}
	for _, op := range []string{FlipH, FlipV} {
		if err := e.w.Transform(op); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.w.Transform("spin"); err == nil {
		t.Fatal("unknown op")
	}
	if got := e.w.Build().Program.Stats.DrawLen; math.Abs(got-ink) > 1e-6 {
		t.Fatalf("mirroring changed the ink: %.3f", got)
	}
}

func TestOutlineTracesBoundingBoxWithPenUp(t *testing.T) {
	e := newEnv(t, 1000)
	if _, err := e.w.OutlineLines(); err == nil {
		t.Fatal("nothing to outline")
	}
	e.w.ImportSVG("s.svg", []byte(sampleSVG))
	lines, err := e.w.OutlineLines()
	if err != nil || len(lines) != 7 || lines[1] != "M5" {
		t.Fatalf("%v %v", lines, err)
	}
	e.connect(t)
	if err := e.w.Outline(); err != nil {
		t.Fatal(err)
	}
	b := e.w.Build().Program.Bounds
	waitFor(t, "pen reached the first corner again", 3*time.Second, func() bool {
		return e.dev.MPos().Dist(b.Min) < 1e-3 && !e.dev.Busy()
	})
	if len(e.dev.Strokes()) != 0 {
		t.Fatal("outline must not draw")
	}
}

func TestPlotFromLineDrawsOnlyTheRest(t *testing.T) {
	e := newEnv(t, 3000)
	e.connect(t)
	e.w.ImportSVG("s.svg", []byte(strings.ReplaceAll(sampleSVG, "#f00", "#000")))
	b := e.w.Build()
	mid := len(b.GCode) / 2
	if err := e.w.StartPlotFrom(len(b.GCode) + 5); err == nil {
		t.Fatal("past the end")
	}
	if err := e.w.StartPlotFrom(mid); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "done", 10*time.Second, func() bool { return e.w.Ctl.Snapshot().Job.State == grbl.JobDone })
	var drawn float64
	for _, s := range e.dev.Strokes() {
		drawn += s.Length()
	}
	if drawn <= 0 || drawn >= b.Program.Stats.DrawLen {
		t.Fatalf("expected part of the %.1f mm of ink, drew %.1f", b.Program.Stats.DrawLen, drawn)
	}
	p := e.w.Progress(e.w.Ctl.Snapshot())
	if p.Line != len(b.GCode) {
		t.Fatalf("progress maps to program lines: %+v", p)
	}
}
