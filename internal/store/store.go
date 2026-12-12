// Package store persists settings, drawings, plot jobs (with progress, so an
// interrupted plot can be resumed) and macros in SQLite. It uses MyGo's SQLite
// plugin, which needs no cgo.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Store is a SQLite database. It is safe for use from many goroutines.
type Store struct {
	db  *sqlite.DB
	ctx context.Context
}

var migrations = []string{
	`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
	`CREATE TABLE drawings (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		source TEXT NOT NULL,
		data BLOB NOT NULL,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL)`,
	`CREATE TABLE jobs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		drawing_id INTEGER REFERENCES drawings(id) ON DELETE SET NULL,
		name TEXT NOT NULL,
		gcode TEXT NOT NULL,
		total_lines INTEGER NOT NULL,
		acked_lines INTEGER NOT NULL DEFAULT 0,
		status TEXT NOT NULL,
		error TEXT NOT NULL DEFAULT '',
		started_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL)`,
	`CREATE INDEX jobs_updated ON jobs(updated_at DESC)`,
	`CREATE TABLE macros (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		body TEXT NOT NULL,
		sort INTEGER NOT NULL DEFAULT 0)`,
}

// DefaultMacros are created on first run (LY Drawbot pen commands).
var DefaultMacros = []Macro{
	{Name: "Pen up", Body: "M5", Sort: 1},
	{Name: "Pen down", Body: "M3 S1000", Sort: 2},
	{Name: "Pen test", Body: "M3 S1000\nG4 P0.5\nM5", Sort: 3},
	{Name: "Unlock", Body: "$X", Sort: 4},
	{Name: "Go to origin", Body: "M5\nG90\nG1 X0 Y0 F3000", Sort: 5},
}

// Open opens (creating if needed) the database at path, or ":memory:".
func Open(path string) (*Store, error) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, path, sqlite.OpenOptions{})
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	s := &Store{db: db, ctx: ctx}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	if _, err := s.db.Execute(s.ctx, `CREATE TABLE IF NOT EXISTS schema_version (v INTEGER NOT NULL)`); err != nil {
		return err
	}
	rows, err := s.db.Query(s.ctx, `SELECT v FROM schema_version`)
	if err != nil {
		return err
	}
	cur := 0
	if len(rows.Values) > 0 {
		cur = int(rows.Values[0][0].(int64))
	} else if _, err := s.db.Execute(s.ctx, `INSERT INTO schema_version(v) VALUES (0)`); err != nil {
		return err
	}
	if cur > len(migrations) {
		return fmt.Errorf("database schema %d is newer than this app (%d)", cur, len(migrations))
	}
	for i := cur; i < len(migrations); i++ {
		_, err := s.db.Transaction(s.ctx, []sqlite.Statement{
			{SQL: migrations[i]},
			{SQL: `UPDATE schema_version SET v = ?`, Args: []any{i + 1}},
		})
		if err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	if cur == 0 {
		for _, m := range DefaultMacros {
			m := m
			if err := s.SaveMacro(&m); err != nil {
				return err
			}
		}
	}
	return nil
}

func now() int64 { return time.Now().Unix() }

// ---------------------------------------------------------------- settings

// SetSetting stores a string setting.
func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Execute(s.ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// GetSetting returns a setting or def when unset.
func (s *Store) GetSetting(key, def string) (string, error) {
	r, err := s.db.Query(s.ctx, `SELECT value FROM settings WHERE key = ?`, key)
	if err != nil {
		return def, err
	}
	if len(r.Values) == 0 {
		return def, nil
	}
	return r.Values[0][0].(string), nil
}

// SetJSON stores any JSON-encodable value.
func (s *Store) SetJSON(key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.SetSetting(key, string(b))
}

// GetJSON loads a value stored with SetJSON; ok is false when the key is unset.
func (s *Store) GetJSON(key string, v any) (ok bool, err error) {
	str, err := s.GetSetting(key, "")
	if err != nil || str == "" {
		return false, err
	}
	return true, json.Unmarshal([]byte(str), v)
}

// ---------------------------------------------------------------- drawings

// Drawing is a saved piece of artwork. Data is opaque to the store.
type Drawing struct {
	ID        int64
	Name      string
	Source    string // "svg", "image", "generative"
	Data      []byte
	CreatedAt time.Time
	UpdatedAt time.Time
}

// SaveDrawing inserts the drawing (ID == 0) or updates it.
func (s *Store) SaveDrawing(d *Drawing) error {
	t := now()
	if d.ID == 0 {
		r, err := s.db.Execute(s.ctx, `INSERT INTO drawings(name, source, data, created_at, updated_at) VALUES (?,?,?,?,?)`,
			d.Name, d.Source, d.Data, t, t)
		if err != nil {
			return err
		}
		d.ID, d.CreatedAt, d.UpdatedAt = r.LastInsertID, time.Unix(t, 0), time.Unix(t, 0)
		return nil
	}
	r, err := s.db.Execute(s.ctx, `UPDATE drawings SET name=?, source=?, data=?, updated_at=? WHERE id=?`,
		d.Name, d.Source, d.Data, t, d.ID)
	if err != nil {
		return err
	}
	if r.Changes == 0 {
		return ErrNotFound
	}
	d.UpdatedAt = time.Unix(t, 0)
	return nil
}

// ListDrawings returns drawings newest first, without their data.
func (s *Store) ListDrawings() ([]Drawing, error) {
	r, err := s.db.Query(s.ctx, `SELECT id, name, source, created_at, updated_at FROM drawings ORDER BY updated_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	out := make([]Drawing, 0, len(r.Values))
	for _, v := range r.Values {
		out = append(out, Drawing{ID: v[0].(int64), Name: v[1].(string), Source: v[2].(string),
			CreatedAt: time.Unix(v[3].(int64), 0), UpdatedAt: time.Unix(v[4].(int64), 0)})
	}
	return out, nil
}

// GetDrawing loads one drawing with its data.
func (s *Store) GetDrawing(id int64) (Drawing, error) {
	r, err := s.db.Query(s.ctx, `SELECT id, name, source, data, created_at, updated_at FROM drawings WHERE id = ?`, id)
	if err != nil {
		return Drawing{}, err
	}
	if len(r.Values) == 0 {
		return Drawing{}, ErrNotFound
	}
	v := r.Values[0]
	return Drawing{ID: v[0].(int64), Name: v[1].(string), Source: v[2].(string), Data: v[3].([]byte),
		CreatedAt: time.Unix(v[4].(int64), 0), UpdatedAt: time.Unix(v[5].(int64), 0)}, nil
}

// DeleteDrawing removes a drawing; jobs made from it are kept.
func (s *Store) DeleteDrawing(id int64) error {
	r, err := s.db.Execute(s.ctx, `DELETE FROM drawings WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if r.Changes == 0 {
		return ErrNotFound
	}
	return nil
}

// -------------------------------------------------------------------- jobs

// Job statuses.
const (
	JobRunning = "running"
	JobPaused  = "paused"
	JobStopped = "stopped"
	JobFailed  = "failed"
	JobDone    = "done"
)

// Job is one plot with its G-code and progress.
type Job struct {
	ID        int64
	DrawingID int64 // 0 when unknown
	Name      string
	GCode     string
	Total     int
	Acked     int
	Status    string
	Error     string
	StartedAt time.Time
	UpdatedAt time.Time
}

// Resumable reports whether the job stopped before it finished.
func (j Job) Resumable() bool { return j.Status != JobDone && j.Acked < j.Total }

// CreateJob inserts a running job.
func (s *Store) CreateJob(j *Job) error {
	t := now()
	var drawing any
	if j.DrawingID != 0 {
		drawing = j.DrawingID
	}
	if j.Status == "" {
		j.Status = JobRunning
	}
	r, err := s.db.Execute(s.ctx, `INSERT INTO jobs(drawing_id, name, gcode, total_lines, acked_lines, status, error, started_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)`, drawing, j.Name, j.GCode, j.Total, j.Acked, j.Status, j.Error, t, t)
	if err != nil {
		return err
	}
	j.ID, j.StartedAt, j.UpdatedAt = r.LastInsertID, time.Unix(t, 0), time.Unix(t, 0)
	return nil
}

// UpdateJob records progress and status.
func (s *Store) UpdateJob(id int64, acked int, status, errText string) error {
	r, err := s.db.Execute(s.ctx, `UPDATE jobs SET acked_lines=?, status=?, error=?, updated_at=? WHERE id=?`,
		acked, status, errText, now(), id)
	if err != nil {
		return err
	}
	if r.Changes == 0 {
		return ErrNotFound
	}
	return nil
}

const jobCols = `id, COALESCE(drawing_id, 0), name, gcode, total_lines, acked_lines, status, error, started_at, updated_at`

func scanJob(v []any) Job {
	return Job{ID: v[0].(int64), DrawingID: v[1].(int64), Name: v[2].(string), GCode: v[3].(string),
		Total: int(v[4].(int64)), Acked: int(v[5].(int64)), Status: v[6].(string), Error: v[7].(string),
		StartedAt: time.Unix(v[8].(int64), 0), UpdatedAt: time.Unix(v[9].(int64), 0)}
}

// GetJob loads a job.
func (s *Store) GetJob(id int64) (Job, error) {
	r, err := s.db.Query(s.ctx, `SELECT `+jobCols+` FROM jobs WHERE id = ?`, id)
	if err != nil {
		return Job{}, err
	}
	if len(r.Values) == 0 {
		return Job{}, ErrNotFound
	}
	return scanJob(r.Values[0]), nil
}

// ListJobs returns the most recent jobs, newest first (G-code omitted to stay small).
func (s *Store) ListJobs(limit int) ([]Job, error) {
	if limit <= 0 {
		limit = 50
	}
	r, err := s.db.Query(s.ctx, `SELECT id, COALESCE(drawing_id, 0), name, '', total_lines, acked_lines, status, error, started_at, updated_at
		FROM jobs ORDER BY updated_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(r.Values))
	for _, v := range r.Values {
		out = append(out, scanJob(v))
	}
	return out, nil
}

// LatestResumable returns the newest job that did not finish, or ErrNotFound.
func (s *Store) LatestResumable() (Job, error) {
	r, err := s.db.Query(s.ctx, `SELECT `+jobCols+` FROM jobs WHERE status != 'done' AND acked_lines < total_lines
		ORDER BY updated_at DESC, id DESC LIMIT 1`)
	if err != nil {
		return Job{}, err
	}
	if len(r.Values) == 0 {
		return Job{}, ErrNotFound
	}
	return scanJob(r.Values[0]), nil
}

// DeleteJob removes a job.
func (s *Store) DeleteJob(id int64) error {
	r, err := s.db.Execute(s.ctx, `DELETE FROM jobs WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if r.Changes == 0 {
		return ErrNotFound
	}
	return nil
}

// ------------------------------------------------------------------ macros

// Macro is a named block of G-code lines run from the Machine panel.
type Macro struct {
	ID   int64
	Name string
	Body string
	Sort int
}

// ListMacros returns macros in display order.
func (s *Store) ListMacros() ([]Macro, error) {
	r, err := s.db.Query(s.ctx, `SELECT id, name, body, sort FROM macros ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	out := make([]Macro, 0, len(r.Values))
	for _, v := range r.Values {
		out = append(out, Macro{ID: v[0].(int64), Name: v[1].(string), Body: v[2].(string), Sort: int(v[3].(int64))})
	}
	return out, nil
}

// SaveMacro inserts (ID == 0) or updates a macro. Names are unique.
func (s *Store) SaveMacro(m *Macro) error {
	if m.Name == "" {
		return errors.New("macro needs a name")
	}
	if m.ID == 0 {
		r, err := s.db.Execute(s.ctx, `INSERT INTO macros(name, body, sort) VALUES (?,?,?)`, m.Name, m.Body, m.Sort)
		if err != nil {
			return err
		}
		m.ID = r.LastInsertID
		return nil
	}
	r, err := s.db.Execute(s.ctx, `UPDATE macros SET name=?, body=?, sort=? WHERE id=?`, m.Name, m.Body, m.Sort, m.ID)
	if err != nil {
		return err
	}
	if r.Changes == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteMacro removes a macro.
func (s *Store) DeleteMacro(id int64) error {
	r, err := s.db.Execute(s.ctx, `DELETE FROM macros WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if r.Changes == 0 {
		return ErrNotFound
	}
	return nil
}
