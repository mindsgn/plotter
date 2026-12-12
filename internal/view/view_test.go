package view

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/mindsgn/plotter/internal/grbl"
	"github.com/mindsgn/plotter/internal/grbl/fakegrbl"
	"github.com/mindsgn/plotter/internal/store"
	"github.com/mindsgn/plotter/internal/workspace"
)

type harness struct {
	tt  *ui.Tester
	ws  *workspace.Workspace
	dev *fakegrbl.Device
}

func newHarness(t *testing.T, speedup float64) *harness {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	hub := fakegrbl.NewHub()
	dev := fakegrbl.NewDevice(fakegrbl.Options{Speedup: speedup, StartupDelay: 5 * time.Millisecond})
	hub.Add("demo", dev)
	ws, err := workspace.New(workspace.Config{Store: st, List: hub.List, Open: hub.Open, Ctl: grbl.Options{
		StatusInterval: 10 * time.Millisecond, ResponseTimeout: 400 * time.Millisecond, NotifyInterval: 10 * time.Millisecond,
		PresenceInterval: 20 * time.Millisecond, StopSettle: 10 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	app := &App{WS: ws, PortList: hub.List}
	tt := ui.NewTester(app.Root, 1360, 2000)
	t.Cleanup(func() { tt.Close(); ws.Close(); dev.Shutdown(); st.Close() })
	return &harness{tt, ws, dev}
}

// settle runs frames while background goroutines deliver their updates.
func (h *harness) until(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); {
		h.tt.Advance(20 * time.Millisecond)
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; texts: %q", what, h.tt.Texts())
}

func (h *harness) hasTextContaining(sub string) bool {
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func TestInitialStateShowsDisconnected(t *testing.T) {
	h := newHarness(t, 1000)
	if !h.tt.HasText("● Disconnected") {
		t.Fatalf("texts %q", h.tt.Texts())
	}
	if !h.hasTextContaining("no drawing") {
		t.Fatalf("status bar should say there is no drawing: %q", h.tt.Texts())
	}
	for _, label := range []string{"Plot", "Pause", "Stop"} {
		if _, ok := h.tt.Find(label); !ok {
			t.Errorf("missing control %q", label)
		}
	}
}

func TestGenerateShowsStatsAndGCode(t *testing.T) {
	h := newHarness(t, 1000)
	if err := h.tt.Click("Generate"); err != nil {
		t.Fatal(err)
	}
	h.until(t, "stats in the status bar", 2*time.Second, func() bool { return h.hasTextContaining("strokes") })
	if len(h.ws.Build().GCode) == 0 {
		t.Fatal("workspace has no program")
	}
	if err := h.tt.Click("G-code"); err != nil {
		t.Fatal(err)
	}
	h.tt.Advance(50 * time.Millisecond)
	if !h.tt.HasText("G21") {
		t.Fatalf("G-code tab should list the program: %q", h.tt.Texts())
	}
}

func TestConnectionBadgeFollowsTheMachineInRealTime(t *testing.T) {
	h := newHarness(t, 1000)
	h.until(t, "port auto-selected", 2*time.Second, func() bool { return !h.tt.HasText("● Connected") })
	if err := h.tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	h.until(t, "badge says Connected", 3*time.Second, func() bool { return h.tt.HasText("● Connected") })
	h.dev.Unplug()
	h.until(t, "badge says Disconnected after unplug", 3*time.Second, func() bool { return h.tt.HasText("● Disconnected") })
}

func TestPlotPauseContinueStopThroughTheUI(t *testing.T) {
	h := newHarness(t, 30)
	h.tt.Click("Connect")
	h.until(t, "connected", 3*time.Second, func() bool { return h.tt.HasText("● Connected") })
	h.tt.Click("Generate")
	h.until(t, "program", 2*time.Second, func() bool { return h.hasTextContaining("strokes") })
	h.until(t, "idle status", 2*time.Second, func() bool { return h.ws.Ctl.Snapshot().Status.State == grbl.StateIdle })

	if err := h.tt.Click("Plot"); err != nil {
		t.Fatal(err)
	}
	h.until(t, "running", 3*time.Second, func() bool {
		return h.ws.Ctl.Snapshot().Job.State == grbl.JobRunning && h.ws.Ctl.Snapshot().Job.Acked > 20
	})
	if err := h.tt.Click("Pause"); err != nil {
		t.Fatal(err)
	}
	h.until(t, "paused with a Continue button", 3*time.Second, func() bool {
		_, ok := h.tt.Find("Continue")
		return h.ws.Ctl.Snapshot().Job.State == grbl.JobPaused && ok
	})
	if err := h.tt.Click("Continue"); err != nil {
		t.Fatal(err)
	}
	h.until(t, "running again", 3*time.Second, func() bool { return h.ws.Ctl.Snapshot().Job.State == grbl.JobRunning })
	if err := h.tt.Click("Stop"); err != nil {
		t.Fatal(err)
	}
	h.until(t, "stopped, pen up", 5*time.Second, func() bool {
		return h.ws.Ctl.Snapshot().Job.State == grbl.JobIdle && !h.dev.PenDown()
	})
	h.until(t, "resume offered", 3*time.Second, func() bool { return h.hasTextContaining("Resume") })
}

func TestSimulatorPlays(t *testing.T) {
	h := newHarness(t, 1000)
	h.tt.Click("Generate")
	h.until(t, "program", 2*time.Second, func() bool { return h.hasTextContaining("strokes") })
	if err := h.tt.Click("Simulator"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.Click("Play simulation"); err != nil {
		t.Fatal(err)
	}
	h.until(t, "simulator advances", 3*time.Second, func() bool { return h.ws.Sim().Time() > 1 })
	h.tt.Click("Pause simulation")
	at := h.ws.Sim().Time()
	h.tt.Advance(200 * time.Millisecond)
	if h.ws.Sim().Time() != at {
		t.Fatal("paused simulator must not advance")
	}
	h.tt.Click("Restart simulation")
	if h.ws.Sim().Time() != 0 {
		t.Fatal("restart")
	}
}

func TestAltArrowJogsTheConnectedMachine(t *testing.T) {
	h := newHarness(t, 1000)
	h.tt.Click("Connect")
	h.until(t, "connected", 3*time.Second, func() bool { return h.tt.HasText("● Connected") })
	h.until(t, "idle", 2*time.Second, func() bool { return h.ws.Ctl.Snapshot().Status.State == grbl.StateIdle })
	h.tt.Key(ui.Alt, ui.KeyRight)
	h.until(t, "moved 10 mm right (default step)", 2*time.Second, func() bool { return h.dev.MPos().X == 10 })
	h.tt.Key(ui.Alt|ui.Shift, ui.KeyUp)
	h.until(t, "moved 100 mm up", 2*time.Second, func() bool { return h.dev.MPos().Y == 100 })
}

func TestJogShortcutIgnoredWhenDisconnected(t *testing.T) {
	h := newHarness(t, 1000)
	h.tt.Key(ui.Alt, ui.KeyRight)
	h.tt.Advance(50 * time.Millisecond)
	if h.dev.MPos().X != 0 {
		t.Fatal("must not move")
	}
}

func TestRotateButtonRefitsArtwork(t *testing.T) {
	h := newHarness(t, 1000)
	h.tt.Click("Generate")
	h.until(t, "program", 2*time.Second, func() bool { return h.hasTextContaining("strokes") })
	before := h.ws.GCodeText()
	if err := h.tt.Click("Rotate 90°"); err != nil {
		t.Fatal(err)
	}
	if h.ws.GCodeText() == before {
		t.Fatal("rotating must change the program")
	}
}

func TestMachineTabHasPenControlsAndMacros(t *testing.T) {
	h := newHarness(t, 1000)
	if err := h.tt.Click("Machine"); err != nil {
		t.Fatal(err)
	}
	h.tt.Advance(50 * time.Millisecond)
	for _, want := range []string{"Pen up", "Pen down", "Set home here", "Outline", "Unlock"} {
		if !h.tt.HasText(want) {
			t.Errorf("Machine tab misses %q: %q", want, h.tt.Texts())
		}
	}
}
