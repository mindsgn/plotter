package machine

import (
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mindsgn/lyplotter/internal/geom"
	"github.com/mindsgn/lyplotter/internal/grbl"
)

// fakePort records what the app writes and answers like a GRBL board: an ok
// for every line and a status report for a poll.
type fakePort struct {
	mu      sync.Mutex
	cond    *sync.Cond
	pending []byte
	lines   []string
	closed  bool
	// delay slows each answer, so a job takes a moment to stream.
	delay time.Duration
}

func newFakePort() *fakePort {
	f := &fakePort{}
	f.cond = sync.NewCond(&f.mu)
	return f
}

func (f *fakePort) Read(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for len(f.pending) == 0 && !f.closed {
		f.cond.Wait()
	}
	if len(f.pending) == 0 {
		return 0, io.EOF
	}
	n := copy(p, f.pending)
	f.pending = f.pending[n:]
	return n, nil
}

func (f *fakePort) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return 0, errors.New("closed")
	}
	if d := f.delay; d > 0 {
		f.mu.Unlock()
		time.Sleep(d)
		f.mu.Lock()
		if f.closed {
			return 0, errors.New("closed")
		}
	}
	s := string(p)
	if strings.Contains(s, "?") {
		f.pending = append(f.pending, []byte("<Idle|WPos:0.000,0.000,0.000|FS:0,0>\n")...)
	} else if line := strings.TrimSpace(s); line != "" {
		f.lines = append(f.lines, line)
		f.pending = append(f.pending, []byte("ok\n")...)
	}
	f.cond.Broadcast()
	return len(p), nil
}

func (f *fakePort) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		f.cond.Broadcast()
	}
	return nil
}

func (f *fakePort) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.lines...)
}

func connected(t *testing.T) (*Manager, *fakePort) {
	t.Helper()
	f := newFakePort()
	m := NewWith(func(string, int) (grbl.Port, error) { return f, nil })
	if err := m.Connect("/dev/fake0", 115200); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Disconnect)
	return m, f
}

func has(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

func TestConnectAndDisconnect(t *testing.T) {
	m, _ := connected(t)
	if !m.Connected() {
		t.Fatal("not connected after Connect")
	}
	if _, ok := m.Status(); !ok {
		t.Error("no status while connected")
	}
	m.Disconnect()
	if m.Connected() {
		t.Error("still connected after Disconnect")
	}
	if err := m.Jog(1, 0, 1000); !errors.Is(err, ErrNotConnected) {
		t.Errorf("jog while disconnected: %v", err)
	}
}

func TestConnectNeedsPort(t *testing.T) {
	m := NewWith(nil)
	if err := m.Connect("", 115200); err == nil {
		t.Error("want an error without a port")
	}
}

func TestJogAndZero(t *testing.T) {
	m, f := connected(t)
	if err := m.Jog(10, -5, 2000); err != nil {
		t.Fatal(err)
	}
	got := f.got()
	for _, want := range []string{"G91", "G0 X10.00 Y-5.00 F2000", "G90"} {
		if !has(got, want) {
			t.Errorf("missing %q in %v", want, got)
		}
	}
	if err := m.SetZero(); err != nil {
		t.Fatal(err)
	}
	if got := f.got(); !has(got, "G92 X0 Y0") {
		t.Errorf("zero not set: %v", got)
	}
	if err := m.GoTo(geom.Vec{X: 1, Y: 2}, 3000); err != nil {
		t.Fatal(err)
	}
	if got := f.got(); !has(got, "G0 X1.000 Y2.000 F3000") {
		t.Errorf("goto not sent: %v", got)
	}
}

func TestPenCommands(t *testing.T) {
	m, f := connected(t)
	if err := m.PenDown(); err != nil {
		t.Fatal(err)
	}
	if err := m.PenUp(); err != nil {
		t.Fatal(err)
	}
	got := f.got()
	if !has(got, "M3 S1000") || !has(got, "M5") {
		t.Errorf("pen commands missing: %v", got)
	}
}

func TestRunStreamsEveryLine(t *testing.T) {
	m, f := connected(t)
	lines := []string{"G21", "G90", "G0 X0 Y0", "M3 S1000"}
	var seen []int
	if err := m.Run(lines, 0, func(i int) { seen = append(seen, i) }); err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(lines) {
		t.Errorf("saw %d lines, want %d", len(seen), len(lines))
	}
	if got := f.got(); len(got) != len(lines) {
		t.Errorf("port got %v", got)
	}
}

func TestRunFromLineResumes(t *testing.T) {
	m, f := connected(t)
	lines := []string{"G21", "G90", "G0 X5 Y5", "M3 S1000"}
	if err := m.Run(lines, 2, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.got(); len(got) != 2 || got[0] != "G0 X5 Y5" {
		t.Errorf("resumed with %v, want the last two lines", got)
	}
}

func TestPauseAndResume(t *testing.T) {
	m, f := connected(t)
	lines := make([]string, 60)
	for i := range lines {
		lines[i] = "G1 X1 Y1 F750"
	}
	var (
		mu   sync.Mutex
		done int
	)
	errCh := make(chan error, 1)
	f.delay = 2 * time.Millisecond
	go func() {
		errCh <- m.Run(lines, 0, func(i int) {
			mu.Lock()
			done = i + 1
			mu.Unlock()
		})
	}()
	time.Sleep(20 * time.Millisecond)
	if err := m.Pause(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	pausedAt := done
	mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	still := done
	mu.Unlock()
	if still != pausedAt {
		t.Errorf("stream went on while paused: %d then %d", pausedAt, still)
	}
	if !m.Paused() {
		t.Error("manager does not report the pause")
	}
	if err := m.Resume(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the stream did not finish after resuming")
	}
}

func TestStopEndsTheJob(t *testing.T) {
	m, f := connected(t)
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = "G1 X1 Y1 F750"
	}
	f.delay = 2 * time.Millisecond
	errCh := make(chan error, 1)
	go func() { errCh <- m.Run(lines, 0, nil) }()
	time.Sleep(20 * time.Millisecond)
	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errCh:
		if !errors.Is(err, ErrStopped) {
			t.Fatalf("run ended with %v, want ErrStopped", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the job did not stop")
	}
	if got := f.got(); !has(got, "M5") {
		t.Error("the pen was not lifted after the stop")
	}
}

func TestSecondRunRefused(t *testing.T) {
	m, f := connected(t)
	lines := make([]string, 100)
	for i := range lines {
		lines[i] = "G1 X1 Y1 F750"
	}
	f.delay = 2 * time.Millisecond
	go func() { _ = m.Run(lines, 0, nil) }()
	time.Sleep(10 * time.Millisecond)
	err := m.Run(lines, 0, nil)
	if err == nil || errors.Is(err, ErrNotConnected) {
		t.Errorf("second run: %v, want a refusal", err)
	}
	_ = m.Stop()
}
