// Package workspace ties the pipeline together without any UI: import or
// generate artwork, fit and optimise it, produce G-code, simulate it, stream it
// to the plotter, and persist drawings, jobs and settings. The UI is a thin
// layer over this package, so everything here is unit-testable.
package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mindsgn/plotter/internal/gcode"
	"github.com/mindsgn/plotter/internal/generative"
	"github.com/mindsgn/plotter/internal/geom"
	"github.com/mindsgn/plotter/internal/grbl"
	"github.com/mindsgn/plotter/internal/optimize"
	"github.com/mindsgn/plotter/internal/page"
	"github.com/mindsgn/plotter/internal/raster"
	"github.com/mindsgn/plotter/internal/sim"
	"github.com/mindsgn/plotter/internal/store"
	"github.com/mindsgn/plotter/internal/svgimport"
)

// Settings are the user's options, persisted in SQLite.
type Settings struct {
	PageName  string
	Landscape bool
	Margin    float64
	Centre    bool
	ScaleUp   bool // fit the artwork to the page (up and down); false keeps real size
	Optimize  optimize.Options
	Gcode     gcode.Config
	Baud      int
	Port      string
	JogStep   float64
	JogFeed   float64
}

// DefaultSettings are the first-run values: A4 portrait, LY Drawbot pen commands.
func DefaultSettings() Settings {
	return Settings{PageName: "A4", Margin: 5, Centre: true, ScaleUp: true,
		Optimize: optimize.Default(), Gcode: gcode.Default(), Baud: 115200, JogStep: 10, JogFeed: 3000}
}

// Build is the result of the pipeline.
type Build struct {
	Page    page.Size
	Layers  []geom.Layer // fitted and optimised; empty for a loaded G-code file
	GCode   []string     // cleaned lines that are streamed
	Program *gcode.Program
	Before  optimize.Stats
	After   optimize.Stats
	Source  string
	Name    string
}

// Config wires the workspace to its dependencies.
type Config struct {
	Store *store.Store
	List  grbl.Lister
	Open  grbl.Opener
	Ctl   grbl.Options // optional timing overrides; Open/List are filled in
}

// Workspace is the application's model.
type Workspace struct {
	Store *store.Store
	Ctl   *grbl.Controller

	mu        sync.Mutex
	s         Settings
	name      string
	source    string
	raw       []geom.Layer
	built     Build
	sim       *sim.Sim
	warnings  []string
	drawingID int64

	jobID      int64
	jobBase    int // line of the original program where the running stream starts
	jobPrefix  int // recovery lines prepended to the stream when resuming
	jobTotal   int
	lastSaved  int
	lastState  grbl.JobState
	jobStarted time.Time
}

// New creates a workspace, loading saved settings.
func New(c Config) (*Workspace, error) {
	if c.Store == nil {
		return nil, errors.New("workspace needs a store")
	}
	w := &Workspace{Store: c.Store, s: DefaultSettings()}
	if ok, err := c.Store.GetJSON("settings", &w.s); err != nil {
		return nil, err
	} else if !ok {
		_ = c.Store.SetJSON("settings", w.s)
	}
	co := c.Ctl
	co.Open, co.List = c.Open, c.List
	w.Ctl = grbl.NewController(co)
	w.Ctl.Subscribe(w.onSnapshot)
	w.mu.Lock()
	w.rebuildLocked()
	w.mu.Unlock()
	return w, nil
}

// Close stops the controller.
func (w *Workspace) Close() { w.Ctl.Close() }

// ------------------------------------------------------------- settings

// Settings returns a copy of the current settings.
func (w *Workspace) Settings() Settings { w.mu.Lock(); defer w.mu.Unlock(); return w.s }

// SetSettings validates, stores and applies settings, then rebuilds the G-code.
func (w *Workspace) SetSettings(s Settings) error {
	if _, err := page.ByName(s.PageName); err != nil {
		return err
	}
	if s.Margin < 0 || s.Margin > 50 {
		return fmt.Errorf("margin must be between 0 and 50 mm")
	}
	if s.Gcode.DrawFeed <= 0 || s.Gcode.TravelFeed <= 0 {
		return fmt.Errorf("feed rates must be positive")
	}
	if strings.TrimSpace(s.Gcode.PenUp) == "" || strings.TrimSpace(s.Gcode.PenDown) == "" {
		return fmt.Errorf("pen up and pen down commands are required")
	}
	if s.Baud <= 0 {
		s.Baud = 115200
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.s = s
	w.rebuildLocked()
	return w.Store.SetJSON("settings", s)
}

// Page returns the current paper size (orientation applied).
func (w *Workspace) Page() page.Size {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pageLocked()
}

func (w *Workspace) pageLocked() page.Size {
	p, err := page.ByName(w.s.PageName)
	if err != nil {
		p = page.Default()
	}
	return p.Orient(w.s.Landscape)
}

// ------------------------------------------------------------- artwork

// resetJobLocked forgets the finished job's progress when new artwork is
// opened (but never while a plot is running).
func (w *Workspace) resetJobLocked() {
	if !w.Ctl.Snapshot().Job.Active() {
		w.jobID = 0
	}
}

func (w *Workspace) setArtwork(name, source string, layers []geom.Layer) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.resetJobLocked()
	w.name, w.source, w.raw, w.drawingID = name, source, layers, 0
	w.rebuildLocked()
}

// ImportSVG loads an SVG file's strokes.
func (w *Workspace) ImportSVG(name string, data []byte) error {
	res, err := svgimport.Parse(bytes.NewReader(data))
	if err != nil {
		return err
	}
	w.setArtwork(name, "svg", res.Layers)
	w.mu.Lock()
	w.warnings = res.Warnings
	w.mu.Unlock()
	return nil
}

// ImportImage converts a PNG or JPEG into line art.
func (w *Workspace) ImportImage(name string, data []byte, mode raster.Mode, spacing float64) error {
	aw, ah := w.area()
	ps, err := raster.Convert(data, raster.Options{Mode: mode, W: aw, H: ah, Spacing: spacing})
	if err != nil {
		return err
	}
	w.setArtwork(name, "image", []geom.Layer{{Name: "image", Pen: 1, Color: "#000000", Visible: true, Paths: ps}})
	return nil
}

// Generate creates algorithmic art sized to the printable area.
func (w *Workspace) Generate(kind generative.Kind, p generative.Params, seed int64) error {
	aw, ah := w.area()
	ps, err := generative.Generate(kind, p, seed, aw, ah)
	if err != nil {
		return err
	}
	w.setArtwork(string(kind), "generative", []geom.Layer{{Name: string(kind), Pen: 1, Color: "#000000", Visible: true, Paths: ps}})
	return nil
}

func (w *Workspace) area() (float64, float64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.pageLocked()
	return p.W - 2*w.s.Margin, p.H - 2*w.s.Margin
}

// LoadGCode loads a G-code file for viewing, simulating and plotting as it is.
func (w *Workspace) LoadGCode(name, text string) error {
	lines := gcode.Clean(gcode.Split(text))
	if len(lines) == 0 {
		return errors.New("the G-code file is empty")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.resetJobLocked()
	w.name, w.source, w.raw, w.drawingID = name, "gcode", nil, 0
	w.setProgramLocked(lines)
	return nil
}

func (w *Workspace) setProgramLocked(lines []string) {
	prog := gcode.Parse(lines, w.s.Gcode.TravelFeed)
	w.built = Build{Page: w.pageLocked(), GCode: lines, Program: prog, Source: w.source, Name: w.name}
	w.sim = sim.New(prog.Segments)
}

// Layers returns the artwork's layers as imported (before fitting).
func (w *Workspace) Layers() []geom.Layer {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]geom.Layer(nil), w.raw...)
}

// SetLayer changes a layer's visibility and pen number and rebuilds.
func (w *Workspace) SetLayer(i int, visible bool, pen int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if i < 0 || i >= len(w.raw) {
		return fmt.Errorf("no layer %d", i)
	}
	if pen < 1 {
		pen = 1
	}
	w.raw[i].Visible, w.raw[i].Pen = visible, pen
	w.rebuildLocked()
	return nil
}

// Warnings returned by the last import.
func (w *Workspace) Warnings() []string { w.mu.Lock(); defer w.mu.Unlock(); return w.warnings }

// Name is the current artwork's name.
func (w *Workspace) Name() string { w.mu.Lock(); defer w.mu.Unlock(); return w.name }

func (w *Workspace) rebuildLocked() {
	if w.source == "gcode" {
		return
	}
	pg := w.pageLocked()
	if len(w.raw) == 0 {
		w.setProgramLocked(nil)
		w.built.Page = pg
		return
	}
	layers := make([]geom.Layer, len(w.raw))
	copy(layers, w.raw)
	layers = optimize.Fit(layers, pg, w.s.Margin, w.s.Centre, w.s.ScaleUp)
	var before, after optimize.Stats
	for i := range layers {
		if !layers[i].Visible {
			continue
		}
		b := optimize.Measure(layers[i].Paths, geom.Point{})
		layers[i].Paths = optimize.Optimize(layers[i].Paths, w.s.Optimize)
		a := optimize.Measure(layers[i].Paths, geom.Point{})
		before.Strokes, before.DrawLen, before.TravelLen = before.Strokes+b.Strokes, before.DrawLen+b.DrawLen, before.TravelLen+b.TravelLen
		after.Strokes, after.DrawLen, after.TravelLen = after.Strokes+a.Strokes, after.DrawLen+a.DrawLen, after.TravelLen+a.TravelLen
	}
	lines := gcode.Clean(gcode.Generate(layers, w.s.Gcode))
	prog := gcode.Parse(lines, w.s.Gcode.TravelFeed)
	w.built = Build{Page: pg, Layers: layers, GCode: lines, Program: prog, Before: before, After: after, Source: w.source, Name: w.name}
	w.sim = sim.New(prog.Segments)
}

// Build returns the current pipeline result. The returned value is shared and
// must be treated as read-only.
func (w *Workspace) Build() Build { w.mu.Lock(); defer w.mu.Unlock(); return w.built }

// Sim returns the simulator for the current program.
func (w *Workspace) Sim() *sim.Sim { w.mu.Lock(); defer w.mu.Unlock(); return w.sim }

// GCodeText returns the program as text for the editor or for export.
func (w *Workspace) GCodeText() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.built.GCode, "\n") + "\n"
}

// ExportGCode writes the program to a file.
func (w *Workspace) ExportGCode(path string) error {
	return os.WriteFile(path, []byte(w.GCodeText()), 0o644)
}

// Transform ops for artwork.
const (
	Rotate90 = "rotate90"
	FlipH    = "flipH"
	FlipV    = "flipV"
)

// Transform rotates the artwork 90° counter-clockwise or mirrors it, then refits.
func (w *Workspace) Transform(op string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.raw) == 0 {
		return errors.New("nothing to transform (G-code files cannot be transformed)")
	}
	r, ok := geom.LayersBounds(w.raw)
	if !ok {
		return errors.New("nothing to transform")
	}
	var m geom.Matrix
	switch op {
	case Rotate90:
		m = geom.Matrix{0, 1, -1, 0, 0, 0}
	case FlipH:
		m = geom.Matrix{-1, 0, 0, 1, r.Min.X + r.Max.X, 0}
	case FlipV:
		m = geom.Matrix{1, 0, 0, -1, 0, r.Min.Y + r.Max.Y}
	default:
		return fmt.Errorf("unknown transform %q", op)
	}
	for i := range w.raw {
		w.raw[i].Paths = geom.Transform(w.raw[i].Paths, m)
	}
	w.rebuildLocked()
	return nil
}

// OutlineLines returns commands that trace the drawing's bounding box with the
// pen up, so the paper can be checked before plotting.
func (w *Workspace) OutlineLines() ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	prog := w.built.Program
	if prog == nil || !prog.HasBound {
		return nil, ErrNothingToPlot
	}
	b, f := prog.Bounds, w.s.Gcode.TravelFeed
	pt := func(p geom.Point) string { return fmt.Sprintf("G1 X%.3f Y%.3f F%.0f", p.X, p.Y, f) }
	return []string{"G90", w.s.Gcode.PenUp, pt(b.Min), pt(geom.Point{X: b.Max.X, Y: b.Min.Y}), pt(b.Max),
		pt(geom.Point{X: b.Min.X, Y: b.Max.Y}), pt(b.Min)}, nil
}

// Outline sends OutlineLines to the machine.
func (w *Workspace) Outline() error {
	lines, err := w.OutlineLines()
	if err != nil {
		return err
	}
	for _, l := range lines {
		if err := w.Ctl.Send(l); err != nil {
			return err
		}
	}
	return nil
}

// ------------------------------------------------------------- library

type project struct {
	Name   string
	Source string
	Layers []geom.Layer
	GCode  string `json:",omitempty"`
}

// SaveDrawing stores the current artwork (or loaded G-code) in the library.
func (w *Workspace) SaveDrawing() (int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.built.GCode) == 0 {
		return 0, errors.New("nothing to save")
	}
	p := project{Name: w.name, Source: w.source, Layers: w.raw}
	if w.source == "gcode" {
		p.GCode = strings.Join(w.built.GCode, "\n")
	}
	data, err := json.Marshal(p)
	if err != nil {
		return 0, err
	}
	d := &store.Drawing{ID: w.drawingID, Name: w.name, Source: w.source, Data: data}
	if err := w.Store.SaveDrawing(d); err != nil {
		return 0, err
	}
	w.drawingID = d.ID
	return d.ID, nil
}

// LoadDrawing opens a saved drawing.
func (w *Workspace) LoadDrawing(id int64) error {
	d, err := w.Store.GetDrawing(id)
	if err != nil {
		return err
	}
	var p project
	if err := json.Unmarshal(d.Data, &p); err != nil {
		return fmt.Errorf("drawing %d is damaged: %w", id, err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.resetJobLocked()
	w.name, w.source, w.raw, w.drawingID = p.Name, p.Source, p.Layers, d.ID
	if p.Source == "gcode" {
		w.setProgramLocked(gcode.Clean(gcode.Split(p.GCode)))
	} else {
		w.rebuildLocked()
	}
	return nil
}

// ------------------------------------------------------------- plotting

// ErrNothingToPlot is returned when there is no program.
var ErrNothingToPlot = errors.New("nothing to plot: import, generate or open a drawing first")

// StartPlot streams the current program from the beginning.
func (w *Workspace) StartPlot() error {
	w.mu.Lock()
	lines := w.built.GCode
	if len(lines) == 0 {
		w.mu.Unlock()
		return ErrNothingToPlot
	}
	if w.Ctl.Snapshot().Job.Active() {
		w.mu.Unlock()
		return grbl.ErrJobActive
	}
	j := &store.Job{DrawingID: w.drawingID, Name: w.name, GCode: strings.Join(lines, "\n"), Total: len(lines)}
	if err := w.Store.CreateJob(j); err != nil {
		w.mu.Unlock()
		return err
	}
	w.jobID, w.jobBase, w.jobPrefix, w.jobTotal, w.lastSaved, w.lastState = j.ID, 0, 0, len(lines), 0, grbl.JobIdle
	w.jobStarted = time.Now()
	w.mu.Unlock()
	if err := w.Ctl.StartJob(lines, 0); err != nil {
		_ = w.Store.DeleteJob(j.ID)
		w.mu.Lock()
		w.jobID = 0
		w.mu.Unlock()
		return err
	}
	return nil
}

// StartPlotFrom streams the program starting at a line (0-based), restoring pen
// state and position first, like UGS's "run from selected line".
func (w *Workspace) StartPlotFrom(line int) error {
	w.mu.Lock()
	lines := w.built.GCode
	travel := w.s.Gcode.TravelFeed
	w.mu.Unlock()
	if len(lines) == 0 {
		return ErrNothingToPlot
	}
	if line <= 0 {
		return w.StartPlot()
	}
	if line >= len(lines) {
		return fmt.Errorf("line %d is past the end of the program (%d lines)", line+1, len(lines))
	}
	if w.Ctl.Snapshot().Job.Active() {
		return grbl.ErrJobActive
	}
	resume := gcode.ResumeLines(lines, line, travel)
	w.mu.Lock()
	j := &store.Job{DrawingID: w.drawingID, Name: w.name, GCode: strings.Join(lines, "\n"), Total: len(lines), Acked: line}
	if err := w.Store.CreateJob(j); err != nil {
		w.mu.Unlock()
		return err
	}
	w.jobID, w.jobBase, w.jobTotal, w.lastSaved, w.lastState = j.ID, line, len(lines), line, grbl.JobIdle
	w.jobPrefix = len(resume) - (len(lines) - line)
	w.jobStarted = time.Now()
	w.mu.Unlock()
	if err := w.Ctl.StartJob(resume, 0); err != nil {
		_ = w.Store.DeleteJob(j.ID)
		w.mu.Lock()
		w.jobID = 0
		w.mu.Unlock()
		return err
	}
	return nil
}

// ResumeInfo describes an unfinished job the user can continue.
type ResumeInfo struct {
	Job  store.Job
	From int // program line the plot will restart from
}

// FindResumable returns the newest unfinished job, if any.
func (w *Workspace) FindResumable() (store.Job, bool) {
	j, err := w.Store.LatestResumable()
	if err != nil {
		return store.Job{}, false
	}
	return j, true
}

type resumePos struct {
	JobID int64
	Pos   geom.Point
}

// ResumePlot continues an unfinished job. The restart line is found from where
// the pen stopped (GRBL acknowledges lines before running them), and a short
// preamble restores units, pen state and position first.
func (w *Workspace) ResumePlot(j store.Job) error {
	lines := gcode.Clean(gcode.Split(j.GCode))
	if len(lines) == 0 || j.Acked >= len(lines) {
		return errors.New("this job has nothing left to plot")
	}
	w.mu.Lock()
	travel := w.s.Gcode.TravelFeed
	w.mu.Unlock()
	prog := gcode.Parse(lines, travel)
	from := j.Acked - 25
	var rp resumePos
	if ok, _ := w.Store.GetJSON("resume_pos", &rp); ok && rp.JobID == j.ID {
		from = prog.LocateLine(rp.Pos, j.Acked, 40)
	}
	if from < 0 {
		from = 0
	}
	resume := gcode.ResumeLines(lines, from, travel)
	w.mu.Lock()
	w.jobID, w.jobBase, w.jobTotal, w.lastSaved, w.lastState = j.ID, from, len(lines), j.Acked, grbl.JobIdle
	w.jobPrefix = len(resume) - (len(lines) - from)
	w.jobStarted = time.Now()
	w.name, w.source = j.Name, "gcode"
	w.setProgramLocked(lines)
	w.mu.Unlock()
	if err := w.Ctl.StartJob(resume, 0); err != nil {
		return err
	}
	return w.Store.UpdateJob(j.ID, from, store.JobRunning, "")
}

// Pause, Continue and Stop control the running plot.
func (w *Workspace) Pause() error    { return w.Ctl.Pause() }
func (w *Workspace) Continue() error { return w.Ctl.Continue() }
func (w *Workspace) Stop() error     { return w.Ctl.Stop() }

// Progress maps controller counts to lines of the original program.
type Progress struct {
	Line    int // lines executed or queued, in program lines
	Total   int
	Elapsed time.Duration
	Active  bool
}

// Progress reports plot progress for the snapshot.
func (w *Workspace) Progress(s grbl.Snapshot) Progress {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := Progress{Total: len(w.built.GCode), Active: s.Job.Active()}
	if w.jobID == 0 {
		return p
	}
	p.Line = w.mapAcked(s.Job.Acked)
	p.Total = w.jobTotal
	if !w.jobStarted.IsZero() && (s.Job.Active() || s.Job.State == grbl.JobDone) {
		p.Elapsed = time.Since(w.jobStarted)
	}
	return p
}

func (w *Workspace) mapAcked(acked int) int {
	n := acked - w.jobPrefix
	if n < 0 {
		n = 0
	}
	if n+w.jobBase > w.jobTotal {
		return w.jobTotal
	}
	return w.jobBase + n
}

func statusFor(st grbl.JobState) string {
	switch st {
	case grbl.JobRunning:
		return store.JobRunning
	case grbl.JobPaused:
		return store.JobPaused
	case grbl.JobDone:
		return store.JobDone
	case grbl.JobFailed:
		return store.JobFailed
	}
	return store.JobStopped
}

// onSnapshot persists job progress so a crash or a stop can be resumed.
func (w *Workspace) onSnapshot(s grbl.Snapshot) {
	w.mu.Lock()
	id := w.jobID
	if id == 0 || s.Job.State == grbl.JobIdle && w.lastState == grbl.JobIdle {
		w.mu.Unlock()
		return
	}
	line := w.mapAcked(s.Job.Acked)
	changed := s.Job.State != w.lastState
	if !changed && line-w.lastSaved < 25 {
		w.mu.Unlock()
		return
	}
	w.lastState, w.lastSaved = s.Job.State, line
	terminal := s.Job.State != grbl.JobRunning
	pos := s.WPos
	w.mu.Unlock()

	status := statusFor(s.Job.State)
	if s.Job.State == grbl.JobDone {
		line = w.jobTotalLocked()
	}
	_ = w.Store.UpdateJob(id, line, status, s.Job.Err)
	if terminal {
		_ = w.Store.SetJSON("resume_pos", resumePos{JobID: id, Pos: pos})
	}
}

func (w *Workspace) jobTotalLocked() int { w.mu.Lock(); defer w.mu.Unlock(); return w.jobTotal }

// ------------------------------------------------------------- macros

// RunMacro sends each line of a macro to the plotter.
func (w *Workspace) RunMacro(m store.Macro) error {
	for _, l := range gcode.Clean(gcode.Split(m.Body)) {
		if err := w.Ctl.Send(l); err != nil {
			return err
		}
	}
	return nil
}
