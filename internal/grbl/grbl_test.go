package grbl

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mindsgn/lyplotter/internal/geom"
)

// fakeGRBL is a port that answers like a GRBL board: it says ok for every
// line, reports status when asked, and remembers what it was told.
type fakeGRBL struct {
	mu      sync.Mutex
	cond    *sync.Cond
	pending []byte
	lines   []string
	closed  bool
	state   string
	pos     geom.Vec
	// noAck makes the fake swallow lines, as a dead board does.
	noAck bool
}

func newFake() *fakeGRBL {
	f := &fakeGRBL{state: "Idle"}
	f.cond = sync.NewCond(&f.mu)
	return f
}

func (f *fakeGRBL) Read(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for len(f.pending) == 0 && !f.closed {
		f.cond.Wait()
	}
	if len(f.pending) == 0 {
		return 0, errors.New("closed")
	}
	n := copy(p, f.pending)
	f.pending = f.pending[n:]
	return n, nil
}

func (f *fakeGRBL) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return 0, errors.New("closed")
	}
	for _, b := range p {
		switch b {
		case '?':
			f.pending = append(f.pending, []byte("<"+f.state+"|WPos:1.500,2.500,0.000|FS:0,0>\n")...)
		case '!':
			f.state = "Hold"
			f.pending = append(f.pending, []byte("<Hold|WPos:1.500,2.500,0.000|FS:0,0>\nok\n")...)
		case '~':
			f.state = "Run"
			f.pending = append(f.pending, []byte("<Run|WPos:1.500,2.500,0.000|FS:750,0>\nok\n")...)
		case '\n':
		default:
			// Part of a line; collected below.
		}
	}
	if line := strings.TrimSpace(string(p)); line != "" && !strings.ContainsAny(line, "?") {
		f.lines = append(f.lines, line)
		if !f.noAck {
			f.pending = append(f.pending, []byte("ok\n")...)
		}
	}
	f.cond.Broadcast()
	return len(p), nil
}

func (f *fakeGRBL) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	f.cond.Broadcast()
	return nil
}

func (f *fakeGRBL) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.lines...)
}

func TestParseStatus(t *testing.T) {
	cases := []struct {
		line string
		st   State
		x    float64
	}{
		{"<Idle|MPos:0.000,0.000,0.000|FS:0,0>", Idle, 0},
		{"<Run|WPos:12.500,7.250,0.000|FS:750,0>", Run, 12.5},
		{"<Hold|MPos:1,2,3>", Hold, 1},
		{"<Alarm|MPos:0,0,0>", Alarm, 0},
	}
	for _, c := range cases {
		st, ok := ParseStatus(c.line)
		if !ok {
			t.Errorf("%q not read", c.line)
			continue
		}
		if st.State != c.st || st.Work.X != c.x {
			t.Errorf("%q read as %+v", c.line, st)
		}
	}
	if _, ok := ParseStatus("ok"); ok {
		t.Error("ok read as a status")
	}
	if _, ok := ParseStatus("<Idle|FS:0,0>"); !ok {
		t.Error("a report with no position should still read")
	}
}

func TestSendWaitsForOks(t *testing.T) {
	f := newFake()
	l := New(f)
	defer l.Close()
	// Many short lines: the buffer fills and the sender waits for oks.
	for i := 0; i < 40; i++ {
		if err := l.Send("G1 X1 Y1 F750"); err != nil {
			t.Fatalf("line %d: %v", i, err)
		}
	}
	if got := len(f.got()); got != 40 {
		t.Errorf("board got %d lines, want 40", got)
	}
	if l.Pending() > BufferSize {
		t.Errorf("%d bytes pending, more than the buffer", l.Pending())
	}
}

func TestStatusAndPoll(t *testing.T) {
	f := newFake()
	l := New(f)
	defer l.Close()
	if err := l.Poll(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if st, ok := l.Status(); ok && st.Work.X == 1.5 && st.Work.Y == 2.5 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	st, ok := l.Status()
	t.Fatalf("status %+v ok=%v, want the fake's position", st, ok)
}

func TestRealtimeBytes(t *testing.T) {
	f := newFake()
	l := New(f)
	defer l.Close()
	if err := l.Realtime('!'); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if st, ok := l.Status(); ok && st.State == Hold {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("state did not become Hold")
}

func TestClosedLinkRefusesLines(t *testing.T) {
	f := newFake()
	l := New(f)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := l.Send("G0 X0 Y0"); !errors.Is(err, ErrClosed) {
		t.Errorf("send after close: %v, want ErrClosed", err)
	}
	if err := l.Realtime('?'); !errors.Is(err, ErrClosed) {
		t.Errorf("realtime after close: %v", err)
	}
	if _, err := l.Closed(); err == nil {
		t.Log("closed without an error is fine after a clean close")
	}
}

func TestFormat(t *testing.T) {
	if got := Format("G0", geom.Vec{X: 1.5, Y: 2}); got != "G0 X1.500 Y2.000" {
		t.Errorf("format %q", got)
	}
	if Idle.Busy() || !Run.Busy() {
		t.Error("busy states wrong")
	}
}
