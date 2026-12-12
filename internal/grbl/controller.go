package grbl

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/mindsgn/plotter/internal/geom"
)

// Port is an open serial connection.
type Port = io.ReadWriteCloser

// Opener opens a serial port by name at a baud rate.
type Opener func(name string, baud int) (Port, error)

// Lister returns the serial ports currently present.
type Lister func() ([]string, error)

// ConnState is the link state shown as the CONNECTED / DISCONNECTED badge.
type ConnState int

const (
	Disconnected ConnState = iota
	Connecting
	Connected
)

func (c ConnState) String() string {
	return [...]string{"Disconnected", "Connecting", "Connected"}[c]
}

// JobState is the state of the current plot.
type JobState int

const (
	JobIdle JobState = iota
	JobRunning
	JobPaused
	JobStopping
	JobDone
	JobFailed
)

func (j JobState) String() string {
	return [...]string{"Idle", "Running", "Paused", "Stopping", "Done", "Failed"}[j]
}

// Job describes plot progress. Counts are lines of the cleaned program.
type Job struct {
	State  JobState
	Total  int
	Sent   int
	Acked  int
	Offset int // line the job started from (resume)
	Err    string
	// ProgramPause is true when the job is paused by an M0 in the program (for
	// example to swap pens) rather than by the user; press Continue to go on.
	ProgramPause bool
}

// Active reports whether lines are being streamed or the job is held.
func (j Job) Active() bool {
	return j.State == JobRunning || j.State == JobPaused || j.State == JobStopping
}

// ConsoleLine is one line of the serial console.
type ConsoleLine struct {
	Dir  string // "TX", "RX" or "SYS"
	Text string
	At   time.Time
}

// Snapshot is a consistent copy of the controller state for the UI.
type Snapshot struct {
	Conn       ConnState
	Port       string
	Reason     string // why the last connection ended
	Status     Status
	WPos       geom.Point // work position derived from status and WCO
	Job        Job
	Alarm      string
	ConsoleSeq int
}

// Options configure a Controller.
type Options struct {
	Open             Opener
	List             Lister        // optional: detects the port being unplugged
	StatusInterval   time.Duration // default 200 ms
	ResponseTimeout  time.Duration // silence this long means disconnected (default 2 s)
	ConnectTimeout   time.Duration // wait for the first report (default 5 s)
	PresenceInterval time.Duration // default 1 s
	NotifyInterval   time.Duration // UI update coalescing (default 50 ms)
	BufferSize       int           // GRBL RX buffer (default 127)
	StopSettle       time.Duration // pause between ! and reset when stopping (default 150 ms)
	LogJobTraffic    bool
}

// Errors returned by Controller methods.
var (
	ErrNotConnected = errors.New("not connected")
	ErrBusy         = errors.New("already connected or connecting")
	ErrJobActive    = errors.New("a job is running")
	ErrNoJob        = errors.New("no job is running")
	ErrNotIdle      = errors.New("machine is not idle")
)

// Controller owns the connection to one plotter.
type Controller struct {
	o Options

	mu      sync.Mutex
	sendMu  sync.Mutex
	port    Port
	done    chan struct{}
	conn    ConnState
	name    string
	reason  string
	status  Status
	wco     geom.Point
	alarm   string
	job     Job
	stream  *Streamer
	console []ConsoleLine
	seq     int
	dirty   bool
	lastRx  time.Time
	resumed time.Time
	// owners records, in write order, who each unanswered line belongs to: 'j' for
	// a streamed job line, 'm' for a manual command. GRBL answers in order, so an
	// ok is routed to the front owner; a manual command's late ok can never be
	// mistaken for the answer to a job line.
	owners  []byte
	started time.Time
	welcome chan struct{}
	subs    []func(Snapshot)
	closed  chan struct{}
}

// NewController creates a controller and starts its UI notifier.
func NewController(o Options) *Controller {
	if o.StatusInterval <= 0 {
		o.StatusInterval = 200 * time.Millisecond
	}
	if o.ResponseTimeout <= 0 {
		o.ResponseTimeout = 2 * time.Second
	}
	if o.ConnectTimeout <= 0 {
		o.ConnectTimeout = 5 * time.Second
	}
	if o.PresenceInterval <= 0 {
		o.PresenceInterval = time.Second
	}
	if o.NotifyInterval <= 0 {
		o.NotifyInterval = 50 * time.Millisecond
	}
	if o.BufferSize <= 0 {
		o.BufferSize = DefaultRXBuf
	}
	if o.StopSettle <= 0 {
		o.StopSettle = 150 * time.Millisecond
	}
	c := &Controller{o: o, welcome: make(chan struct{}, 1), closed: make(chan struct{}), status: Status{State: StateDisconnected}}
	go c.notifier()
	return c
}

// Close disconnects and stops the notifier.
func (c *Controller) Close() {
	c.Disconnect()
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
}

// Subscribe registers a callback that receives a snapshot whenever something
// changed (at most once per NotifyInterval). It runs on its own goroutine.
func (c *Controller) Subscribe(fn func(Snapshot)) {
	c.mu.Lock()
	c.subs = append(c.subs, fn)
	c.dirty = true
	c.mu.Unlock()
}

func (c *Controller) notifier() {
	t := time.NewTicker(c.o.NotifyInterval)
	defer t.Stop()
	for {
		select {
		case <-c.closed:
			return
		case <-t.C:
			c.mu.Lock()
			if !c.dirty || len(c.subs) == 0 {
				c.mu.Unlock()
				continue
			}
			c.dirty = false
			s := c.snapshotLocked()
			subs := append([]func(Snapshot){}, c.subs...)
			c.mu.Unlock()
			for _, fn := range subs {
				fn(s)
			}
		}
	}
}

// Snapshot returns the current state.
func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

func (c *Controller) snapshotLocked() Snapshot {
	j := c.job
	if c.stream != nil {
		j.Sent = j.Offset + c.stream.Sent()
		j.Acked = j.Offset + c.stream.Acked()
	}
	s := Snapshot{Conn: c.conn, Port: c.name, Reason: c.reason, Status: c.status, Job: j, Alarm: c.alarm, ConsoleSeq: c.seq}
	if c.status.HasWPos {
		s.WPos = c.status.WPos
	} else if c.status.HasMPos {
		s.WPos = geom.Point{X: c.status.MPos.X - c.wco.X, Y: c.status.MPos.Y - c.wco.Y}
	}
	return s
}

// Console returns the recent console lines.
func (c *Controller) Console() []ConsoleLine {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ConsoleLine(nil), c.console...)
}

func (c *Controller) logLocked(dir, text string) {
	c.console = append(c.console, ConsoleLine{Dir: dir, Text: text, At: time.Now()})
	if len(c.console) > 1000 {
		c.console = c.console[len(c.console)-1000:]
	}
	c.seq++
	c.dirty = true
}

// ---------------------------------------------------------------- connection

// Connect opens the port. It returns once the port is open; the state becomes
// Connected when the controller answers (status report or banner).
func (c *Controller) Connect(name string, baud int) error {
	c.mu.Lock()
	if c.conn != Disconnected {
		c.mu.Unlock()
		return ErrBusy
	}
	c.conn, c.name, c.reason, c.dirty = Connecting, name, "", true
	c.mu.Unlock()
	p, err := c.o.Open(name, baud)
	c.mu.Lock()
	if err != nil {
		c.conn, c.reason, c.dirty = Disconnected, err.Error(), true
		c.logLocked("SYS", "connect failed: "+err.Error())
		c.mu.Unlock()
		return err
	}
	c.port, c.done = p, make(chan struct{})
	c.lastRx, c.started = time.Now(), time.Now()
	c.status = Status{State: StateDisconnected}
	c.logLocked("SYS", fmt.Sprintf("opened %s @ %d", name, baud))
	done := c.done
	c.mu.Unlock()
	go c.readLoop(p)
	go c.monitor(p, done)
	return nil
}

// Disconnect closes the port.
func (c *Controller) Disconnect() {
	c.mu.Lock()
	p := c.port
	c.mu.Unlock()
	if p != nil {
		c.drop(p, "")
	}
}

// drop ends the connection p (a no-op if p is no longer the current one).
func (c *Controller) drop(p Port, reason string) {
	c.mu.Lock()
	if c.port != p || c.conn == Disconnected {
		c.mu.Unlock()
		return
	}
	c.conn, c.port, c.reason, c.dirty = Disconnected, nil, reason, true
	close(c.done)
	c.status = Status{State: StateDisconnected}
	if c.job.Active() {
		c.job.State, c.job.Err = JobFailed, "disconnected during job"
		if c.stream != nil {
			c.job.Acked = c.job.Offset + c.stream.Acked()
			c.job.Sent = c.job.Offset + c.stream.Sent()
		}
	}
	c.stream = nil
	c.owners = nil
	msg := "disconnected"
	if reason != "" {
		msg += ": " + reason
	}
	c.logLocked("SYS", msg)
	c.mu.Unlock()
	p.Close()
}

func (c *Controller) readLoop(p Port) {
	r := bufio.NewReader(p)
	for {
		line, err := r.ReadString('\n')
		if t := strings.TrimSpace(line); t != "" {
			c.handleLine(p, t)
		}
		if err != nil {
			c.drop(p, "connection lost")
			return
		}
	}
}

func (c *Controller) monitor(p Port, done chan struct{}) {
	poll := time.NewTicker(c.o.StatusInterval)
	pres := time.NewTicker(c.o.PresenceInterval)
	defer poll.Stop()
	defer pres.Stop()
	for {
		select {
		case <-done:
			return
		case <-poll.C:
			c.mu.Lock()
			conn, silent, since := c.conn, time.Since(c.lastRx), time.Since(c.started)
			c.mu.Unlock()
			if conn == Connecting && since > c.o.ConnectTimeout {
				c.drop(p, "no response from the controller (check port, baud rate and drivers)")
				return
			}
			if conn == Connected && silent > c.o.ResponseTimeout {
				c.drop(p, "controller stopped responding")
				return
			}
			if _, err := p.Write([]byte{RTStatus}); err != nil {
				c.drop(p, "write failed")
				return
			}
		case <-pres.C:
			if c.o.List == nil {
				continue
			}
			names, err := c.o.List()
			if err != nil {
				continue
			}
			c.mu.Lock()
			name := c.name
			c.mu.Unlock()
			found := false
			for _, n := range names {
				if n == name {
					found = true
				}
			}
			if !found {
				c.drop(p, "port was unplugged")
				return
			}
		}
	}
}

// ------------------------------------------------------------ line handling

func (c *Controller) handleLine(p Port, line string) {
	r := ParseLine(line)
	var pumpAfter bool
	c.mu.Lock()
	if c.port != p {
		c.mu.Unlock()
		return
	}
	c.lastRx = time.Now()
	c.dirty = true
	switch r.Kind {
	case KindStatus:
		c.applyStatusLocked(r.Status)
	case KindWelcome:
		c.owners = nil
		c.logLocked("RX", line)
		if c.conn == Connecting {
			c.conn = Connected
		}
		if c.job.State == JobRunning || c.job.State == JobPaused {
			c.failJobLocked("controller reset during the job")
		}
		select {
		case c.welcome <- struct{}{}:
		default:
		}
	case KindOK:
		owner := c.popOwnerLocked()
		if owner == 'j' && c.stream != nil && c.job.State != JobStopping {
			c.stream.Ack()
			pumpAfter = true
			if c.o.LogJobTraffic {
				c.logLocked("RX", line)
			}
		} else if owner != 'j' {
			c.logLocked("RX", line)
		}
	case KindError:
		owner := c.popOwnerLocked()
		c.logLocked("RX", r.Text)
		if owner == 'j' && c.stream != nil && c.job.State != JobStopping {
			n, _ := c.stream.Ack()
			c.failJobLocked(fmt.Sprintf("%s (line %d: %s)", r.Text, c.job.Offset+n+1, c.stream.Line(n)))
		}
	case KindAlarm:
		c.alarm = r.Text
		c.logLocked("RX", r.Text)
		if c.job.Active() && c.job.State != JobStopping {
			c.failJobLocked(r.Text)
		}
	default:
		c.logLocked("RX", line)
	}
	c.mu.Unlock()
	if pumpAfter {
		c.pump(p)
	}
}

func (c *Controller) popOwnerLocked() byte {
	if len(c.owners) == 0 {
		return 'm'
	}
	o := c.owners[0]
	c.owners = c.owners[1:]
	return o
}

func (c *Controller) applyStatusLocked(st Status) {
	if st.HasWCO {
		c.wco = st.WCO
	} else {
		st.WCO, st.HasWCO = c.wco, true
	}
	if st.HasMPos && !st.HasWPos {
		st.WPos, st.HasWPos = geom.Point{X: st.MPos.X - c.wco.X, Y: st.MPos.Y - c.wco.Y}, true
	}
	if st.HasWPos && !st.HasMPos {
		st.MPos, st.HasMPos = geom.Point{X: st.WPos.X + c.wco.X, Y: st.WPos.Y + c.wco.Y}, true
	}
	c.status = st
	if c.conn == Connecting {
		c.conn = Connected
	}
	if st.State != StateAlarm && st.State != StateDisconnected {
		c.alarm = ""
	}
	if st.State == StateAlarm && c.job.State == JobRunning {
		c.failJobLocked("controller entered ALARM")
	}
	// The machine stopped on its own while we are streaming: an M0 in the
	// program (pen change). Hand control to the user.
	if st.State == StateHold && c.job.State == JobRunning && time.Since(c.resumed) > 500*time.Millisecond {
		c.job.State, c.job.ProgramPause = JobPaused, true
		c.logLocked("SYS", "program paused (M0): change the pen, then press Continue")
	}
	// All lines answered and the planner drained: the plot is finished.
	if c.job.State == JobRunning && c.stream != nil && c.stream.Done() && st.State == StateIdle {
		c.job.State = JobDone
		c.job.Acked, c.job.Sent = c.job.Total, c.job.Total
		c.stream = nil
		c.logLocked("SYS", "job finished")
	}
}

// failJobLocked stops streaming and runs the safe-stop sequence in the background.
func (c *Controller) failJobLocked(why string) {
	if c.job.State == JobFailed || c.job.State == JobStopping {
		return
	}
	c.job.State, c.job.Err = JobFailed, why
	c.job.Acked = c.job.Offset
	c.job.Sent = c.job.Offset
	if c.stream != nil {
		c.job.Acked = c.job.Offset + c.stream.Acked()
		c.job.Sent = c.job.Offset + c.stream.Sent()
	}
	c.stream = nil
	c.logLocked("SYS", "job failed: "+why)
	p := c.port
	if p != nil {
		go c.safeStop(p, false)
	}
}

// safeStop holds the machine, resets the controller (which also lifts a servo
// pen), then unlocks and sends pen-up.
func (c *Controller) safeStop(p Port, finishIdle bool) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	select {
	case <-c.welcome:
	default:
	}
	p.Write([]byte{RTHold})
	time.Sleep(c.o.StopSettle)
	p.Write([]byte{RTReset})
	select {
	case <-c.welcome:
	case <-time.After(2 * time.Second):
	}
	c.mu.Lock()
	c.owners = append(c.owners, 'm', 'm')
	c.mu.Unlock()
	p.Write([]byte("$X\nM5\n"))
	c.mu.Lock()
	if finishIdle && c.job.State == JobStopping {
		c.job.State = JobIdle
	}
	c.logLocked("SYS", "stopped: controller reset, pen lifted")
	c.mu.Unlock()
}

// pump writes as many job lines as the controller's buffer can take.
func (c *Controller) pump(p Port) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	c.mu.Lock()
	if c.port != p || c.stream == nil || c.job.State != JobRunning {
		c.mu.Unlock()
		return
	}
	var out []string
	for {
		l, ok := c.stream.Next()
		if !ok {
			break
		}
		out = append(out, l)
		c.owners = append(c.owners, 'j')
	}
	if c.o.LogJobTraffic {
		for _, l := range out {
			c.logLocked("TX", l)
		}
	}
	c.mu.Unlock()
	if len(out) == 0 {
		return
	}
	if _, err := p.Write([]byte(strings.Join(out, "\n") + "\n")); err != nil {
		c.drop(p, "write failed")
	}
}

// ------------------------------------------------------------------ commands

func (c *Controller) connectedPort() (Port, error) {
	if c.conn != Connected || c.port == nil {
		return nil, ErrNotConnected
	}
	return c.port, nil
}

// Send writes one manual command line (pen test, $X, macros...). It is
// refused while a job is streaming.
func (c *Controller) Send(line string) error {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	c.mu.Lock()
	p, err := c.connectedPort()
	if err == nil && c.job.Active() {
		err = ErrJobActive
	}
	if err == nil {
		c.owners = append(c.owners, 'm')
		c.logLocked("TX", line)
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if _, werr := p.Write([]byte(line + "\n")); werr != nil {
		c.drop(p, "write failed")
		return werr
	}
	return nil
}

// Jog moves the pen by (dx, dy) mm relative to its position using GRBL's jog command.
func (c *Controller) Jog(dx, dy, feed float64) error {
	return c.Send(fmt.Sprintf("$J=G21G91X%.3fY%.3fF%.0f", dx, dy, feed))
}

// SetHome makes the current position the work origin (0,0).
func (c *Controller) SetHome() error { return c.Send("G92 X0 Y0") }

// Unlock clears an alarm ($X).
func (c *Controller) Unlock() error { return c.Send("$X") }

// SoftReset sends Ctrl-X.
func (c *Controller) SoftReset() error {
	c.mu.Lock()
	p, err := c.connectedPort()
	c.mu.Unlock()
	if err != nil {
		return err
	}
	_, err = p.Write([]byte{RTReset})
	return err
}

// StartJob streams lines[offset:] to the plotter. Lines must be Clean()ed.
func (c *Controller) StartJob(lines []string, offset int) error {
	c.mu.Lock()
	p, err := c.connectedPort()
	if err == nil && c.job.Active() {
		err = ErrJobActive
	}
	if err == nil && c.status.State != StateIdle {
		err = fmt.Errorf("%w (state %s)", ErrNotIdle, c.status.State)
	}
	if err == nil && (offset < 0 || offset >= len(lines)) {
		err = fmt.Errorf("start line %d is outside the program (%d lines)", offset, len(lines))
	}
	if err != nil {
		c.mu.Unlock()
		return err
	}
	c.stream = NewStreamer(lines[offset:], c.o.BufferSize)
	c.job = Job{State: JobRunning, Total: len(lines), Offset: offset, Sent: offset, Acked: offset}
	c.resumed = time.Now()
	c.logLocked("SYS", fmt.Sprintf("job started: %d lines from line %d", len(lines), offset+1))
	c.mu.Unlock()
	c.pump(p)
	return nil
}

// Pause feeds-holds the machine; the job can continue with Continue.
func (c *Controller) Pause() error {
	c.mu.Lock()
	p, err := c.connectedPort()
	if err == nil && c.job.State != JobRunning {
		err = ErrNoJob
	}
	if err == nil {
		c.job.State = JobPaused
		c.logLocked("SYS", "paused (feed hold)")
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	_, err = p.Write([]byte{RTHold})
	return err
}

// Continue resumes a paused job.
func (c *Controller) Continue() error {
	c.mu.Lock()
	p, err := c.connectedPort()
	if err == nil && c.job.State != JobPaused {
		err = ErrNoJob
	}
	if err == nil {
		c.job.State, c.job.ProgramPause, c.resumed = JobRunning, false, time.Now()
		c.logLocked("SYS", "continued (cycle start)")
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if _, err = p.Write([]byte{RTResume}); err != nil {
		return err
	}
	c.pump(p)
	return nil
}

// Stop aborts the job: feed hold, soft reset, unlock, pen up. The progress at
// the moment of the stop stays in the snapshot so the job can be resumed.
func (c *Controller) Stop() error {
	c.mu.Lock()
	p, err := c.connectedPort()
	if err == nil && !c.job.Active() {
		err = ErrNoJob
	}
	if err == nil {
		if c.stream != nil {
			c.job.Acked = c.job.Offset + c.stream.Acked()
			c.job.Sent = c.job.Offset + c.stream.Sent()
		}
		c.job.State = JobStopping
		c.stream = nil
		c.logLocked("SYS", "stopping")
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	go c.safeStop(p, true)
	return nil
}

// Feed override realtime commands (GRBL 1.1).
const (
	OverrideFeedReset = 0x90
	OverrideFeedPlus  = 0x91 // +10%
	OverrideFeedMinus = 0x92 // -10%
)

// Override sends a realtime override byte, e.g. OverrideFeedPlus.
func (c *Controller) Override(code byte) error {
	c.mu.Lock()
	p, err := c.connectedPort()
	if err == nil {
		c.logLocked("TX", fmt.Sprintf("override 0x%02X", code))
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	_, err = p.Write([]byte{code})
	return err
}
