// Package fakegrbl is a software GRBL 1.1 pen plotter. It lets the app run a
// "demo plotter" without hardware and lets tests exercise the whole stack:
// it enforces the 127-byte RX buffer, answers ok only when a block enters the
// planner, honours ! ~ ? and Ctrl-X, tracks work offsets, records every stroke
// the pen actually draws, and can be unplugged mid-job.
package fakegrbl

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mindsgn/plotter/internal/geom"
)

// Options tune the simulated controller.
type Options struct {
	Speedup       float64       // machine seconds per real second (default 1000)
	PlannerBlocks int           // planner capacity (default 16)
	StartupDelay  time.Duration // delay before the welcome banner after open
	RXBuffer      int           // serial RX buffer size (default 128)
}

type blockKind int

const (
	bMove blockKind = iota
	bPen
	bDwell
	bPause
)

type block struct {
	kind   blockKind
	from   geom.Point
	to     geom.Point
	feed   float64
	pen    bool
	secs   float64
	remain float64
}

type pending struct {
	blocks []block
	bytes  int
}

// Device is one simulated plotter.
type Device struct {
	opts Options

	mu       sync.Mutex
	mpos     geom.Point // machine position
	wco      geom.Point // work coordinate offset
	pen      bool
	feed     float64
	absolute bool
	hold     bool
	alarm    int
	rxBytes  int       // bytes of unparsed lines occupying the serial buffer
	rxq      []pending // parsed but waiting for planner space
	planner  []block
	cur      *block
	strokes  [][]geom.Point
	received []string
	sess     *session
	stop     chan struct{}
	stopped  bool
}

type session struct {
	devR  *io.PipeReader // host -> device
	hostW *io.PipeWriter
	hostR *io.PipeReader // device -> host
	devW  *io.PipeWriter
	out   chan string
	quit  chan struct{}
	once  sync.Once
}

// NewDevice starts a simulated plotter with its machine clock running.
func NewDevice(o Options) *Device {
	if o.Speedup <= 0 {
		o.Speedup = 1000
	}
	if o.PlannerBlocks <= 0 {
		o.PlannerBlocks = 16
	}
	if o.RXBuffer <= 0 {
		o.RXBuffer = 128
	}
	d := &Device{opts: o, absolute: true, stop: make(chan struct{})}
	go d.run()
	return d
}

// SetSpeedup changes how many machine seconds pass per real second.
func (d *Device) SetSpeedup(x float64) {
	d.mu.Lock()
	if x > 0 {
		d.opts.Speedup = x
	}
	d.mu.Unlock()
}

// Shutdown stops the machine clock and drops any connection.
func (d *Device) Shutdown() {
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return
	}
	d.stopped = true
	close(d.stop)
	d.mu.Unlock()
	d.Unplug()
}

// Open connects a host and returns its end of the cable, like opening a serial port.
func (d *Device) Open() io.ReadWriteCloser {
	d.Unplug()
	s := &session{out: make(chan string, 8192), quit: make(chan struct{})}
	s.devR, s.hostW = io.Pipe()
	s.hostR, s.devW = io.Pipe()
	d.mu.Lock()
	d.sess = s
	d.rxBytes = 0
	d.mu.Unlock()
	go d.writeLoop(s)
	go d.readLoop(s)
	go func() {
		time.Sleep(d.opts.StartupDelay)
		d.send(s, "\r\nGrbl 1.1f ['$' for help]\r\n")
	}()
	return &port{s: s, d: d}
}

// Unplug pulls the cable: the host sees read and write errors.
func (d *Device) Unplug() {
	d.mu.Lock()
	s := d.sess
	d.sess = nil
	d.mu.Unlock()
	if s != nil {
		s.close()
	}
}

func (s *session) close() {
	s.once.Do(func() {
		close(s.quit)
		s.devW.CloseWithError(io.ErrClosedPipe)
		s.hostR.CloseWithError(io.ErrClosedPipe)
		s.devR.CloseWithError(io.ErrClosedPipe)
		s.hostW.CloseWithError(io.ErrClosedPipe)
	})
}

type port struct {
	s *session
	d *Device
}

func (p *port) Read(b []byte) (int, error)  { return p.s.hostR.Read(b) }
func (p *port) Write(b []byte) (int, error) { return p.s.hostW.Write(b) }
func (p *port) Close() error {
	p.s.close()
	p.d.mu.Lock()
	if p.d.sess == p.s {
		p.d.sess = nil
	}
	p.d.mu.Unlock()
	return nil
}

func (d *Device) send(s *session, text string) {
	select {
	case s.out <- text:
	default: // host is not reading; drop like a real UART would overrun
	}
}

func (d *Device) reply(text string) {
	d.mu.Lock()
	s := d.sess
	d.mu.Unlock()
	if s != nil {
		d.send(s, text)
	}
}

func (d *Device) writeLoop(s *session) {
	for {
		select {
		case t := <-s.out:
			if _, err := s.devW.Write([]byte(t)); err != nil {
				return
			}
		case <-s.quit:
			return
		}
	}
}

func (d *Device) readLoop(s *session) {
	buf := make([]byte, 256)
	var line []byte
	for {
		n, err := s.devR.Read(buf)
		for _, b := range buf[:n] {
			switch b {
			case '?':
				d.reply(d.statusLine())
			case '!':
				d.mu.Lock()
				d.hold = true
				d.mu.Unlock()
			case '~':
				d.mu.Lock()
				d.hold = false
				d.mu.Unlock()
			case 0x18:
				line = line[:0]
				d.reset()
			case 0x85, 0x90, 0x91, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x99, 0x9A, 0x9B, 0x9C, 0x9D, 0x9E:
				// jog cancel and overrides: accepted and ignored
			case '\n':
				d.handleLine(string(line))
				line = line[:0]
			case '\r':
			default:
				line = append(line, b)
			}
		}
		if err != nil {
			return
		}
	}
}

func (d *Device) statusLine() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	state := "Idle"
	switch {
	case d.alarm != 0:
		state = "Alarm"
	case d.hold:
		state = "Hold:1"
	case d.cur != nil || len(d.planner) > 0:
		state = "Run"
	}
	sp := 0
	if d.pen {
		sp = 1000
	}
	return fmt.Sprintf("<%s|MPos:%.3f,%.3f,0.000|FS:%.0f,%d|WCO:%.3f,%.3f,0.000>\r\n", state, d.mpos.X, d.mpos.Y, d.feed, sp, d.wco.X, d.wco.Y)
}

func (d *Device) reset() {
	d.mu.Lock()
	moving := d.cur != nil || len(d.planner) > 0
	d.planner, d.rxq, d.cur = nil, nil, nil
	d.hold = false
	d.pen = false
	d.rxBytes = 0
	if moving {
		d.alarm = 3
	}
	alarm := d.alarm
	d.mu.Unlock()
	d.reply("\r\nGrbl 1.1f ['$' for help]\r\n")
	if alarm != 0 {
		d.reply(fmt.Sprintf("ALARM:%d\r\n[MSG:Reset while in motion]\r\n", alarm))
	}
}

var words = func(l string) map[byte][]float64 {
	m := map[byte][]float64{}
	l = strings.ToUpper(l)
	for i := 0; i < len(l); {
		c := l[i]
		if c < 'A' || c > 'Z' {
			i++
			continue
		}
		j := i + 1
		for j < len(l) && (l[j] == '-' || l[j] == '+' || l[j] == '.' || (l[j] >= '0' && l[j] <= '9')) {
			j++
		}
		if v, err := strconv.ParseFloat(l[i+1:j], 64); err == nil {
			m[c] = append(m[c], v)
		}
		i = j
	}
	return m
}

func (d *Device) handleLine(l string) {
	l = strings.TrimSpace(l)
	d.mu.Lock()
	d.received = append(d.received, l)
	n := len(l) + 1
	d.rxBytes += n
	if d.rxBytes > d.opts.RXBuffer {
		d.mu.Unlock()
		panic(fmt.Sprintf("fakegrbl: RX buffer overrun (%d > %d bytes): the host ignored character counting", d.rxBytes, d.opts.RXBuffer))
	}
	var replies []string
	switch {
	case l == "":
		d.rxBytes -= n
		replies = append(replies, "ok\r\n")
	case l == "$X":
		d.alarm = 0
		d.rxBytes -= n
		replies = append(replies, "[MSG:Caution: Unlocked]\r\n", "ok\r\n")
	case l == "$$":
		d.rxBytes -= n
		replies = append(replies, "$0=10\r\n", "$10=1\r\n", "$110=3000.000\r\n", "ok\r\n")
	case strings.HasPrefix(l, "$J="):
		d.rxBytes -= n
		if d.alarm != 0 {
			replies = append(replies, "error:9\r\n")
			break
		}
		w := words(l[3:])
		rel := false
		for _, g := range w['G'] {
			if int(g) == 91 {
				rel = true
			}
		}
		if v, ok := w['X']; ok {
			if rel {
				d.mpos.X += v[0]
			} else {
				d.mpos.X = v[0] + d.wco.X
			}
		}
		if v, ok := w['Y']; ok {
			if rel {
				d.mpos.Y += v[0]
			} else {
				d.mpos.Y = v[0] + d.wco.Y
			}
		}
		replies = append(replies, "ok\r\n")
	case strings.HasPrefix(l, "$"):
		d.rxBytes -= n
		replies = append(replies, "error:3\r\n")
	case d.alarm != 0:
		d.rxBytes -= n
		replies = append(replies, "error:9\r\n")
	default:
		blocks, err := d.parseBlocks(l)
		if err != "" {
			d.rxBytes -= n
			replies = append(replies, err+"\r\n")
		} else {
			d.rxq = append(d.rxq, pending{blocks: blocks, bytes: n})
			replies = append(replies, d.fillPlannerLocked()...)
		}
	}
	s := d.sess
	d.mu.Unlock()
	if s != nil {
		for _, r := range replies {
			d.send(s, r)
		}
	}
}

// parseBlocks applies modal state and returns the blocks a line produces.
// Must be called with d.mu held. "" means success, otherwise the error reply.
func (d *Device) parseBlocks(l string) ([]block, string) {
	w := words(l)
	var out []block
	for _, g := range w['G'] {
		switch int(g) {
		case 90:
			d.absolute = true
		case 91:
			d.absolute = false
		case 21, 17, 94, 54:
		case 10, 92:
			if int(g) == 10 && len(w['L']) == 0 {
				return nil, "error:20"
			}
			x, y := d.mpos.X-d.wco.X, d.mpos.Y-d.wco.Y
			if v, ok := w['X']; ok {
				x = v[0]
			}
			if v, ok := w['Y']; ok {
				y = v[0]
			}
			d.wco = geom.Point{X: d.mpos.X - x, Y: d.mpos.Y - y}
		case 0, 1:
			if v, ok := w['F']; ok {
				d.feed = v[0]
			}
			if int(g) == 1 && d.feed <= 0 {
				return nil, "error:22"
			}
			from := d.plannedEnd()
			to := from
			if v, ok := w['X']; ok {
				if d.absolute {
					to.X = v[0] + d.wco.X
				} else {
					to.X += v[0]
				}
			}
			if v, ok := w['Y']; ok {
				if d.absolute {
					to.Y = v[0] + d.wco.Y
				} else {
					to.Y += v[0]
				}
			}
			f := d.feed
			if int(g) == 0 {
				f = 3000
			}
			out = append(out, block{kind: bMove, from: from, to: to, feed: f})
		case 4:
			secs := 0.0
			if v, ok := w['P']; ok {
				secs = v[0]
			}
			out = append(out, block{kind: bDwell, secs: secs})
		case 2, 3:
			return nil, "error:20"
		default:
			return nil, "error:20"
		}
	}
	if v, ok := w['F']; ok && len(w['G']) == 0 {
		d.feed = v[0]
	}
	for _, m := range w['M'] {
		switch int(m) {
		case 3, 4:
			out = append(out, block{kind: bPen, pen: true})
		case 5:
			out = append(out, block{kind: bPen, pen: false})
		case 0:
			out = append(out, block{kind: bPause})
		default:
			return nil, "error:20"
		}
	}
	return out, ""
}

// plannedEnd is where the machine will be once everything queued has run.
func (d *Device) plannedEnd() geom.Point {
	p := d.mpos
	if d.cur != nil && d.cur.kind == bMove {
		p = d.cur.to
	}
	for _, b := range d.planner {
		if b.kind == bMove {
			p = b.to
		}
	}
	for _, q := range d.rxq {
		for _, b := range q.blocks {
			if b.kind == bMove {
				p = b.to
			}
		}
	}
	return p
}

// fillPlannerLocked moves parsed lines into the planner while it has room and
// returns the "ok" replies GRBL sends at that moment.
func (d *Device) fillPlannerLocked() []string {
	var replies []string
	for len(d.rxq) > 0 {
		q := d.rxq[0]
		if len(d.planner)+len(q.blocks) > d.opts.PlannerBlocks && len(d.planner) > 0 {
			break
		}
		d.rxq = d.rxq[1:]
		d.rxBytes -= q.bytes
		for _, b := range q.blocks {
			b.remain = blockSeconds(b)
			d.planner = append(d.planner, b)
		}
		replies = append(replies, "ok\r\n")
	}
	return replies
}

func blockSeconds(b block) float64 {
	switch b.kind {
	case bMove:
		if b.feed <= 0 {
			return 0
		}
		return b.from.Dist(b.to) / b.feed * 60
	case bDwell:
		return b.secs
	}
	return 0
}

// run is the machine clock.
func (d *Device) run() {
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	last := time.Now()
	for {
		select {
		case <-d.stop:
			return
		case now := <-tick.C:
			d.mu.Lock()
			sp := d.opts.Speedup
			d.mu.Unlock()
			dt := now.Sub(last).Seconds() * sp
			last = now
			d.step(dt)
		}
	}
}

func (d *Device) step(dt float64) {
	var replies []string
	d.mu.Lock()
	for dt >= 0 && !d.hold && d.alarm == 0 {
		if d.cur == nil {
			if len(d.planner) == 0 {
				break
			}
			b := d.planner[0]
			d.planner = d.planner[1:]
			d.cur = &b
			replies = append(replies, d.fillPlannerLocked()...)
		}
		b := d.cur
		switch b.kind {
		case bPen:
			d.pen = b.pen
			if b.pen {
				d.strokes = append(d.strokes, []geom.Point{d.mpos})
			}
			d.cur = nil
			continue
		case bPause:
			d.cur = nil
			d.hold = true
			continue
		}
		use := dt
		if use > b.remain {
			use = b.remain
		}
		total := blockSeconds(*b)
		if b.kind == bMove {
			frac := 1.0
			if total > 0 {
				frac = (total - (b.remain - use)) / total
			}
			d.mpos = geom.Point{X: b.from.X + (b.to.X-b.from.X)*frac, Y: b.from.Y + (b.to.Y-b.from.Y)*frac}
		}
		b.remain -= use
		dt -= use
		if b.remain <= 1e-12 {
			if b.kind == bMove {
				d.mpos = b.to
				if d.pen && len(d.strokes) > 0 {
					i := len(d.strokes) - 1
					d.strokes[i] = append(d.strokes[i], d.mpos)
				}
			}
			d.cur = nil
			continue
		}
		break
	}
	s := d.sess
	d.mu.Unlock()
	if s != nil {
		for _, r := range replies {
			d.send(s, r)
		}
	}
}

// --- inspection helpers for tests and the demo UI ---

// MPos returns the machine position.
func (d *Device) MPos() geom.Point { d.mu.Lock(); defer d.mu.Unlock(); return d.mpos }

// WPos returns the work position.
func (d *Device) WPos() geom.Point {
	d.mu.Lock()
	defer d.mu.Unlock()
	return geom.Point{X: d.mpos.X - d.wco.X, Y: d.mpos.Y - d.wco.Y}
}

// PenDown reports the pen state.
func (d *Device) PenDown() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.pen }

// Busy reports whether any motion is queued or running.
func (d *Device) Busy() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cur != nil || len(d.planner) > 0 || len(d.rxq) > 0
}

// Strokes returns every polyline the pen actually drew, in work coordinates.
func (d *Device) Strokes() []geom.Polyline {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]geom.Polyline, 0, len(d.strokes))
	for _, s := range d.strokes {
		p := make(geom.Polyline, len(s))
		for i, pt := range s {
			p[i] = geom.Point{X: pt.X - d.wco.X, Y: pt.Y - d.wco.Y}
		}
		out = append(out, p)
	}
	return out
}

// Received returns every line the controller received.
func (d *Device) Received() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.received...)
}

// Hold reports whether the machine is in feed hold.
func (d *Device) Hold() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.hold }

// SetAlarm raises an alarm, as a limit switch would.
func (d *Device) SetAlarm(code int) {
	d.mu.Lock()
	d.alarm = code
	d.mu.Unlock()
	d.reply(fmt.Sprintf("ALARM:%d\r\n", code))
}

// Hub is a set of named fake ports that can be listed, opened and unplugged,
// matching the controller's Lister and Opener.
type Hub struct {
	mu   sync.Mutex
	devs map[string]*Device
	ord  []string
}

// NewHub returns an empty hub.
func NewHub() *Hub { return &Hub{devs: map[string]*Device{}} }

// Add plugs a device in under a port name.
func (h *Hub) Add(name string, d *Device) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.devs[name]; !ok {
		h.ord = append(h.ord, name)
	}
	h.devs[name] = d
}

// Remove unplugs a device: it disappears from List and its connection drops.
func (h *Hub) Remove(name string) {
	h.mu.Lock()
	d := h.devs[name]
	delete(h.devs, name)
	for i, n := range h.ord {
		if n == name {
			h.ord = append(h.ord[:i], h.ord[i+1:]...)
			break
		}
	}
	h.mu.Unlock()
	if d != nil {
		d.Unplug()
	}
}

// List returns the port names.
func (h *Hub) List() ([]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.ord...), nil
}

// Open opens a port by name.
func (h *Hub) Open(name string, baud int) (io.ReadWriteCloser, error) {
	h.mu.Lock()
	d := h.devs[name]
	h.mu.Unlock()
	if d == nil {
		return nil, fmt.Errorf("port %s: no such device", name)
	}
	return d.Open(), nil
}
