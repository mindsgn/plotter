package grbl_test

import (
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mindsgn/plotter/internal/gcode"
	"github.com/mindsgn/plotter/internal/geom"
	"github.com/mindsgn/plotter/internal/grbl"
	"github.com/mindsgn/plotter/internal/grbl/fakegrbl"
)

func waitFor(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

type rig struct {
	hub *fakegrbl.Hub
	dev *fakegrbl.Device
	c   *grbl.Controller
}

func newRig(t *testing.T, speedup float64) *rig {
	t.Helper()
	hub := fakegrbl.NewHub()
	dev := fakegrbl.NewDevice(fakegrbl.Options{Speedup: speedup, StartupDelay: 5 * time.Millisecond})
	hub.Add("fake0", dev)
	c := grbl.NewController(grbl.Options{
		Open: hub.Open, List: hub.List,
		StatusInterval: 10 * time.Millisecond, ResponseTimeout: 300 * time.Millisecond,
		ConnectTimeout: 500 * time.Millisecond, PresenceInterval: 15 * time.Millisecond,
		NotifyInterval: 10 * time.Millisecond, StopSettle: 10 * time.Millisecond,
	})
	t.Cleanup(func() { c.Close(); dev.Shutdown() })
	return &rig{hub, dev, c}
}

func (r *rig) connect(t *testing.T) {
	t.Helper()
	if err := r.c.Connect("fake0", 115200); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "connected", time.Second, func() bool { return r.c.Snapshot().Conn == grbl.Connected })
}

func testProgram() ([]geom.Polyline, []string) {
	var paths []geom.Polyline
	paths = append(paths, geom.Polyline{{X: 10, Y: 10}, {X: 90, Y: 10}, {X: 90, Y: 90}, {X: 10, Y: 90}, {X: 10, Y: 10}})
	for i := 0; i < 40; i++ {
		x := 12 + float64(i)*1.9
		paths = append(paths, geom.Polyline{{X: x, Y: 20}, {X: x + 1, Y: 60}, {X: x, Y: 80}})
	}
	layers := []geom.Layer{{Name: "ink", Pen: 1, Visible: true, Paths: paths}}
	return paths, gcode.Clean(gcode.Generate(layers, gcode.Default()))
}

func TestConnectDisconnectAndStatus(t *testing.T) {
	r := newRig(t, 1000)
	if s := r.c.Snapshot(); s.Conn != grbl.Disconnected || s.Status.State != grbl.StateDisconnected {
		t.Fatalf("initial %+v", s)
	}
	r.connect(t)
	waitFor(t, "idle", time.Second, func() bool { return r.c.Snapshot().Status.State == grbl.StateIdle })
	if err := r.c.Connect("fake0", 115200); err != grbl.ErrBusy {
		t.Fatalf("second connect: %v", err)
	}
	r.c.Disconnect()
	if s := r.c.Snapshot(); s.Conn != grbl.Disconnected {
		t.Fatalf("after disconnect: %+v", s)
	}
}

func TestConnectMissingPort(t *testing.T) {
	r := newRig(t, 1000)
	if err := r.c.Connect("nope", 115200); err == nil {
		t.Fatal("expected error")
	}
	if s := r.c.Snapshot(); s.Conn != grbl.Disconnected || s.Reason == "" {
		t.Fatalf("%+v", s)
	}
}

func TestRealtimeDetectsUnplugBothWays(t *testing.T) {
	// 1. the cable drops: the read fails at once
	r := newRig(t, 1000)
	r.connect(t)
	r.dev.Unplug()
	waitFor(t, "disconnect on cable drop", time.Second, func() bool { return r.c.Snapshot().Conn == grbl.Disconnected })

	// 2. the port vanishes from the system list
	r2 := newRig(t, 1000)
	r2.connect(t)
	r2.hub.Remove("fake0")
	waitFor(t, "disconnect on port removal", time.Second, func() bool { return r2.c.Snapshot().Conn == grbl.Disconnected })
	if !strings.Contains(r2.c.Snapshot().Reason, "unplug") && r2.c.Snapshot().Reason == "" {
		t.Fatalf("reason %q", r2.c.Snapshot().Reason)
	}
}

type silent struct{ closed chan struct{} }

func (s silent) Read(b []byte) (int, error)  { <-s.closed; return 0, io.EOF }
func (s silent) Write(b []byte) (int, error) { return len(b), nil }
func (s silent) Close() error {
	select {
	case <-s.closed:
	default:
		close(s.closed)
	}
	return nil
}

func TestSilentDeviceTimesOut(t *testing.T) {
	c := grbl.NewController(grbl.Options{
		Open:           func(string, int) (grbl.Port, error) { return silent{make(chan struct{})}, nil },
		StatusInterval: 10 * time.Millisecond, ConnectTimeout: 100 * time.Millisecond, NotifyInterval: 10 * time.Millisecond,
	})
	defer c.Close()
	if err := c.Connect("x", 115200); err != nil {
		t.Fatal(err)
	}
	if c.Snapshot().Conn != grbl.Connecting {
		t.Fatal("should be Connecting until the first report")
	}
	waitFor(t, "connect timeout", time.Second, func() bool { return c.Snapshot().Conn == grbl.Disconnected })
	if !strings.Contains(c.Snapshot().Reason, "no response") {
		t.Fatalf("reason %q", c.Snapshot().Reason)
	}
}

func TestJogAndSetHome(t *testing.T) {
	r := newRig(t, 1000)
	r.connect(t)
	if err := r.c.Jog(7, 3, 1000); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "jog applied", time.Second, func() bool { return r.dev.MPos() == (geom.Point{X: 7, Y: 3}) })
	r.c.SetHome()
	waitFor(t, "WPos 0,0 after set home", time.Second, func() bool {
		s := r.c.Snapshot()
		return s.WPos == (geom.Point{}) && r.dev.WPos() == (geom.Point{})
	})
	r.c.Jog(5, 5, 1000)
	waitFor(t, "WPos 5,5", time.Second, func() bool { return r.c.Snapshot().WPos == (geom.Point{X: 5, Y: 5}) })
}

func TestSendRequiresConnection(t *testing.T) {
	r := newRig(t, 1000)
	if err := r.c.Send("M5"); err != grbl.ErrNotConnected {
		t.Fatalf("%v", err)
	}
	if err := r.c.StartJob([]string{"M5"}, 0); err != grbl.ErrNotConnected {
		t.Fatalf("%v", err)
	}
}

func TestFullJobDrawsExactlyTheInput(t *testing.T) {
	r := newRig(t, 2000)
	r.connect(t)
	waitFor(t, "idle", time.Second, func() bool { return r.c.Snapshot().Status.State == grbl.StateIdle })
	paths, lines := testProgram()
	if err := r.c.StartJob(lines, 0); err != nil {
		t.Fatal(err)
	}
	if err := r.c.Send("M3"); err != grbl.ErrJobActive {
		t.Fatalf("manual commands must be refused during a job: %v", err)
	}
	waitFor(t, "job done", 10*time.Second, func() bool { return r.c.Snapshot().Job.State == grbl.JobDone })
	s := r.c.Snapshot()
	if s.Job.Acked != len(lines) || s.Job.Total != len(lines) {
		t.Fatalf("job %+v, lines %d", s.Job, len(lines))
	}
	got := r.dev.Strokes()
	if len(got) != len(paths) {
		t.Fatalf("machine drew %d strokes, want %d", len(got), len(paths))
	}
	for i := range paths {
		if len(got[i]) != len(paths[i]) {
			t.Fatalf("stroke %d has %d points, want %d", i, len(got[i]), len(paths[i]))
		}
		for j := range paths[i] {
			if got[i][j].Dist(paths[i][j]) > 1e-3 {
				t.Fatalf("stroke %d point %d: %v want %v", i, j, got[i][j], paths[i][j])
			}
		}
	}
	if r.dev.PenDown() {
		t.Fatal("pen left down")
	}
	rec := r.dev.Received()
	if len(rec) < len(lines) {
		t.Fatalf("device received %d lines, want at least %d", len(rec), len(lines))
	}
}

func TestPauseContinue(t *testing.T) {
	r := newRig(t, 25)
	r.connect(t)
	waitFor(t, "idle", time.Second, func() bool { return r.c.Snapshot().Status.State == grbl.StateIdle })
	_, lines := testProgram()
	if err := r.c.StartJob(lines, 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "some progress", 5*time.Second, func() bool { return r.c.Snapshot().Job.Acked > 15 })
	if err := r.c.Pause(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "hold", time.Second, func() bool { return r.dev.Hold() })
	time.Sleep(60 * time.Millisecond)
	a := r.c.Snapshot().Job.Acked
	p1 := r.dev.MPos()
	time.Sleep(150 * time.Millisecond)
	if s := r.c.Snapshot(); s.Job.State != grbl.JobPaused || s.Job.Acked != a || r.dev.MPos() != p1 {
		t.Fatalf("not frozen while paused: %+v pos %v->%v", s.Job, p1, r.dev.MPos())
	}
	waitFor(t, "status shows Hold", time.Second, func() bool { return r.c.Snapshot().Status.State == grbl.StateHold })
	if err := r.c.Continue(); err != nil {
		t.Fatal(err)
	}
	r.dev.SetSpeedup(3000)
	waitFor(t, "job done", 20*time.Second, func() bool { return r.c.Snapshot().Job.State == grbl.JobDone })
	if err := r.c.Pause(); err != grbl.ErrNoJob {
		t.Fatalf("pause without a job: %v", err)
	}
}

func TestStopLiftsPenAndJobCanResume(t *testing.T) {
	r := newRig(t, 25)
	r.connect(t)
	waitFor(t, "idle", time.Second, func() bool { return r.c.Snapshot().Status.State == grbl.StateIdle })
	paths, lines := testProgram()
	r.c.StartJob(lines, 0)
	waitFor(t, "mid job with pen down", 10*time.Second, func() bool {
		return r.c.Snapshot().Job.Acked > 30 && r.dev.PenDown()
	})
	if err := r.c.Stop(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "stopped", 5*time.Second, func() bool {
		s := r.c.Snapshot()
		return s.Job.State == grbl.JobIdle && !r.dev.PenDown() && !r.dev.Busy() && s.Status.State == grbl.StateIdle
	})
	s := r.c.Snapshot()
	if s.Job.Acked <= 0 || s.Job.Acked >= s.Job.Total {
		t.Fatalf("progress should be kept for resuming: %+v", s.Job)
	}

	// GRBL acknowledges lines when queued, so find where the pen really stopped.
	from := gcode.Parse(lines, 3000).LocateLine(s.WPos, s.Job.Acked, 40)
	resume := gcode.ResumeLines(lines, from, 3000)
	r.dev.SetSpeedup(3000)
	if err := r.c.StartJob(resume, 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed job done", 10*time.Second, func() bool { return r.c.Snapshot().Job.State == grbl.JobDone })

	drawn := r.dev.Strokes()
	for i, p := range paths {
		for j, v := range p {
			found := false
			for _, st := range drawn {
				for _, q := range st {
					if q.Dist(v) < 1e-3 {
						found = true
					}
				}
			}
			if !found {
				t.Fatalf("stroke %d vertex %d %v was never drawn after resume", i, j, v)
			}
		}
	}
	if r.dev.PenDown() {
		t.Fatal("pen left down")
	}
}

func TestErrorFailsJobAndStopsMachine(t *testing.T) {
	r := newRig(t, 1000)
	r.connect(t)
	waitFor(t, "idle", time.Second, func() bool { return r.c.Snapshot().Status.State == grbl.StateIdle })
	lines := []string{"G21", "G90", "M3 S1000", "G1 X10 Y10 F500", "G2 X1 Y1", "G1 X20 Y20", "M5"}
	r.c.StartJob(lines, 0)
	waitFor(t, "job failed", 3*time.Second, func() bool { return r.c.Snapshot().Job.State == grbl.JobFailed })
	j := r.c.Snapshot().Job
	if !strings.Contains(j.Err, "error:20") || !strings.Contains(j.Err, "line 5") {
		t.Fatalf("error text %q", j.Err)
	}
	waitFor(t, "pen lifted after failure", 3*time.Second, func() bool { return !r.dev.PenDown() })
}

func TestAlarmFailsJob(t *testing.T) {
	r := newRig(t, 5)
	r.connect(t)
	waitFor(t, "idle", time.Second, func() bool { return r.c.Snapshot().Status.State == grbl.StateIdle })
	_, lines := testProgram()
	r.c.StartJob(lines, 0)
	waitFor(t, "running", 5*time.Second, func() bool { return r.c.Snapshot().Job.Acked > 5 })
	r.dev.SetAlarm(1)
	waitFor(t, "failed by alarm", 3*time.Second, func() bool { return r.c.Snapshot().Job.State == grbl.JobFailed })
	if r.c.Snapshot().Job.Err == "" {
		t.Fatal("alarm text expected")
	}
}

func TestUnplugDuringJobFailsIt(t *testing.T) {
	r := newRig(t, 5)
	r.connect(t)
	waitFor(t, "idle", time.Second, func() bool { return r.c.Snapshot().Status.State == grbl.StateIdle })
	_, lines := testProgram()
	r.c.StartJob(lines, 0)
	waitFor(t, "running", 5*time.Second, func() bool { return r.c.Snapshot().Job.Acked > 5 })
	r.hub.Remove("fake0")
	waitFor(t, "disconnected", 2*time.Second, func() bool { return r.c.Snapshot().Conn == grbl.Disconnected })
	if s := r.c.Snapshot(); s.Job.State != grbl.JobFailed || s.Job.Acked == 0 {
		t.Fatalf("job should be failed with progress kept: %+v", s.Job)
	}
}

func TestSubscribeDeliversSnapshots(t *testing.T) {
	r := newRig(t, 1000)
	got := make(chan grbl.Snapshot, 64)
	r.c.Subscribe(func(s grbl.Snapshot) {
		select {
		case got <- s:
		default:
		}
	})
	r.connect(t)
	deadline := time.After(2 * time.Second)
	for {
		select {
		case s := <-got:
			if s.Conn == grbl.Connected {
				return
			}
		case <-deadline:
			t.Fatal("no Connected snapshot delivered")
		}
	}
}

func TestProgramPauseM0WaitsForContinue(t *testing.T) {
	r := newRig(t, 1000)
	r.connect(t)
	waitFor(t, "idle", time.Second, func() bool { return r.c.Snapshot().Status.State == grbl.StateIdle })
	lines := []string{"G21", "G90", "M3 S1000", "G1 X10 Y0 F1000", "M5", "M0", "M3 S1000", "G1 X20 Y0 F1000", "M5"}
	if err := r.c.StartJob(lines, 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "paused by M0", 3*time.Second, func() bool {
		j := r.c.Snapshot().Job
		return j.State == grbl.JobPaused && j.ProgramPause
	})
	if len(r.dev.Strokes()) != 1 {
		t.Fatalf("only the first stroke before the pause: %d", len(r.dev.Strokes()))
	}
	if err := r.c.Continue(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "done", 3*time.Second, func() bool { return r.c.Snapshot().Job.State == grbl.JobDone })
	if len(r.dev.Strokes()) != 2 {
		t.Fatalf("strokes %d", len(r.dev.Strokes()))
	}
}

func TestOverrideBytesDoNotCorruptTheLineStream(t *testing.T) {
	r := newRig(t, 1000)
	r.connect(t)
	waitFor(t, "idle", time.Second, func() bool { return r.c.Snapshot().Status.State == grbl.StateIdle })
	for _, b := range []byte{grbl.OverrideFeedPlus, grbl.OverrideFeedMinus, grbl.OverrideFeedReset} {
		if err := r.c.Override(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.c.Send("M3 S1000"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "pen down", time.Second, func() bool { return r.dev.PenDown() })
	for _, l := range r.dev.Received() {
		if l != "M3 S1000" {
			t.Fatalf("unexpected line %q reached the controller", l)
		}
	}
}

// scripted is a Port the test controls byte by byte.
type scripted struct {
	in     chan string
	mu     sync.Mutex
	writes []string
	closed chan struct{}
}

func newScripted() *scripted {
	return &scripted{in: make(chan string, 64), closed: make(chan struct{})}
}
func (s *scripted) Read(b []byte) (int, error) {
	select {
	case v := <-s.in:
		return copy(b, v), nil
	case <-s.closed:
		return 0, io.EOF
	}
}
func (s *scripted) Write(b []byte) (int, error) {
	s.mu.Lock()
	s.writes = append(s.writes, string(b))
	s.mu.Unlock()
	return len(b), nil
}
func (s *scripted) Close() error {
	select {
	case <-s.closed:
	default:
		close(s.closed)
	}
	return nil
}
func (s *scripted) jobLinesWritten() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, w := range s.writes {
		if len(w) == 1 { // realtime status polls
			continue
		}
		n += strings.Count(w, "\n")
	}
	return n
}

// A manual command's ok that arrives after the job started must not be taken
// as the answer to a job line (it would free buffer space GRBL does not have).
func TestLateManualOKIsNotCountedAsJobAck(t *testing.T) {
	p := newScripted()
	c := grbl.NewController(grbl.Options{Open: func(string, int) (grbl.Port, error) { return p, nil },
		StatusInterval: time.Hour, NotifyInterval: 10 * time.Millisecond, BufferSize: 30})
	defer c.Close()
	c.Connect("x", 115200)
	p.in <- "<Idle|MPos:0.000,0.000,0.000>\r\n"
	waitFor(t, "idle", time.Second, func() bool { return c.Snapshot().Status.State == grbl.StateIdle })

	if err := c.Send("G4 P0"); err != nil { // manual command, answer still in flight
		t.Fatal(err)
	}
	lines := []string{"G1 X10 Y10 F100", "G1 X20 Y20", "G1 X30 Y30", "G1 X40 Y40"} // 16/11/11/11 bytes: two fit in 30
	// job starts while the manual ok is outstanding
	c.StartJob(lines, 0)
	waitFor(t, "first lines written", time.Second, func() bool { return p.jobLinesWritten() >= 2 })
	before := p.jobLinesWritten() // manual line + 1 job line (16 bytes) + 1 job line (11) = 3
	p.in <- "ok\r\n"              // the manual command's answer
	time.Sleep(60 * time.Millisecond)
	if got := p.jobLinesWritten(); got != before {
		t.Fatalf("the manual ok freed job buffer space: %d -> %d lines written", before, got)
	}
	p.in <- "ok\r\n" // first real job ack
	waitFor(t, "next line released", time.Second, func() bool { return p.jobLinesWritten() > before })
}
