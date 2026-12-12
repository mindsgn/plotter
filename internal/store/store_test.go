package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestSettings(t *testing.T) {
	s := open(t)
	if v, _ := s.GetSetting("baud", "115200"); v != "115200" {
		t.Fatalf("default %q", v)
	}
	s.SetSetting("baud", "9600")
	s.SetSetting("baud", "250000")
	if v, _ := s.GetSetting("baud", ""); v != "250000" {
		t.Fatalf("upsert %q", v)
	}
	type cfg struct {
		Page   string
		Margin float64
	}
	if err := s.SetJSON("cfg", cfg{"A4", 10}); err != nil {
		t.Fatal(err)
	}
	var got cfg
	if ok, err := s.GetJSON("cfg", &got); !ok || err != nil || got.Page != "A4" || got.Margin != 10 {
		t.Fatalf("%v %v %+v", ok, err, got)
	}
	if ok, _ := s.GetJSON("missing", &got); ok {
		t.Fatal("missing key must report ok=false")
	}
}

func TestDrawingsCRUD(t *testing.T) {
	s := open(t)
	d := &Drawing{Name: "spiral", Source: "generative", Data: []byte{0, 1, 2, 255}}
	if err := s.SaveDrawing(d); err != nil || d.ID == 0 {
		t.Fatalf("%v %+v", err, d)
	}
	d.Name = "spiral 2"
	if err := s.SaveDrawing(d); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetDrawing(d.ID)
	if err != nil || got.Name != "spiral 2" || len(got.Data) != 4 || got.Data[3] != 255 {
		t.Fatalf("%v %+v", err, got)
	}
	list, _ := s.ListDrawings()
	if len(list) != 1 || list[0].Data != nil {
		t.Fatalf("list %+v", list)
	}
	if err := s.DeleteDrawing(d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDrawing(d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if err := s.SaveDrawing(&Drawing{ID: 999, Name: "x", Source: "svg"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update of a missing row: %v", err)
	}
}

func TestJobProgressAndResume(t *testing.T) {
	s := open(t)
	if _, err := s.LatestResumable(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	d := &Drawing{Name: "d", Source: "svg", Data: []byte("x")}
	s.SaveDrawing(d)
	j := &Job{DrawingID: d.ID, Name: "plot 1", GCode: "G21\nG90\nM5", Total: 100}
	if err := s.CreateJob(j); err != nil {
		t.Fatal(err)
	}
	s.UpdateJob(j.ID, 42, JobStopped, "")
	r, err := s.LatestResumable()
	if err != nil || r.ID != j.ID || r.Acked != 42 || !r.Resumable() || r.GCode != "G21\nG90\nM5" || r.DrawingID != d.ID {
		t.Fatalf("%v %+v", err, r)
	}
	s.UpdateJob(j.ID, 100, JobDone, "")
	if _, err := s.LatestResumable(); !errors.Is(err, ErrNotFound) {
		t.Fatal("a finished job must not be resumable")
	}
	// deleting the drawing keeps the job
	s.DeleteDrawing(d.ID)
	if got, err := s.GetJob(j.ID); err != nil || got.DrawingID != 0 {
		t.Fatalf("%v %+v", err, got)
	}
	jobs, _ := s.ListJobs(10)
	if len(jobs) != 1 || jobs[0].GCode != "" {
		t.Fatalf("%+v", jobs)
	}
	if err := s.DeleteJob(j.ID); err != nil {
		t.Fatal(err)
	}
}

func TestMacrosSeededOnceAndEditable(t *testing.T) {
	s := open(t)
	ms, _ := s.ListMacros()
	if len(ms) != len(DefaultMacros) || ms[0].Name != "Pen up" || ms[0].Body != "M5" {
		t.Fatalf("%+v", ms)
	}
	m := Macro{Name: "Pen up", Body: "x"}
	if err := s.SaveMacro(&m); err == nil {
		t.Fatal("duplicate names must be rejected")
	}
	n := Macro{Name: "Corner", Body: "G1 X0 Y297", Sort: 9}
	if err := s.SaveMacro(&n); err != nil || n.ID == 0 {
		t.Fatal(err)
	}
	n.Body = "G1 X0 Y200"
	s.SaveMacro(&n)
	s.DeleteMacro(ms[0].ID)
	ms, _ = s.ListMacros()
	if len(ms) != len(DefaultMacros) || ms[len(ms)-1].Body != "G1 X0 Y200" {
		t.Fatalf("%+v", ms)
	}
	if err := s.SaveMacro(&Macro{}); err == nil {
		t.Fatal("empty name")
	}
}

func TestPersistsAcrossReopenWithoutReseeding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plotter.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.SetSetting("k", "v")
	ms, _ := s.ListMacros()
	s.DeleteMacro(ms[0].ID)
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if v, _ := s2.GetSetting("k", ""); v != "v" {
		t.Fatal("setting lost")
	}
	if ms2, _ := s2.ListMacros(); len(ms2) != len(DefaultMacros)-1 {
		t.Fatalf("defaults were re-seeded: %d", len(ms2))
	}
}
