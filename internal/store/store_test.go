package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "plotter.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestDefaults(t *testing.T) {
	s := open(t)
	got, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if got.Page != "A4" {
		t.Errorf("page %q, want A4", got.Page)
	}
	if got.Baud != 115200 || got.DrawFeed != 750 || got.PenDown != "M3 S1000" {
		t.Errorf("defaults %+v", got)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	s := open(t)
	in := DefaultSettings()
	in.Port = "/dev/ttyUSB0"
	in.Baud = 9600
	in.Page = "A3"
	in.DrawFeed = 1200
	in.Join = false
	in.SimSpeed = 4
	if err := s.SaveSettings(in); err != nil {
		t.Fatal(err)
	}
	out, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Errorf("got %+v, want %+v", out, in)
	}
	if !strings.Contains(out.Describe(), "A3") {
		t.Errorf("describe %q", out.Describe())
	}
}

func TestDrawingSaveLoadAndProgress(t *testing.T) {
	s := open(t)
	d, err := s.SaveDrawing(Drawing{Name: "square.svg", GCode: []string{"G21", "G90"}, Strokes: 4, DrawMM: 40})
	if err != nil {
		t.Fatal(err)
	}
	if d.ID == 0 {
		t.Fatal("no ID assigned")
	}
	got, err := s.LoadDrawing(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.GCode) != 2 || got.GCode[0] != "G21" {
		t.Errorf("gcode %v", got.GCode)
	}
	if got.Status != StatusImported {
		t.Errorf("status %q", got.Status)
	}
	if err := s.SetProgress(d.ID, 12, 1.5, 2.5, StatusPaused); err != nil {
		t.Fatal(err)
	}
	got, _ = s.LoadDrawing(d.ID)
	if got.LastLine != 12 || got.LastX != 1.5 || got.Status != StatusPaused {
		t.Errorf("progress %+v", got)
	}
	list, err := s.Drawings()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "square.svg" {
		t.Errorf("drawings %v", list)
	}
	if !strings.Contains(list[0].Status, StatusPaused) {
		t.Errorf("list status %q", list[0].Status)
	}
}

func TestUnfinishedDrawing(t *testing.T) {
	s := open(t)
	if _, ok := s.UnfinishedDrawing(); ok {
		t.Fatal("an empty store offered a drawing to resume")
	}
	a, _ := s.SaveDrawing(Drawing{Name: "a"})
	b, _ := s.SaveDrawing(Drawing{Name: "b"})
	_ = s.SetProgress(a.ID, 5, 0, 0, StatusDone)
	_ = s.SetProgress(b.ID, 7, 1, 1, StatusPaused)
	got, ok := s.UnfinishedDrawing()
	if !ok || got.ID != b.ID || got.LastLine != 7 {
		t.Errorf("resume offered %+v, want b at line 7", got)
	}
}

func TestDeleteDrawing(t *testing.T) {
	s := open(t)
	d, _ := s.SaveDrawing(Drawing{Name: "gone"})
	if err := s.DeleteDrawing(d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadDrawing(d.ID); err == nil {
		t.Error("deleted drawing still loads")
	}
}

func TestConsole(t *testing.T) {
	s := open(t)
	s.LogConsole(">", "G21")
	s.LogConsole("<", "ok")
	lines, err := s.Console(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || lines[0] != "> G21" || lines[1] != "< ok" {
		t.Errorf("console %v", lines)
	}
}

// An older build may have made settings with other columns. Opening that
// database must make the current table, not fail on every save.
func TestOldSettingsTableIsUpgraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plotter.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE settings (id INTEGER PRIMARY KEY, port TEXT, baud INTEGER)`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatalf("open an old database: %v", err)
	}
	defer s.Close()
	in := DefaultSettings()
	in.Page = "A3"
	if err := s.SaveSettings(in); err != nil {
		t.Fatalf("save settings after the upgrade: %v", err)
	}
	out, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if out.Page != "A3" {
		t.Errorf("page %q, want A3", out.Page)
	}
}

func TestUnknownPageKeepsDefault(t *testing.T) {
	s := open(t)
	if err := s.SaveSettings(Settings{}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Settings()
	if got.PenDown == "" {
		t.Error("an empty setting wiped the pen command")
	}
}
