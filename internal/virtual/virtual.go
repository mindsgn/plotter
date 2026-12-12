// Package virtual is a plotter that is not there: a serial port that answers
// like GRBL, so the app and the tests can stream a job with no hardware. Set
// LYPLOTTER_VIRTUAL=1 to use it.
package virtual

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mindsgn/lyplotter/internal/geom"
)

// Plotter is a fake GRBL board: it says ok for every line, reports a status
// for every poll, and moves its pen as the G-code tells it.
type Plotter struct {
	mu      sync.Mutex
	cond    *sync.Cond
	pending []byte
	closed  bool
	lines   []string
	delay   time.Duration
	state   string
	pos     geom.Vec
}

// New returns a plotter ready to accept a job.
func New() *Plotter {
	p := &Plotter{state: "Idle"}
	p.cond = sync.NewCond(&p.mu)
	return p
}

// SetDelay makes every answer wait, to play a job at a readable speed.
func (p *Plotter) SetDelay(d time.Duration) {
	p.mu.Lock()
	p.delay = d
	p.mu.Unlock()
}

// Sent returns the lines the plotter was given.
func (p *Plotter) Sent() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.lines...)
}

// Position returns where the virtual pen is.
func (p *Plotter) Position() geom.Vec {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pos
}

// Read returns the fake board's replies.
func (p *Plotter) Read(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.pending) == 0 && !p.closed {
		p.cond.Wait()
	}
	if len(p.pending) == 0 {
		return 0, errClosed
	}
	n := copy(b, p.pending)
	p.pending = p.pending[n:]
	return n, nil
}

// Write takes a line, or a control byte, and answers it.
func (p *Plotter) Write(b []byte) (int, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0, errClosed
	}
	delay := p.delay
	p.mu.Unlock()

	if delay > 0 {
		time.Sleep(delay)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range b {
		switch c {
		case '?':
			p.report()
		case '!':
			p.state = "Hold"
			p.report()
		case '~':
			p.state = "Run"
			p.report()
		case 0x18:
			p.state = "Idle"
			p.pos = geom.Vec{}
			p.pending = append(p.pending, []byte("\r\nGrbl 1.1h ['$' for help]\r\n")...)
		}
	}
	line := strings.TrimSpace(string(b))
	if line != "" && !strings.ContainsAny(line, "?~!") && !containsReset(b) {
		p.lines = append(p.lines, line)
		p.move(line)
		p.pending = append(p.pending, []byte("ok\r\n")...)
	}
	p.cond.Broadcast()
	return len(b), nil
}

// containsReset reports whether a write holds the soft reset byte.
func containsReset(b []byte) bool {
	for _, c := range b {
		if c == 0x18 {
			return true
		}
	}
	return false
}

// report queues a status report.
func (p *Plotter) report() {
	s := "<" + p.state + "|WPos:" + f(p.pos.X) + "," + f(p.pos.Y) + ",0.000|FS:0,0>\r\n"
	p.pending = append(p.pending, []byte(s)...)
}

// move follows the moves of a line, so the status shows where the pen is.
func (p *Plotter) move(line string) {
	up := strings.ToUpper(line)
	if !strings.HasPrefix(up, "G0") && !strings.HasPrefix(up, "G1") {
		return
	}
	for _, field := range strings.Fields(up) {
		if len(field) < 2 {
			continue
		}
		v, err := strconv.ParseFloat(field[1:], 64)
		if err != nil {
			continue
		}
		switch field[0] {
		case 'X':
			p.pos.X = v
		case 'Y':
			p.pos.Y = v
		}
	}
}

// Close closes the fake port, as pulling the cable does.
func (p *Plotter) Close() error {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.cond.Broadcast()
	return nil
}

// Disconnect closes the port a second time, so the app sees the cable go.
func (p *Plotter) Disconnect() { _ = p.Close() }

func f(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }

type closedErr struct{}

func (closedErr) Error() string { return "virtual: the port is closed" }

var errClosed = closedErr{}
