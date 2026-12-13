// Package app is the window of the plotter: the drawing on the page, the
// simulator, the machine controls and the settings.
package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/mindsgn/lyplotter/internal/gcode"
	"github.com/mindsgn/lyplotter/internal/geom"
	"github.com/mindsgn/lyplotter/internal/grbl"
	"github.com/mindsgn/lyplotter/internal/machine"
	"github.com/mindsgn/lyplotter/internal/optimize"
	"github.com/mindsgn/lyplotter/internal/sim"
	"github.com/mindsgn/lyplotter/internal/store"
	"github.com/mindsgn/lyplotter/internal/svgpath"
)

// consoleLine is one line of the serial console, numbered so that the list
// keys stay unique when a line repeats.
type consoleLine struct {
	I    int
	Text string
}

// App holds the window's state and the code that acts on it. The signals are
// what the window shows; the plain fields are the job behind it.
type App struct {
	store  *store.Store
	mach   *machine.Manager
	dir    string
	loaded store.Settings

	// Signals, one group per part of the window.
	tab        *ui.Signal[int]
	port       *ui.Signal[string]
	baudTxt    *ui.Signal[string]
	conn       *ui.Signal[bool]
	machState  *ui.Signal[string]
	jobStatus  *ui.Signal[string]
	progress   *ui.Signal[float64]
	message    *ui.Signal[string]
	svgText    *ui.Signal[string]
	scalePct   *ui.Signal[float64]
	artName    *ui.Signal[string]
	artInfo    *ui.Signal[string]
	pageName   *ui.Signal[string]
	marginTxt  *ui.Signal[string]
	stepsTxt   *ui.Signal[string]
	feedTxt    *ui.Signal[string]
	travelTxt  *ui.Signal[string]
	penDownTxt *ui.Signal[string]
	penUpTxt   *ui.Signal[string]
	reorderOn  *ui.Signal[bool]
	joinOn     *ui.Signal[bool]
	simpleOn   *ui.Signal[bool]
	jobInfo    *ui.Signal[string]
	simSpeed   *ui.Signal[float64]
	simProg    *ui.Signal[float64]
	simPlaying *ui.Signal[bool]
	simClock   *ui.Signal[string]
	console    *ui.Signal[[]consoleLine]
	lineInput  *ui.Signal[string]
	history    *ui.Signal[[]store.Drawing]

	// What the Draw page paints: the artwork, the plot so far and the pen.
	artwork   *ui.Signal[geom.Drawing]
	plotted   *ui.Signal[[]geom.Path]
	penAt     *ui.Signal[geom.Vec]
	penIsDown *ui.Signal[bool]

	// What the Simulate page paints. These are separate from the plot, so a
	// simulated stroke never shows on the Draw page and the other way round.
	simPlotted *ui.Signal[[]geom.Path]
	simPen     *ui.Signal[geom.Vec]
	simDown    *ui.Signal[bool]

	// pick asks for a file to open and returns its path, or "" when the
	// user cancels. Tests replace it with a fake.
	pick func() (string, error)
	// appliedScale is the size the drawing was last scaled to, so the
	// slider can scale from there instead of compounding every step.
	appliedScale float64
	// dragging is a pointer drag on the canvas in progress, and dragAt the
	// page point it was last at.
	dragging bool
	dragAt   geom.Vec

	mu     sync.Mutex
	ctx    *ui.Context
	lines  []string
	segs   []gcode.Segment
	moveAt []int
	sim    *sim.Simulator
	loop   *ui.FrameLoop
	// drawn is the plot so far, kept while the plot runs.
	drawn    []geom.Path
	plotAt   int
	current  int64
	consoleN int
}

// New returns the app, with its settings read from the store and its signals
// made. The machine is the manager the window drives.
func New(st *store.Store, m *machine.Manager) *App {
	a := &App{store: st, mach: m, dir: JobsDir(), pick: pickSVGFile}
	a.signals()
	if st != nil {
		if s, err := st.Settings(); err == nil {
			a.loaded = s
			a.applySettings(s)
		}
	}
	a.mach.OnStatus(func(s grbl.Status) {
		a.post(func() {
			a.conn.Set(true)
			if s.State != "" {
				a.machState.Set(string(s.State))
			}
			a.penAt.Set(s.Work)
		})
	})
	a.mach.OnConnection(func(up bool) {
		a.post(func() {
			a.conn.Set(up)
			if !up && a.jobStatus.Peek() == "PLOTTING" {
				a.jobStatus.Set("DISCONNECTED")
				a.message.Set("The plotter disconnected. Check the USB cable, then press Plot again to resume.")
			}
			if !up {
				a.machState.Set("—")
			}
		})
	})
	a.mach.OnLog(func(dir, line string) {
		if a.store != nil {
			a.store.LogConsole(dir, line)
		}
		a.addConsole(dir + " " + line)
	})
	return a
}

// JobsDir returns the folder the app keeps its jobs and database in.
func JobsDir() string {
	if d := os.Getenv("LYPLOTTER_HOME"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".lyplotter"
	}
	return filepath.Join(home, ".lyplotter")
}

// StorePath returns the path of the SQLite database.
func StorePath() string { return filepath.Join(JobsDir(), "plotter.db") }

// signals makes the window's signals with their starting values.
func (a *App) signals() {
	a.tab = ui.NewSignal(0)
	a.port = ui.NewSignal("")
	a.baudTxt = ui.NewSignal("115200")
	a.conn = ui.NewSignal(false)
	a.machState = ui.NewSignal("—")
	a.jobStatus = ui.NewSignal("READY")
	a.progress = ui.NewSignal(0.0)
	a.message = ui.NewSignal("Import an SVG, then generate the G-code.")
	a.svgText = ui.NewSignal("")
	a.scalePct = ui.NewSignal(100.0)
	a.appliedScale = 1
	a.artName = ui.NewSignal("No drawing")
	a.artInfo = ui.NewSignal("A4 · 210 × 297 mm · 5 mm margin")
	a.pageName = ui.NewSignal("A4")
	a.marginTxt = ui.NewSignal("5")
	a.stepsTxt = ui.NewSignal("0")
	a.feedTxt = ui.NewSignal("750")
	a.travelTxt = ui.NewSignal("3000")
	a.penDownTxt = ui.NewSignal("M3 S1000")
	a.penUpTxt = ui.NewSignal("M5")
	a.reorderOn = ui.NewSignal(true)
	a.joinOn = ui.NewSignal(true)
	a.simpleOn = ui.NewSignal(true)
	a.jobInfo = ui.NewSignal("No job")
	a.simSpeed = ui.NewSignal(1.0)
	a.simProg = ui.NewSignal(0.0)
	a.simPlaying = ui.NewSignal(false)
	a.simClock = ui.NewSignal("0 s / 0 s")
	a.console = ui.NewSignalFunc([]consoleLine(nil), nil)
	a.lineInput = ui.NewSignal("")
	a.history = ui.NewSignalFunc([]store.Drawing(nil), nil)
	a.artwork = ui.NewSignalFunc(geom.Drawing{}, nil)
	a.plotted = ui.NewSignalFunc([]geom.Path(nil), nil)
	a.penAt = ui.NewSignalFunc(geom.Vec{}, nil)
	a.penIsDown = ui.NewSignal(false)
	a.simPlotted = ui.NewSignalFunc([]geom.Path(nil), nil)
	a.simPen = ui.NewSignalFunc(geom.Vec{}, nil)
	a.simDown = ui.NewSignal(false)
}

// applySettings puts saved settings into the signals.
func (a *App) applySettings(s store.Settings) {
	a.port.Set(s.Port)
	a.baudTxt.Set(strconv.Itoa(s.Baud))
	a.pageName.Set(s.Page)
	a.marginTxt.Set(trimFloat(s.Margin))
	a.feedTxt.Set(trimFloat(s.DrawFeed))
	a.travelTxt.Set(trimFloat(s.TravelFeed))
	a.penDownTxt.Set(s.PenDown)
	a.penUpTxt.Set(s.PenUp)
	a.reorderOn.Set(s.Reorder)
	a.joinOn.Set(s.Join)
	a.simpleOn.Set(s.Simplify)
	if s.SimSpeed > 0 {
		a.simSpeed.Set(s.SimSpeed)
	}
}

// post runs fn on the window's thread, or at once when the app is not in a
// window yet, as in a test.
func (a *App) post(fn func()) {
	a.mu.Lock()
	c := a.ctx
	a.mu.Unlock()
	if c != nil {
		c.Post(fn)
		return
	}
	fn()
}

// loadConsole puts the console lines kept in SQLite in the window, so the
// history is there when the app opens and after a restart.
func (a *App) loadConsole() {
	if a.store == nil {
		return
	}
	lines, err := a.store.Console(200)
	if err != nil {
		return
	}
	rows := make([]consoleLine, len(lines))
	for i, line := range lines {
		rows[i] = consoleLine{I: i + 1, Text: line}
	}
	a.mu.Lock()
	a.consoleN = len(rows)
	a.mu.Unlock()
	a.console.Set(rows)
}

func (a *App) addConsole(line string) {
	a.mu.Lock()
	a.consoleN++
	i := a.consoleN
	a.mu.Unlock()
	a.post(func() {
		rows := a.console.Peek()
		rows = append(rows, consoleLine{I: i, Text: line})
		if len(rows) > 200 {
			rows = rows[len(rows)-200:]
		}
		a.console.Set(rows)
	})
}

// settings reads the settings from the signals.
func (a *App) settings() store.Settings {
	s := store.DefaultSettings()
	s.Port = strings.TrimSpace(a.port.Peek())
	s.Baud = intSetting(a.baudTxt, 115200)
	s.Page = a.pageName.Peek()
	s.Margin = floatSetting(a.marginTxt, 5)
	s.DrawFeed = floatSetting(a.feedTxt, 750)
	s.TravelFeed = floatSetting(a.travelTxt, 3000)
	if v := strings.TrimSpace(a.penDownTxt.Peek()); v != "" {
		s.PenDown = v
	}
	if v := strings.TrimSpace(a.penUpTxt.Peek()); v != "" {
		s.PenUp = v
	}
	s.PenDwell = a.loaded.PenDwell
	if s.PenDwell == 0 {
		s.PenDwell = 0.2
	}
	s.LiftDwell = a.loaded.LiftDwell
	if s.LiftDwell == 0 {
		s.LiftDwell = 0.1
	}
	s.Reorder = a.reorderOn.Peek()
	s.Join = a.joinOn.Peek()
	s.Simplify = a.simpleOn.Peek()
	s.Optimize = s.Reorder || s.Join || s.Simplify
	s.SimSpeed = a.simSpeed.Peek()
	s.LastDrawing = a.current
	return s
}

// SaveSettings writes the settings the window shows.
func (a *App) SaveSettings() {
	s := a.settings()
	a.loaded = s
	if a.store != nil {
		if err := a.store.SaveSettings(s); err != nil {
			a.message.Set("Could not save the settings: " + err.Error())
			return
		}
	}
	a.message.Set("Settings saved.")
}

func (a *App) gcodeOptions() gcode.Options {
	s := a.settings()
	o := gcode.Default(geom.PageSize(s.Page))
	o.DrawFeed = s.DrawFeed
	o.TravelFeed = s.TravelFeed
	o.PenDownCmd = s.PenDown
	o.PenUpCmd = s.PenUp
	o.PenDwell = s.PenDwell
	o.LiftDwell = s.LiftDwell
	return o
}

func (a *App) optimizeOptions() optimize.Options {
	s := a.settings()
	return optimize.Options{
		Reorder:           s.Reorder,
		Join:              s.Join,
		JoinTolerance:     0.3,
		Simplify:          s.Simplify,
		SimplifyTolerance: 0.05,
	}
}

// OpenSVG asks for an SVG file with the system's file picker and imports it.
// The picker blocks until it is dismissed, so it runs on its own goroutine and
// its answer comes back to the window's thread.
func (a *App) OpenSVG() {
	go func() {
		path, err := a.pick()
		a.post(func() {
			switch {
			case err != nil:
				a.message.Set("Could not open the file picker: " + err.Error())
			case path != "":
				a.ImportSVG(path)
			}
		})
	}()
}

// pickSVGFile shows the system's open dialog filtered to SVG files and returns
// the chosen path, or "" when the user cancels.
func pickSVGFile() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:   "Open an SVG drawing",
		Filters: []mygo.FileFilter{{Name: "SVG drawings", Extensions: []string{"svg"}}},
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// ImportSVG reads an SVG file, fits it to the page and makes it the drawing of
// the window.
func (a *App) ImportSVG(path string) {
	if strings.TrimSpace(path) == "" {
		a.message.Set("Type the path of an SVG file first.")
		return
	}
	d, err := svgpath.ParseFile(path)
	if err != nil {
		a.message.Set("Could not read " + filepath.Base(path) + ": " + err.Error())
		return
	}
	a.setDrawing(d, filepath.Base(path))
}

// ImportText reads SVG text, as pasted into the path field.
func (a *App) ImportText(svg string) {
	if strings.TrimSpace(svg) == "" {
		a.message.Set("Paste SVG text or a file path first.")
		return
	}
	if !strings.Contains(svg, "<svg") {
		a.ImportSVG(strings.TrimSpace(svg))
		return
	}
	d, err := svgpath.Parse(strings.NewReader(svg))
	if err != nil {
		a.message.Set("Could not read that SVG: " + err.Error())
		return
	}
	a.setDrawing(d, "Pasted SVG")
}

// setDrawing fits a parsed drawing to the page and shows it.
func (a *App) setDrawing(d geom.Drawing, name string) {
	s := a.settings()
	page := geom.PageSize(s.Page)
	fitted := d.FitPage(page, s.Margin)
	a.resetView()
	a.mu.Lock()
	a.lines, a.segs = nil, nil
	a.drawn, a.plotAt = nil, 0
	a.mu.Unlock()
	a.artwork.Set(fitted)
	a.plotted.Set(nil)
	a.simPlotted.Set(nil)
	a.simPen.Set(geom.Vec{})
	a.simDown.Set(false)
	a.artName.Set(name)
	a.updateArtInfo()
	a.jobInfo.Set("No job")
	a.jobStatus.Set("READY")
	a.progress.Set(0)
	a.penAt.Set(geom.Vec{})
	a.message.Set("Loaded " + name + ". Generate the G-code to plot it.")
}

// updateArtInfo writes the line under the drawing's name.
func (a *App) updateArtInfo() {
	art := a.artwork.Peek()
	a.artInfo.Set(fmt.Sprintf("%s · %s · %d strokes · %.0f mm of ink",
		a.artName.Peek(), pageLabel(geom.PageSize(a.pageName.Peek())), len(art.Paths()), art.Length()))
}

// Rotate turns the drawing a quarter turn and fits it to the page again.
func (a *App) Rotate() {
	art := a.artwork.Peek()
	if art.Empty() {
		a.message.Set("Import an SVG first.")
		return
	}
	a.setArt(art.Rotate(90))
	a.message.Set("Turned a quarter turn.")
}

// Mirror flips the drawing across its middle.
func (a *App) Mirror() {
	art := a.artwork.Peek()
	if art.Empty() {
		a.message.Set("Import an SVG first.")
		return
	}
	a.setArt(art.Mirror(true))
	a.message.Set("Mirrored.")
}

// setArt fits a changed drawing to the page and shows it.
func (a *App) setArt(art geom.Drawing) {
	page := geom.PageSize(a.pageName.Peek())
	a.showArt(art.FitPage(page, floatSetting(a.marginTxt, 5)))
	a.resetView()
}

// showArt makes art the drawing of the window and clears the job made from
// the old one, whose G-code no longer matches it. It does not fit the drawing
// to the page: callers that change its place or size keep it where it is.
func (a *App) showArt(art geom.Drawing) {
	a.artwork.Set(art)
	a.mu.Lock()
	a.lines, a.segs, a.moveAt = nil, nil, nil
	a.drawn, a.plotAt = nil, 0
	a.mu.Unlock()
	a.plotted.Set(nil)
	a.simPlotted.Set(nil)
	a.simPen.Set(geom.Vec{})
	a.simDown.Set(false)
	a.jobStatus.Set("READY")
	a.progress.Set(0)
	a.jobInfo.Set("No job")
	a.updateArtInfo()
}

// resetView puts the size slider back to 100% and forgets a drag in progress,
// for a drawing that was just imported, fitted or turned.
func (a *App) resetView() {
	a.scalePct.Set(100)
	a.appliedScale = 1
	a.dragging = false
}

// Scale resizes the drawing by the size slider. It scales from the size the
// drawing was last set to, so moving the slider back and forth does not
// compound.
func (a *App) Scale() {
	art := a.artwork.Peek()
	if art.Empty() {
		a.message.Set("Import an SVG first.")
		return
	}
	target := a.scalePct.Peek() / 100
	if target <= 0 || a.appliedScale <= 0 {
		return
	}
	f := target / a.appliedScale
	a.appliedScale = target
	if f == 1 {
		return
	}
	a.showArt(art.Scale(f))
	a.message.Set(fmt.Sprintf("Size %.0f%%.", a.scalePct.Peek()))
}

// Generate makes the G-code for the drawing and the simulator for it.
func (a *App) Generate() {
	art := a.artwork.Peek()
	if art.Empty() {
		a.message.Set("Import an SVG first.")
		return
	}
	opt := a.optimizeOptions()
	art = optimize.Apply(art, opt)
	lines, err := gcode.Generate(art, a.gcodeOptions())
	if err != nil {
		a.message.Set("Could not make the G-code: " + err.Error())
		return
	}
	segs, moveAt := gcode.LineMoves(lines)
	sum := gcode.Summarize(segs)
	a.mu.Lock()
	a.lines, a.segs, a.moveAt = lines, segs, moveAt
	a.sim = sim.New(segs)
	a.drawn, a.plotAt = nil, 0
	a.mu.Unlock()
	a.artwork.Set(art)
	a.plotted.Set(nil)
	a.simPlotted.Set(nil)
	a.penAt.Set(geom.Vec{})
	a.simProg.Set(0)
	a.simClock.Set("0 s / " + gcode.Duration(sum.Time))
	a.jobInfo.Set(fmt.Sprintf("%d lines · %d strokes · %.0f mm of ink · about %s",
		len(lines), sum.Strokes, sum.DrawMM, gcode.Duration(sum.Time)))
	a.message.Set("G-code made. Watch it in Simulate, or plot it.")
	a.saveJob(lines, sum)
}

// saveJob keeps the job in SQLite so it can be reopened and resumed.
func (a *App) saveJob(lines []string, sum gcode.Summary) {
	if a.store == nil {
		return
	}
	d, err := a.store.SaveDrawing(store.Drawing{
		Name:    a.artName.Peek(),
		GCode:   lines,
		Strokes: sum.Strokes,
		DrawMM:  sum.DrawMM,
	})
	if err != nil {
		return
	}
	a.mu.Lock()
	a.current = d.ID
	a.mu.Unlock()
	a.refreshHistory()
}

// refreshHistory reads the drawings from SQLite, newest first.
func (a *App) refreshHistory() {
	if a.store == nil {
		return
	}
	list, err := a.store.Drawings()
	if err != nil {
		return
	}
	a.history.Set(list)
}

// OpenDrawing loads a drawing and its G-code from SQLite.
func (a *App) OpenDrawing(id int64) {
	if a.store == nil {
		return
	}
	d, err := a.store.LoadDrawing(id)
	if err != nil {
		a.message.Set("Could not open the job: " + err.Error())
		return
	}
	segs, moveAt := gcode.LineMoves(d.GCode)
	a.mu.Lock()
	a.lines, a.segs, a.moveAt = d.GCode, segs, moveAt
	a.sim = sim.New(segs)
	a.current = d.ID
	a.drawn, a.plotAt = nil, 0
	a.mu.Unlock()
	a.simPlotted.Set(nil)
	a.simPen.Set(geom.Vec{})
	a.simProg.Set(0)
	a.jobInfo.Set(fmt.Sprintf("%s · %d lines · %d strokes", d.Name, len(d.GCode), d.Strokes))
	a.plotted.Set(nil)
	if d.LastLine > 0 && (d.Status == store.StatusPaused || d.Status == store.StatusRunning) {
		a.message.Set(fmt.Sprintf("Resuming %s from line %d.", d.Name, d.LastLine))
		a.jobStatus.Set("PAUSED")
	} else {
		a.message.Set("Opened " + d.Name + ".")
		a.jobStatus.Set("READY")
	}
}

// ResumeLine returns the line a stopped job should go on from.
func (a *App) ResumeLine() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.plotAt
}

// SaveGCode writes the job to a file.
func (a *App) SaveGCode() {
	a.mu.Lock()
	lines := append([]string(nil), a.lines...)
	a.mu.Unlock()
	if len(lines) == 0 {
		a.message.Set("Generate the G-code first.")
		return
	}
	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		a.message.Set("Could not make " + a.dir + ": " + err.Error())
		return
	}
	name := strings.TrimSuffix(a.artName.Peek(), ".svg")
	if name == "" || name == "No drawing" {
		name = "drawing"
	}
	path := filepath.Join(a.dir, name+".gcode")
	if err := gcode.Save(path, lines); err != nil {
		a.message.Set("Could not save the G-code: " + err.Error())
		return
	}
	a.message.Set("Saved " + path + ".")
}

// Connect opens the serial port.
func (a *App) Connect() {
	if a.mach.Connected() {
		a.Disconnect()
		return
	}
	port := strings.TrimSpace(a.port.Peek())
	if port == "" {
		a.message.Set("Choose a serial port. Press Scan to look for one.")
		return
	}
	baud := intSetting(a.baudTxt, 115200)
	if err := a.mach.Connect(port, baud); err != nil {
		a.conn.Set(false)
		a.message.Set(err.Error())
		return
	}
	a.conn.Set(true)
	a.message.Set("Connected to " + port + ". Jog to the paper corner and press Set zero.")
	a.SaveSettings()
}

// Disconnect closes the serial port.
func (a *App) Disconnect() {
	a.mach.Disconnect()
	a.conn.Set(false)
	a.machState.Set("—")
	a.message.Set("Disconnected.")
}

// ScanPorts looks for serial ports and puts the first one in the port field.
func (a *App) ScanPorts() {
	ports := machine.Ports()
	if len(ports) == 0 {
		a.message.Set("No serial port found. Check the USB cable and the CH340 driver.")
		return
	}
	a.port.Set(ports[0])
	a.message.Set("Found: " + strings.Join(ports, ", "))
}

// Jog moves the pen by dx and dy millimetres with the pen up.
func (a *App) Jog(dx, dy float64) {
	if err := a.mach.Jog(dx, dy, 3000); err != nil {
		a.report("Jog", err)
		return
	}
	a.message.Set(fmt.Sprintf("Jogged %.0f, %.0f mm.", dx, dy))
}

// SetZero makes the pen's place the page origin.
func (a *App) SetZero() {
	if err := a.mach.SetZero(); err != nil {
		a.report("Set zero", err)
		return
	}
	a.message.Set("Origin set: this point is X0 Y0, the bottom-left corner of the paper.")
}

// GoHome moves the pen back to the page origin, X0 Y0, with the pen up. Press
// it after a failed plot or a pulled cable to find the home corner again.
func (a *App) GoHome() {
	if err := a.mach.GoTo(geom.Vec{}, 3000); err != nil {
		a.report("Go home", err)
		return
	}
	a.penAt.Set(geom.Vec{})
	a.penIsDown.Set(false)
	a.message.Set("Going home to X0 Y0.")
}

// PenUp and PenDown test the servo.
func (a *App) PenUp() {
	if err := a.mach.PenUp(); err != nil {
		a.report("Pen up", err)
		return
	}
	a.penIsDown.Set(false)
	a.message.Set("Pen up.")
}

// PenDown puts the pen on the paper for a test line.
func (a *App) PenDown() {
	if err := a.mach.PenDown(); err != nil {
		a.report("Pen down", err)
		return
	}
	a.penIsDown.Set(true)
	a.message.Set("Pen down.")
}

// SendLine sends a command typed in the console.
func (a *App) SendLine() {
	line := strings.TrimSpace(a.lineInput.Peek())
	if line == "" {
		return
	}
	if err := a.mach.SendNow(line); err != nil {
		a.report("Send", err)
		return
	}
	a.lineInput.Set("")
	a.addConsole("> " + line)
}

// Plot streams the job to the plotter.
func (a *App) Plot() {
	a.mu.Lock()
	lines := append([]string(nil), a.lines...)
	a.mu.Unlock()
	if len(lines) == 0 {
		a.message.Set("Generate the G-code first.")
		return
	}
	if !a.mach.Connected() {
		a.message.Set("The plotter is not connected. Connect it, or use Simulate to watch the job.")
		a.jobStatus.Set("READY")
		return
	}
	if a.mach.Running() {
		a.message.Set("A plot is already running.")
		return
	}
	start := a.ResumeLine()
	a.resetDrawn()
	a.jobStatus.Set("PLOTTING")
	a.progress.Set(0)
	a.message.Set("Plotting from line " + strconv.Itoa(start+1) + ".")
	go a.stream(lines, start)
}

// stream sends the job and reports the progress, on its own goroutine.
func (a *App) stream(lines []string, start int) {
	total := len(lines)
	err := a.mach.Run(lines, start, func(i int) {
		a.mu.Lock()
		a.plotAt = i + 1
		var (
			v    geom.Vec
			down bool
		)
		if i < len(a.moveAt) {
			if k := a.moveAt[i]; k >= 0 && k < len(a.segs) {
				v = a.segs[k].To
				down = a.segs[k].Draw
			}
		}
		a.mu.Unlock()
		a.post(func() {
			a.penAt.Set(v)
			a.penIsDown.Set(down)
			a.progress.Set(float64(i+1) / float64(total) * 100)
		})
		if a.store != nil && a.current != 0 && (i%20 == 0) {
			_ = a.store.SetProgress(a.current, i+1, v.X, v.Y, store.StatusRunning)
		}
		a.markPlotted(i)
	})
	a.post(func() {
		switch err {
		case nil:
			a.jobStatus.Set("DONE")
			a.progress.Set(100)
			a.message.Set("The plot is finished.")
			if a.store != nil && a.current != 0 {
				_ = a.store.SetProgress(a.current, total, 0, 0, store.StatusDone)
			}
		case machine.ErrStopped:
			a.jobStatus.Set("STOPPED")
			a.message.Set("Stopped. The pen is up; press Plot to start again.")
			if a.store != nil && a.current != 0 {
				_ = a.store.SetProgress(a.current, a.ResumeLine(), 0, 0, store.StatusStopped)
			}
		default:
			a.jobStatus.Set("FAILED")
			a.message.Set("The plot stopped: " + err.Error())
			if a.store != nil && a.current != 0 {
				_ = a.store.SetProgress(a.current, a.ResumeLine(), 0, 0, store.StatusFailed)
			}
		}
	})
}

// Pause holds the plotter and waits before sending more lines.
func (a *App) Pause() {
	if err := a.mach.Pause(); err != nil {
		a.report("Pause", err)
		return
	}
	a.jobStatus.Set("PAUSED")
	a.message.Set("Paused. Press Continue to go on.")
	if a.store != nil && a.current != 0 {
		_ = a.store.SetProgress(a.current, a.ResumeLine(), 0, 0, store.StatusPaused)
	}
}

// Continue lets a paused plot go on.
func (a *App) Continue() {
	if err := a.mach.Resume(); err != nil {
		a.report("Continue", err)
		return
	}
	a.jobStatus.Set("PLOTTING")
	a.message.Set("Plotting again.")
}

// Stop ends the plot and lifts the pen.
func (a *App) Stop() {
	if err := a.mach.Stop(); err != nil {
		a.report("Stop", err)
		return
	}
	a.jobStatus.Set("STOPPED")
	a.penIsDown.Set(false)
	a.message.Set("Stopped. The pen is up.")
	if a.store != nil && a.current != 0 {
		_ = a.store.SetProgress(a.current, a.ResumeLine(), 0, 0, store.StatusStopped)
	}
}

// resetDrawn clears what the canvas shows as plotted.
func (a *App) resetDrawn() {
	a.mu.Lock()
	a.drawn = nil
	a.plotAt = 0
	a.mu.Unlock()
	a.plotted.Set(nil)
}

// markPlotted adds the move of line i of the job to the canvas when the pen
// is down, so the stroke grows as the plotter draws it.
func (a *App) markPlotted(line int) {
	a.mu.Lock()
	if line >= 0 && line < len(a.moveAt) {
		if k := a.moveAt[line]; k >= 0 && k < len(a.segs) {
			seg := a.segs[k]
			if seg.Draw {
				prev := k > 0 && a.segs[k-1].Draw
				if prev && len(a.drawn) > 0 {
					a.drawn[len(a.drawn)-1].Points = append(a.drawn[len(a.drawn)-1].Points, seg.To)
				} else {
					a.drawn = append(a.drawn, geom.Path{Points: []geom.Vec{seg.From, seg.To}})
				}
			}
		}
	}
	out := append([]geom.Path(nil), a.drawn...)
	a.mu.Unlock()
	// The plot streams on its own goroutine; the window paints on its own.
	a.post(func() { a.plotted.Set(out) })
}

// SimPlay starts or resumes the simulator.
func (a *App) SimPlay() {
	a.mu.Lock()
	s := a.sim
	a.mu.Unlock()
	if s == nil {
		a.message.Set("Generate the G-code first.")
		return
	}
	if s.Finished() {
		s.Restart()
		a.simProg.Set(0)
		a.simPlotted.Set(nil)
		a.simPen.Set(geom.Vec{})
	}
	s.Play()
	a.simPlaying.Set(true)
	if a.loop != nil {
		a.loop.Start()
	}
}

// SimPause pauses the simulator.
func (a *App) SimPause() {
	a.mu.Lock()
	s := a.sim
	a.mu.Unlock()
	if s != nil {
		s.Pause()
	}
	a.simPlaying.Set(false)
}

// SimToggle plays a paused simulator and pauses a playing one.
func (a *App) SimToggle() {
	if a.simPlaying.Peek() {
		a.SimPause()
		return
	}
	a.SimPlay()
}

// SimRestart puts the simulator back at the start.
func (a *App) SimRestart() {
	a.mu.Lock()
	s := a.sim
	a.mu.Unlock()
	if s == nil {
		a.message.Set("Generate the G-code first.")
		return
	}
	s.Restart()
	a.simPlaying.Set(false)
	a.simProg.Set(0)
	a.simPlotted.Set(nil)
	a.simPen.Set(geom.Vec{})
	a.simDown.Set(false)
	a.simClock.Set("0 s / " + gcode.Duration(s.Total()))
}

// stepSim advances the simulator by the time of a frame and shows it.
func (a *App) stepSim(dt time.Duration) bool {
	a.mu.Lock()
	s := a.sim
	a.mu.Unlock()
	if s == nil || !a.simPlaying.Peek() {
		return false
	}
	if s.Speed() != a.simSpeed.Peek() {
		s.SetSpeed(a.simSpeed.Peek())
	}
	s.Step(dt)
	a.simProg.Set(s.Progress() * 100)
	a.simPen.Set(s.Position())
	a.simDown.Set(s.PenDown())
	a.simPlotted.Set(s.Drawn())
	a.simClock.Set(fmt.Sprintf("%s / %s", gcode.Duration(s.Elapsed()), gcode.Duration(s.Total())))
	if s.Finished() {
		a.simPlaying.Set(false)
		return false
	}
	return true
}

// report shows an error from a machine action.
func (a *App) report(what string, err error) {
	a.message.Set(what + " failed: " + err.Error())
	if err == machine.ErrNotConnected {
		a.conn.Set(false)
	}
}
