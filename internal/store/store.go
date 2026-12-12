// Package store keeps the app's settings, its drawings and the progress of the
// job being plotted in one SQLite file, so a plot can pick up where it stopped
// after a restart or a crash.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // the pure Go SQLite driver, no cgo needed
)

// Settings are the machine and pen settings the app remembers.
type Settings struct {
	Port        string
	Baud        int
	Page        string
	Margin      float64
	TravelFeed  float64
	DrawFeed    float64
	PenDown     string
	PenUp       string
	PenDwell    float64
	LiftDwell   float64
	Optimize    bool
	Reorder     bool
	Join        bool
	Simplify    bool
	SimSpeed    float64
	LastDrawing int64
}

// DefaultSettings returns the settings a new install starts with: A4 paper, a
// 5 mm margin, and the LY Drawbot's servo commands.
func DefaultSettings() Settings {
	return Settings{
		Port:       "",
		Baud:       115200,
		Page:       "A4",
		Margin:     5,
		TravelFeed: 3000,
		DrawFeed:   750,
		PenDown:    "M3 S1000",
		PenUp:      "M5",
		PenDwell:   0.2,
		LiftDwell:  0.1,
		Optimize:   true,
		Reorder:    true,
		Join:       true,
		Simplify:   true,
		SimSpeed:   1,
	}
}

// Drawing is one imported artwork and the G-code made from it.
type Drawing struct {
	ID        int64
	Name      string
	Source    string // the SVG text, or the file path when too long
	GCode     []string
	Strokes   int
	DrawMM    float64
	CreatedAt time.Time

	// Progress is where the plot stopped: the index of the last line the
	// controller took, and the pen position there.
	LastLine int
	LastX    float64
	LastY    float64
	Status   string
}

// Job states.
const (
	StatusReady    = "ready"
	StatusRunning  = "running"
	StatusPaused   = "paused"
	StatusDone     = "done"
	StatusFailed   = "failed"
	StatusStopped  = "stopped"
	StatusImported = "converted"
)

// Store is the SQLite database.
type Store struct {
	db   *sql.DB
	path string
}

// Open opens the database at path, creating the file and its tables when they
// are not there yet.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	// One writer: SQLite locks the whole file for a write anyway, and the app
	// writes from one goroutine at a time.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Path returns the file the store writes to.
func (s *Store) Path() string { return s.path }

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// migrate makes the tables the app needs, if they are not there. A database
// from an older build may hold a settings table with other columns, so it is
// moved aside and the current table is made.
func (s *Store) migrate() error {
	if err := s.upgradeSettings(); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	const schema = `
CREATE TABLE IF NOT EXISTS settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS drawings (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL,
  source     TEXT NOT NULL DEFAULT '',
  gcode      TEXT NOT NULL DEFAULT '',
  strokes    INTEGER NOT NULL DEFAULT 0,
  draw_mm    REAL NOT NULL DEFAULT 0,
  created_at TIMESTAMP NOT NULL
);
CREATE TABLE IF NOT EXISTS progress (
  drawing_id INTEGER PRIMARY KEY REFERENCES drawings(id) ON DELETE CASCADE,
  last_line  INTEGER NOT NULL DEFAULT 0,
  last_x     REAL NOT NULL DEFAULT 0,
  last_y     REAL NOT NULL DEFAULT 0,
  status     TEXT NOT NULL DEFAULT 'ready',
  updated_at TIMESTAMP NOT NULL
);
CREATE TABLE IF NOT EXISTS console (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  at   TIMESTAMP NOT NULL,
  dir  TEXT NOT NULL,
  line TEXT NOT NULL
);`
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}

// upgradeSettings moves an old settings table out of the way when it does not
// have the key and value columns this build writes. The old table is kept as
// settings_legacy, so its data is not lost.
func (s *Store) upgradeSettings() error {
	var tables int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
  WHERE type = 'table' AND name = 'settings'`).Scan(&tables); err != nil {
		return err
	}
	if tables == 0 {
		return nil
	}
	var cols int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('settings')
  WHERE name IN ('key', 'value')`).Scan(&cols); err != nil {
		return err
	}
	if cols == 2 {
		return nil
	}
	if _, err := s.db.Exec(`DROP TABLE IF EXISTS settings_legacy`); err != nil {
		return err
	}
	_, err := s.db.Exec(`ALTER TABLE settings RENAME TO settings_legacy`)
	return err
}

// Drawings returns every drawing, newest first.
func (s *Store) Drawings() ([]Drawing, error) {
	rows, err := s.db.Query(`SELECT d.id, d.name, d.strokes, d.draw_mm, d.created_at,
  COALESCE(p.last_line, 0), COALESCE(p.last_x, 0), COALESCE(p.last_y, 0), COALESCE(p.status, 'ready')
  FROM drawings d LEFT JOIN progress p ON p.drawing_id = d.id ORDER BY d.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Drawing
	for rows.Next() {
		var d Drawing
		if err := rows.Scan(&d.ID, &d.Name, &d.Strokes, &d.DrawMM, &d.CreatedAt,
			&d.LastLine, &d.LastX, &d.LastY, &d.Status); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SaveDrawing writes a new drawing and returns it with its ID set.
func (s *Store) SaveDrawing(d Drawing) (Drawing, error) {
	if d.Name == "" {
		d.Name = "Untitled"
	}
	if d.CreatedAt.IsZero() {
		d.CreatedAt = time.Now()
	}
	res, err := s.db.Exec(`INSERT INTO drawings (name, source, gcode, strokes, draw_mm, created_at)
  VALUES (?, ?, ?, ?, ?, ?)`, d.Name, d.Source, joinLines(d.GCode), d.Strokes, d.DrawMM, d.CreatedAt)
	if err != nil {
		return Drawing{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Drawing{}, err
	}
	d.ID = id
	if _, err := s.db.Exec(`INSERT INTO progress (drawing_id, status, updated_at) VALUES (?, ?, ?)`,
		id, StatusImported, time.Now()); err != nil {
		return Drawing{}, err
	}
	return d, nil
}

// LoadDrawing returns a drawing with its G-code.
func (s *Store) LoadDrawing(id int64) (Drawing, error) {
	var (
		d     Drawing
		gcode string
	)
	err := s.db.QueryRow(`SELECT id, name, source, gcode, strokes, draw_mm, created_at
  FROM drawings WHERE id = ?`, id).
		Scan(&d.ID, &d.Name, &d.Source, &gcode, &d.Strokes, &d.DrawMM, &d.CreatedAt)
	if err != nil {
		return Drawing{}, err
	}
	d.GCode = splitLines(gcode)
	var updated time.Time
	row := s.db.QueryRow(`SELECT last_line, last_x, last_y, status, updated_at FROM progress WHERE drawing_id = ?`, id)
	if err := row.Scan(&d.LastLine, &d.LastX, &d.LastY, &d.Status, &updated); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Drawing{}, err
	}
	return d, nil
}

// DeleteDrawing removes a drawing and its progress.
func (s *Store) DeleteDrawing(id int64) error {
	_, err := s.db.Exec(`DELETE FROM drawings WHERE id = ?`, id)
	return err
}

// SetProgress records where a plot stopped.
func (s *Store) SetProgress(id int64, line int, x, y float64, status string) error {
	_, err := s.db.Exec(`INSERT INTO progress (drawing_id, last_line, last_x, last_y, status, updated_at)
  VALUES (?, ?, ?, ?, ?, ?)
  ON CONFLICT(drawing_id) DO UPDATE SET last_line=excluded.last_line, last_x=excluded.last_x,
    last_y=excluded.last_y, status=excluded.status, updated_at=excluded.updated_at`,
		id, line, x, y, status, time.Now())
	return err
}

// UnfinishedDrawing returns the newest drawing that stopped part way, so the
// app can offer to resume it.
func (s *Store) UnfinishedDrawing() (Drawing, bool) {
	var id int64
	err := s.db.QueryRow(`SELECT drawing_id FROM progress
  WHERE status IN (?, ?) ORDER BY updated_at DESC LIMIT 1`, StatusRunning, StatusPaused).Scan(&id)
	if err != nil {
		return Drawing{}, false
	}
	d, err := s.LoadDrawing(id)
	if err != nil {
		return Drawing{}, false
	}
	return d, true
}

// Settings returns the saved settings with the defaults filled in for the
// keys that are missing.
func (s *Store) Settings() (Settings, error) {
	out := DefaultSettings()
	rows, err := s.db.Query("SELECT key, value FROM settings")
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return out, err
		}
		out.apply(k, v)
	}
	return out, rows.Err()
}

// SaveSettings writes every setting.
func (s *Store) SaveSettings(v Settings) error {
	m := v.fields()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, val := range m {
		if _, err := tx.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
      ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, val); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LogConsole keeps a line of the serial console.
func (s *Store) LogConsole(dir, line string) {
	_, _ = s.db.Exec(`INSERT INTO console (at, dir, line) VALUES (?, ?, ?)`, time.Now(), dir, line)
	// Keep the log small: only the last thousand lines are of use.
	_, _ = s.db.Exec(`DELETE FROM console WHERE id <= (SELECT MAX(id) - 1000 FROM console)`)
}

// Console returns the newest console lines, oldest first.
func (s *Store) Console(limit int) ([]string, error) {
	rows, err := s.db.Query(`SELECT dir || ' ' || line FROM console ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, err
		}
		out = append([]string{line}, out...)
	}
	return out, rows.Err()
}

func joinLines(lines []string) string {
	var out []byte
	for _, l := range lines {
		out = append(out, l...)
		out = append(out, '\n')
	}
	return string(out)
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}
