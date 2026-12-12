// Package grbl talks to a GRBL controller over a serial port: it connects,
// reads status reports, and sends G-code lines while keeping the controller's
// receive buffer full, the way Universal G-Code Sender does.
package grbl

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mindsgn/lyplotter/internal/geom"
	"go.bug.st/serial"
)

// BufferSize is the size of GRBL's receive buffer in bytes. A sender may have
// this many bytes of lines waiting for an "ok" and no more.
const BufferSize = 128

// ErrClosed is returned when the link is closed or the cable is pulled.
var ErrClosed = errors.New("grbl: not connected")

// Port is an open serial connection: the parts of a serial port the protocol
// needs. Tests use a fake one.
type Port interface {
	io.ReadWriteCloser
}

// State is what the controller is doing.
type State string

// The states GRBL reports in its status lines.
const (
	Idle      State = "Idle"
	Run       State = "Run"
	Jog       State = "Jog"
	Hold      State = "Hold"
	Door      State = "Door"
	Home      State = "Home"
	Alarm     State = "Alarm"
	Check     State = "Check"
	Sleep     State = "Sleep"
	Unknown   State = ""
	Connected State = "Connected"
)

// Busy reports whether the controller is moving.
func (s State) Busy() bool { return s == Run || s == Jog || s == Home }

// Status is one status report from the controller.
type Status struct {
	State   State
	Work    geom.Vec
	Machine geom.Vec
	Feed    float64
	HasPos  bool
}

// ParseStatus reads a report such as
// "<Idle|MPos:0.000,0.000,0.000|FS:0,0>". It returns false for other lines.
func ParseStatus(line string) (Status, bool) {
	line = strings.TrimSpace(line)
	if len(line) < 2 || line[0] != '<' || line[len(line)-1] != '>' {
		return Status{}, false
	}
	st := Status{}
	for i, field := range strings.Split(line[1:len(line)-1], "|") {
		if i == 0 {
			st.State = State(field)
			continue
		}
		key, value, ok := strings.Cut(field, ":")
		if !ok {
			continue
		}
		switch key {
		case "WPos":
			if v, ok := parseXY(value); ok {
				st.Work, st.HasPos = v, true
			}
		case "MPos":
			if v, ok := parseXY(value); ok {
				st.Machine = v
				if !st.HasPos {
					st.Work = v
				}
			}
		case "FS":
			if f, _, ok := strings.Cut(value, ","); ok {
				if v, err := strconv.ParseFloat(f, 64); err == nil {
					st.Feed = v
				}
			}
		}
	}
	if st.State == "" {
		st.State = Unknown
	}
	return st, true
}

func parseXY(s string) (geom.Vec, bool) {
	parts := strings.Split(s, ",")
	if len(parts) < 2 {
		return geom.Vec{}, false
	}
	x, err1 := strconv.ParseFloat(parts[0], 64)
	y, err2 := strconv.ParseFloat(parts[1], 64)
	if err1 != nil || err2 != nil {
		return geom.Vec{}, false
	}
	return geom.Vec{X: x, Y: y}, true
}

// Link is a connection to a GRBL controller. One goroutine reads the port; the
// sending side waits for the controller's oks.
type Link struct {
	port Port
	br   *bufio.Reader

	mu   sync.Mutex
	cond *sync.Cond
	// queue holds the byte length of each line waiting for an ok.
	queue  []int
	buf    int
	bufMax int
	status Status
	closed bool
	err    error
	// Version is the firmware's greeting, as "1.1h".
	Version string
}

// New wraps an open port and starts reading it.
func New(p Port) *Link {
	l := &Link{port: p, br: bufio.NewReader(p), bufMax: BufferSize}
	l.cond = sync.NewCond(&l.mu)
	go l.read()
	return l
}

// OpenPort opens a serial port at a baud rate.
func OpenPort(name string, baud int) (Port, error) {
	if baud <= 0 {
		baud = 115200
	}
	p, err := serial.Open(name, &serial.Mode{BaudRate: baud})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// Ports lists the serial ports the computer has.
func Ports() []string {
	list, err := serial.GetPortsList()
	if err != nil || list == nil {
		return nil
	}
	return list
}

// read reads the controller's replies until the port closes.
func (l *Link) read() {
	for {
		line, err := l.br.ReadString('\n')
		if line != "" {
			l.handle(strings.TrimSpace(line))
		}
		if err != nil {
			l.fail(err)
			return
		}
	}
}

// handle acts on one line from the controller.
func (l *Link) handle(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if line == "" {
		return
	}
	switch {
	case strings.HasPrefix(line, "<"):
		if st, ok := ParseStatus(line); ok {
			l.status = st
		}
	case line == "ok" || strings.HasPrefix(line, "error") || strings.HasPrefix(line, "ALARM"):
		if line != "ok" {
			if strings.HasPrefix(line, "ALARM") {
				l.status.State = Alarm
			}
			// An error still frees the line from the buffer.
		}
		if len(l.queue) > 0 {
			l.buf -= l.queue[0]
			l.queue = l.queue[1:]
			if l.buf < 0 {
				l.buf = 0
			}
		}
	case strings.HasPrefix(line, "Grbl"):
		if fields := strings.Fields(line); len(fields) >= 2 {
			l.Version = fields[1]
		}
		l.status.State = Connected
	case strings.HasPrefix(line, "["):
		// A settings line from $$; nothing to do.
	default:
		// "welcome", "Starting stream", and other notes.
	}
	l.cond.Broadcast()
}

// fail closes the link after a read or write error.
func (l *Link) fail(err error) {
	l.mu.Lock()
	if l.err == nil {
		l.err = err
	}
	l.closed = true
	l.mu.Unlock()
	l.cond.Broadcast()
	_ = l.port.Close()
}

// Send writes one G-code line and waits for room in the controller's buffer.
// It returns once the line is written, not when it is drawn; the caller sends
// the next line and so on, and the buffer keeps the machine moving.
func (l *Link) Send(line string) error {
	if strings.TrimSpace(line) == "" {
		return nil
	}
	line = strings.TrimSpace(line)
	n := len(line) + 1
	l.mu.Lock()
	for !l.closed && l.buf+n > l.bufMax && len(l.queue) > 0 {
		l.cond.Wait()
	}
	if l.closed {
		err := l.err
		l.mu.Unlock()
		if err == nil {
			err = ErrClosed
		}
		return err
	}
	l.queue = append(l.queue, n)
	l.buf += n
	l.mu.Unlock()
	if _, err := l.port.Write([]byte(line + "\n")); err != nil {
		l.fail(err)
		return err
	}
	return nil
}

// SendNow writes a line without waiting for room, for a command the user typed
// in the console.
func (l *Link) SendNow(line string) error {
	l.mu.Lock()
	closed := l.closed
	l.mu.Unlock()
	if closed {
		return ErrClosed
	}
	_, err := l.port.Write([]byte(strings.TrimSpace(line) + "\n"))
	if err != nil {
		l.fail(err)
	}
	return err
}

// Realtime writes a control byte: '!' to hold, '~' to resume, 0x18 to reset.
func (l *Link) Realtime(b byte) error {
	l.mu.Lock()
	closed := l.closed
	l.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if _, err := l.port.Write([]byte{b}); err != nil {
		l.fail(err)
		return err
	}
	return nil
}

// Poll asks for a status report. GRBL answers at once, before other lines.
func (l *Link) Poll() error { return l.Realtime('?') }

// Status returns the last status report and whether there was one.
func (l *Link) Status() (Status, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.status.State == "" {
		return l.status, false
	}
	return l.status, true
}

// Pending returns how many bytes of sent lines still wait for an ok.
func (l *Link) Pending() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf
}

// Closed reports whether the link is down, and why.
func (l *Link) Closed() (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed, l.err
}

// Close shuts the port and stops the reader.
func (l *Link) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	l.mu.Unlock()
	l.cond.Broadcast()
	err := l.port.Close()
	return err
}

// WaitIdle waits until the controller has taken every line and stopped
// moving, or the timeout passes.
func (l *Link) WaitIdle(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if closed, _ := l.Closed(); closed {
			return false
		}
		_ = l.Poll()
		st, ok := l.Status()
		if ok && l.Pending() == 0 && !st.State.Busy() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// Format moves formats a command that goes to position v.
func Format(cmd string, v geom.Vec) string {
	return fmt.Sprintf("%s X%.3f Y%.3f", cmd, v.X, v.Y)
}
