package grbl

// Streamer implements GRBL "character counting" flow control: a line is sent
// only if it fits in what is left of the controller's serial RX buffer, and the
// space is freed again when the controller answers ok or error. It does no I/O
// and holds no locks, so the Controller drives it under its own mutex.
type Streamer struct {
	lines    []string
	buf      int
	next     int   // index of the next line to send
	acked    int   // lines answered by ok/error
	inflight []int // byte length (incl. newline) of each unanswered line
	used     int
}

// NewStreamer streams lines with the given buffer size (DefaultRXBuf if <= 0).
func NewStreamer(lines []string, bufSize int) *Streamer {
	if bufSize <= 0 {
		bufSize = DefaultRXBuf
	}
	return &Streamer{lines: lines, buf: bufSize}
}

// Next returns the next line to write (without its newline) if it fits.
// A line longer than the whole buffer is released only when nothing is in
// flight, so the stream can never stall forever.
func (s *Streamer) Next() (string, bool) {
	if s.next >= len(s.lines) {
		return "", false
	}
	n := len(s.lines[s.next]) + 1
	if s.used+n > s.buf && len(s.inflight) > 0 {
		return "", false
	}
	l := s.lines[s.next]
	s.next++
	s.inflight = append(s.inflight, n)
	s.used += n
	return l, true
}

// Ack records an ok/error answer and returns the index of the line it answers.
func (s *Streamer) Ack() (int, bool) {
	if len(s.inflight) == 0 {
		return 0, false
	}
	s.used -= s.inflight[0]
	s.inflight = s.inflight[1:]
	s.acked++
	return s.acked - 1, true
}

// Line returns the text of line i.
func (s *Streamer) Line(i int) string {
	if i < 0 || i >= len(s.lines) {
		return ""
	}
	return s.lines[i]
}

// Sent is the number of lines written so far.
func (s *Streamer) Sent() int { return s.next }

// Acked is the number of lines the controller has answered.
func (s *Streamer) Acked() int { return s.acked }

// Total is the number of lines in the job.
func (s *Streamer) Total() int { return len(s.lines) }

// InFlight is the number of unanswered lines.
func (s *Streamer) InFlight() int { return len(s.inflight) }

// Done reports whether every line was answered.
func (s *Streamer) Done() bool { return s.acked >= len(s.lines) }
