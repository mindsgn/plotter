// Package grbl speaks the GRBL 1.1 serial protocol: status reports, responses,
// character-counting streaming, realtime commands, and a Controller that adds
// connection tracking and pause/continue/stop on top.
package grbl

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/mindsgn/plotter/internal/geom"
)

// Realtime bytes understood by GRBL outside the normal line stream.
const (
	RTStatus     = '?'
	RTHold       = '!'
	RTResume     = '~'
	RTReset      = 0x18
	RTJogCancel  = 0x85
	DefaultRXBuf = 127 // GRBL's serial RX buffer is 128 bytes; keep one spare
)

// MachineState is the state word of a status report.
type MachineState string

const (
	StateIdle         MachineState = "Idle"
	StateRun          MachineState = "Run"
	StateHold         MachineState = "Hold"
	StateJog          MachineState = "Jog"
	StateAlarm        MachineState = "Alarm"
	StateDoor         MachineState = "Door"
	StateCheck        MachineState = "Check"
	StateHome         MachineState = "Home"
	StateSleep        MachineState = "Sleep"
	StateDisconnected MachineState = "Disconnected"
)

// Status is one parsed "<...>" report.
type Status struct {
	State   MachineState
	Sub     string // e.g. "0" in Hold:0
	MPos    geom.Point
	WPos    geom.Point
	HasMPos bool
	HasWPos bool
	Feed    float64
	Spindle float64
	WCO     geom.Point
	HasWCO  bool
}

// ParseStatus parses a report such as "<Idle|MPos:1.000,2.000,0.000|FS:0,0|WCO:0,0,0>".
func ParseStatus(line string) (Status, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "<") || !strings.HasSuffix(line, ">") {
		return Status{}, false
	}
	parts := strings.Split(line[1:len(line)-1], "|")
	st := Status{}
	head := strings.SplitN(parts[0], ":", 2)
	st.State = MachineState(head[0])
	if len(head) == 2 {
		st.Sub = head[1]
	}
	if st.State == "" {
		return Status{}, false
	}
	for _, p := range parts[1:] {
		kv := strings.SplitN(p, ":", 2)
		if len(kv) != 2 {
			continue
		}
		f := splitFloats(kv[1])
		switch kv[0] {
		case "MPos":
			if len(f) >= 2 {
				st.MPos, st.HasMPos = geom.Point{X: f[0], Y: f[1]}, true
			}
		case "WPos":
			if len(f) >= 2 {
				st.WPos, st.HasWPos = geom.Point{X: f[0], Y: f[1]}, true
			}
		case "WCO":
			if len(f) >= 2 {
				st.WCO, st.HasWCO = geom.Point{X: f[0], Y: f[1]}, true
			}
		case "FS":
			if len(f) >= 1 {
				st.Feed = f[0]
			}
			if len(f) >= 2 {
				st.Spindle = f[1]
			}
		case "F":
			if len(f) >= 1 {
				st.Feed = f[0]
			}
		}
	}
	return st, true
}

func splitFloats(s string) []float64 {
	var out []float64
	for _, p := range strings.Split(s, ",") {
		if v, err := strconv.ParseFloat(p, 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}

// Kind classifies a line received from the controller.
type Kind int

const (
	KindOther Kind = iota
	KindOK
	KindError
	KindAlarm
	KindStatus
	KindWelcome
	KindMessage
)

// Response is a classified line.
type Response struct {
	Kind   Kind
	Code   int
	Text   string
	Status Status
	Raw    string
}

// ParseLine classifies one received line.
func ParseLine(line string) Response {
	line = strings.TrimSpace(line)
	r := Response{Raw: line, Text: line}
	switch {
	case line == "ok":
		r.Kind = KindOK
	case strings.HasPrefix(line, "error:"):
		r.Kind = KindError
		r.Code, _ = strconv.Atoi(strings.TrimPrefix(line, "error:"))
		r.Text = ErrorText(r.Code)
	case strings.HasPrefix(line, "ALARM:"):
		r.Kind = KindAlarm
		r.Code, _ = strconv.Atoi(strings.TrimPrefix(line, "ALARM:"))
		r.Text = AlarmText(r.Code)
	case strings.HasPrefix(line, "<"):
		if st, ok := ParseStatus(line); ok {
			r.Kind, r.Status = KindStatus, st
		}
	case strings.HasPrefix(line, "Grbl "):
		r.Kind = KindWelcome
	case strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]"):
		r.Kind = KindMessage
	}
	return r
}

var errorTexts = map[int]string{
	1: "G-code word is missing its letter", 2: "numeric value format is not valid",
	3: "unsupported $ command", 8: "not idle: command needs the machine to be idle",
	9: "G-code locked out during alarm or jog", 20: "unsupported or invalid G-code command",
	21: "soft limit would be exceeded", 22: "feed rate not set", 23: "G-code command needs an integer value",
	33: "invalid G-code target", 34: "arc radius error",
}

// ErrorText describes a GRBL error code.
func ErrorText(code int) string {
	if s, ok := errorTexts[code]; ok {
		return fmt.Sprintf("error:%d %s", code, s)
	}
	return fmt.Sprintf("error:%d", code)
}

var alarmTexts = map[int]string{
	1: "hard limit triggered", 2: "soft limit: target exceeds machine travel", 3: "reset while in motion: position may be lost, re-set home",
	4: "probe fail", 5: "probe fail", 6: "homing fail", 7: "homing fail", 8: "homing fail", 9: "homing fail",
}

// AlarmText describes a GRBL alarm code.
func AlarmText(code int) string {
	if s, ok := alarmTexts[code]; ok {
		return fmt.Sprintf("ALARM:%d %s", code, s)
	}
	return fmt.Sprintf("ALARM:%d", code)
}
