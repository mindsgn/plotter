package grbl

import "testing"

func TestParseStatus(t *testing.T) {
	st, ok := ParseStatus("<Hold:0|MPos:10.500,-2.000,0.000|FS:1200,1000|WCO:1.000,2.000,0.000>")
	if !ok || st.State != StateHold || st.Sub != "0" {
		t.Fatalf("%+v %v", st, ok)
	}
	if !st.HasMPos || st.MPos.X != 10.5 || st.MPos.Y != -2 || st.Feed != 1200 || st.Spindle != 1000 || !st.HasWCO || st.WCO.Y != 2 {
		t.Fatalf("%+v", st)
	}
	w, _ := ParseStatus("<Idle|WPos:3.000,4.000,0.000>")
	if !w.HasWPos || w.WPos.Y != 4 || w.HasMPos {
		t.Fatalf("%+v", w)
	}
	for _, bad := range []string{"", "ok", "<>", "Idle|MPos:1,2", "<|MPos:1,2>"} {
		if _, ok := ParseStatus(bad); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestParseLineKinds(t *testing.T) {
	cases := map[string]Kind{
		"ok": KindOK, "error:20": KindError, "ALARM:3": KindAlarm, "<Idle|MPos:0,0,0>": KindStatus,
		"Grbl 1.1f ['$' for help]": KindWelcome, "[MSG:Caution: Unlocked]": KindMessage, "$0=10": KindOther, "garbage": KindOther,
	}
	for line, want := range cases {
		if got := ParseLine(line).Kind; got != want {
			t.Errorf("%q: kind %v want %v", line, got, want)
		}
	}
	if r := ParseLine("error:20"); r.Code != 20 || r.Text == "error:20" {
		t.Errorf("error text: %+v", r)
	}
	if r := ParseLine("ALARM:3"); r.Code != 3 {
		t.Errorf("alarm: %+v", r)
	}
}

func TestStreamerCharacterCounting(t *testing.T) {
	lines := []string{"G1 X10 Y10", "G1 X20 Y20", "G1 X30 Y30", "G1 X40 Y40"} // 10 chars => 11 bytes each
	s := NewStreamer(lines, 25)
	var sent []string
	for {
		l, ok := s.Next()
		if !ok {
			break
		}
		sent = append(sent, l)
	}
	if len(sent) != 2 || s.InFlight() != 2 {
		t.Fatalf("only 2 lines (22 bytes) fit in 25: sent %v", sent)
	}
	if i, ok := s.Ack(); !ok || i != 0 {
		t.Fatalf("ack %d %v", i, ok)
	}
	if _, ok := s.Next(); !ok {
		t.Fatal("space freed, next line must go")
	}
	if _, ok := s.Next(); ok {
		t.Fatal("buffer is full again")
	}
	s.Ack()
	s.Ack()
	s.Next()
	s.Ack()
	if !s.Done() || s.Acked() != 4 || s.Sent() != 4 {
		t.Fatalf("done=%v acked=%d sent=%d", s.Done(), s.Acked(), s.Sent())
	}
	if _, ok := s.Ack(); ok {
		t.Fatal("ack with nothing in flight")
	}
}

func TestStreamerOversizeLineDoesNotStall(t *testing.T) {
	long := "G1 X1.000000000000000000000000000000000000000000000000000000000000"
	s := NewStreamer([]string{long, "M5"}, 20)
	if _, ok := s.Next(); !ok {
		t.Fatal("an oversize line goes alone")
	}
	if _, ok := s.Next(); ok {
		t.Fatal("must wait for the oversize line's ack")
	}
	s.Ack()
	if l, ok := s.Next(); !ok || l != "M5" {
		t.Fatal("stream continues after the ack")
	}
}
