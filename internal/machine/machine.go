// Package machine drives the plotter: it connects to GRBL, polls the status,
// jogs and zeroes the pen, and streams a job with pause, resume and stop.
package machine

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mindsgn/lyplotter/internal/geom"
	"github.com/mindsgn/lyplotter/internal/grbl"
)

// Errors the interface shows to the user.
var (
	ErrNotConnected = errors.New("machine: the plotter is not connected")
	ErrStopped      = errors.New("machine: the plot was stopped")
)

// Dialer opens a port. Tests give a fake one.
type Dialer func(name string, baud int) (grbl.Port, error)

// Manager owns the serial link and the job being plotted.
type Manager struct {
	dial Dialer

	mu        sync.Mutex
	link      *grbl.Link
	connected bool
	status    grbl.Status
	port      string
	baud      int
	paused    bool
	running   bool
	cancel    chan struct{}
	stopPoll  chan struct{}

	onStatus func(grbl.Status)
	onConn   func(bool)
	onLog    func(dir, line string)
}

// New returns a manager that opens real serial ports.
func New() *Manager {
	return &Manager{dial: grbl.OpenPort}
}

// NewWith returns a manager that opens ports with dial, for tests.
func NewWith(dial Dialer) *Manager {
	if dial == nil {
		dial = grbl.OpenPort
	}
	return &Manager{dial: dial}
}

// OnStatus sets the function that runs when the controller reports a new
// state. It runs on the polling goroutine.
func (m *Manager) OnStatus(fn func(grbl.Status)) {
	m.mu.Lock()
	m.onStatus = fn
	m.mu.Unlock()
}

// OnConnection sets the function that runs when the plotter connects or
// disconnects, so the window shows a pulled cable at once.
func (m *Manager) OnConnection(fn func(bool)) {
	m.mu.Lock()
	m.onConn = fn
	m.mu.Unlock()
}

// OnLog sets the function that runs for every line the console shows.
func (m *Manager) OnLog(fn func(dir, line string)) {
	m.mu.Lock()
	m.onLog = fn
	m.mu.Unlock()
}

func (m *Manager) log(dir, line string) {
	m.mu.Lock()
	fn := m.onLog
	m.mu.Unlock()
	if fn != nil {
		fn(dir, line)
	}
}

// Ports lists the serial ports on the computer.
func Ports() []string { return grbl.Ports() }

// Connect opens the port and starts polling the status. It is safe to call
// when already connected to the same port.
func (m *Manager) Connect(port string, baud int) error {
	if strings.TrimSpace(port) == "" {
		return errors.New("machine: choose a serial port first")
	}
	m.mu.Lock()
	if m.connected && m.port == port && m.baud == baud {
		m.mu.Unlock()
		return nil
	}
	dial := m.dial
	m.mu.Unlock()
	m.Disconnect()

	p, err := dial(port, baud)
	if err != nil {
		return fmt.Errorf("machine: cannot open %s: %w", port, err)
	}
	link := grbl.New(p)

	m.mu.Lock()
	m.link, m.connected, m.port, m.baud = link, true, port, baud
	m.status = grbl.Status{State: grbl.Idle}
	m.stopPoll = make(chan struct{})
	stop := m.stopPoll
	onStatus := m.onStatus
	m.mu.Unlock()

	m.log(">", fmt.Sprintf("open %s at %d", port, baud))
	m.callConn(true)
	// GRBL says hello with its version and a note; a poll asks for a status
	// report so the interface knows the machine is there.
	_ = link.Poll()
	go m.poll(stop, onStatus)
	return nil
}

// poll asks for a status report and tells the interface what the controller
// says, until the link closes or the poll stops.
func (m *Manager) poll(stop chan struct{}, onStatus func(grbl.Status)) {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			m.mu.Lock()
			link := m.link
			m.mu.Unlock()
			if link == nil {
				return
			}
			if err := link.Poll(); err != nil {
				m.Disconnect()
				return
			}
			if st, ok := link.Status(); ok {
				m.mu.Lock()
				changed := st != m.status
				m.status = st
				m.mu.Unlock()
				if changed && onStatus != nil {
					onStatus(st)
				}
			}
			if closed, _ := link.Closed(); closed {
				m.Disconnect()
				return
			}
		}
	}
}

// Disconnect closes the port.
func (m *Manager) Disconnect() {
	m.mu.Lock()
	link, stop, was := m.link, m.stopPoll, m.connected
	m.link, m.connected, m.stopPoll = nil, false, nil
	m.paused = false
	m.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	if link != nil {
		_ = link.Close()
	}
	if was {
		m.log("<", "disconnected")
		m.callConn(false)
	}
}

// callConn tells the window the connection changed.
func (m *Manager) callConn(up bool) {
	m.mu.Lock()
	fn := m.onConn
	m.mu.Unlock()
	if fn != nil {
		fn(up)
	}
}

// Connected reports whether the plotter answers.
func (m *Manager) Connected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connected
}

// Port returns the open port.
func (m *Manager) Port() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.port
}

// Status returns the last report from the controller.
func (m *Manager) Status() (grbl.Status, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status, m.connected
}

// Running reports whether a job is streaming.
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

// Paused reports whether the stream waits between lines.
func (m *Manager) Paused() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.paused
}

// send writes one line to the plotter.
func (m *Manager) send(line string) error {
	m.mu.Lock()
	link := m.link
	m.mu.Unlock()
	if link == nil {
		return ErrNotConnected
	}
	if err := link.Send(line); err != nil {
		return err
	}
	m.log(">", line)
	return nil
}

// SendNow writes one command at once, without waiting for buffer room, for a
// line the user typed in the console.
func (m *Manager) SendNow(line string) error {
	if err := m.jogOne(line); err != nil {
		return err
	}
	return nil
}

// jogOne writes a move without waiting for buffer room.
func (m *Manager) jogOne(line string) error {
	m.mu.Lock()
	link := m.link
	m.mu.Unlock()
	if link == nil {
		return ErrNotConnected
	}
	if err := link.SendNow(line); err != nil {
		return err
	}
	m.log(">", line)
	return nil
}

// Jog moves the pen by dx and dy millimetres relative to where it is, at the
// given feed, with the pen up.
func (m *Manager) Jog(dx, dy, feed float64) error {
	if err := m.PenUp(); err != nil {
		return err
	}
	if feed <= 0 {
		feed = 3000
	}
	if err := m.jogOne("G91"); err != nil {
		return err
	}
	if err := m.jogOne(fmt.Sprintf("G0 X%.2f Y%.2f F%.0f", dx, dy, feed)); err != nil {
		return err
	}
	return m.jogOne("G90")
}

// GoTo moves the pen to a point on the page with the pen up.
func (m *Manager) GoTo(v geom.Vec, feed float64) error {
	if err := m.PenUp(); err != nil {
		return err
	}
	if feed <= 0 {
		feed = 3000
	}
	return m.jogOne(fmt.Sprintf("G0 X%.3f Y%.3f F%.0f", v.X, v.Y, feed))
}

// SetZero makes the pen's place the page origin, X0 Y0.
func (m *Manager) SetZero() error { return m.jogOne("G92 X0 Y0") }

// PenUp lifts the pen.
func (m *Manager) PenUp() error { return m.pen("M5") }

// PenDown lets the pen down.
func (m *Manager) PenDown() error { return m.pen("M3 S1000") }

// pen sends the pen command and lets it settle.
func (m *Manager) pen(cmd string) error {
	if err := m.jogOne(cmd); err != nil {
		return err
	}
	if strings.HasPrefix(cmd, "M3") {
		return m.jogOne("G4 P0.2")
	}
	return m.jogOne("G4 P0.1")
}

// Pause holds the machine and stops sending more lines.
func (m *Manager) Pause() error {
	m.mu.Lock()
	m.paused = true
	link := m.link
	m.mu.Unlock()
	if link == nil {
		return ErrNotConnected
	}
	m.log("<", "feed hold")
	return link.Realtime('!')
}

// Resume lets the machine go on and sends the rest of the job.
func (m *Manager) Resume() error {
	m.mu.Lock()
	m.paused = false
	link := m.link
	m.mu.Unlock()
	if link == nil {
		return ErrNotConnected
	}
	m.log("<", "cycle start")
	return link.Realtime('~')
}

// Stop stops the job: it holds the machine, resets it, and lifts the pen.
func (m *Manager) Stop() error {
	m.mu.Lock()
	m.paused = false
	if m.cancel != nil {
		close(m.cancel)
		m.cancel = nil
	}
	link := m.link
	m.mu.Unlock()
	if link == nil {
		return ErrNotConnected
	}
	_ = link.Realtime('!')
	time.Sleep(50 * time.Millisecond)
	_ = link.Realtime(0x18)
	m.log("<", "soft reset")
	time.Sleep(100 * time.Millisecond)
	_ = m.pen("M5")
	return nil
}

// Run streams lines to the plotter. It calls onLine with the index of each
// line the controller took. Pause waits between lines, and Stop ends it with
// ErrStopped. Lines up to start are skipped, so a stopped plot resumes where
// it stopped.
func (m *Manager) Run(lines []string, start int, onLine func(i int)) error {
	if len(lines) == 0 {
		return errors.New("machine: the job is empty")
	}
	m.mu.Lock()
	if m.link == nil {
		m.mu.Unlock()
		return ErrNotConnected
	}
	if m.running {
		m.mu.Unlock()
		return errors.New("machine: a job is already running")
	}
	cancel := make(chan struct{})
	m.cancel, m.running, m.paused = cancel, true, false
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.running, m.cancel = false, nil
		m.mu.Unlock()
	}()
	if start < 0 {
		start = 0
	}
	for i := start; i < len(lines); i++ {
		if stopped(cancel) {
			return ErrStopped
		}
		m.wait(cancel)
		if err := m.send(lines[i]); err != nil {
			return err
		}
		if onLine != nil {
			onLine(i)
		}
	}
	m.mu.Lock()
	link := m.link
	m.mu.Unlock()
	if link != nil {
		link.WaitIdle(30 * time.Second)
	}
	return nil
}

// wait blocks while the job is paused, until it resumes or is stopped.
func (m *Manager) wait(cancel chan struct{}) {
	for {
		m.mu.Lock()
		paused := m.paused
		m.mu.Unlock()
		if !paused {
			return
		}
		select {
		case <-cancel:
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func stopped(cancel chan struct{}) bool {
	select {
	case <-cancel:
		return true
	default:
		return false
	}
}
