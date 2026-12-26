package screentime

import (
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// maxSeconds is the longest local day: 25 hours, when the clocks go back.
const maxSeconds = 25 * 60 * 60

// invalidError is bad input from the client (400).
type invalidError string

func (e invalidError) Error() string { return string(e) }

// Row is the time spent in one app on one device and day. Detail is "" for plain app time, or a
// domain for browser time. An app's total is the sum of its rows.
type Row struct {
	App     string
	Detail  string
	Seconds float64
}

type Device struct {
	Name   string
	SentAt time.Time
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

const schema = `
CREATE TABLE IF NOT EXISTS usage (
	day     TEXT NOT NULL,
	device  TEXT NOT NULL,
	app     TEXT NOT NULL,
	detail  TEXT NOT NULL,
	seconds REAL NOT NULL,
	PRIMARY KEY (day, device, app, detail)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS devices (
	name    TEXT PRIMARY KEY,
	sent_at INTEGER NOT NULL
)`

// Open opens the SQLite database at path and creates the schema if needed.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	// One connection serializes writes, so SQLite never returns "database is locked".
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	return &Store{db: db, now: time.Now}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func validate(device, day string, rows []Row) error {
	if strings.TrimSpace(device) == "" {
		return invalidError("device is required")
	}
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		return invalidError("day must be YYYY-MM-DD")
	}
	type key struct{ app, detail string }
	seen := map[key]bool{}
	for i, r := range rows {
		if strings.TrimSpace(r.App) == "" {
			return invalidError(fmt.Sprintf("row %d: app is required", i))
		}
		if math.IsNaN(r.Seconds) || r.Seconds < 0 || r.Seconds > maxSeconds {
			return invalidError(fmt.Sprintf("row %d: seconds must be between 0 and %d", i, maxSeconds))
		}
		k := key{r.App, r.Detail}
		if seen[k] {
			return invalidError(fmt.Sprintf("row %d: same app and detail as an earlier row", i))
		}
		seen[k] = true
	}
	return nil
}

// Replace makes rows the only data for device and day.
func (s *Store) Replace(device, day string, rows []Row) error {
	if err := validate(device, day, rows); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM usage WHERE day = ? AND device = ?", day, device); err != nil {
		return err
	}
	for _, r := range rows {
		if _, err := tx.Exec("INSERT INTO usage (day, device, app, detail, seconds) VALUES (?, ?, ?, ?, ?)",
			day, device, r.App, r.Detail, r.Seconds); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO devices (name, sent_at) VALUES (?, ?)
		ON CONFLICT (name) DO UPDATE SET sent_at = excluded.sent_at`, device, s.now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) devices() ([]Device, error) {
	rows, err := s.db.Query("SELECT name, sent_at FROM devices ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var devices []Device
	for rows.Next() {
		var d Device
		var sent int64
		if err := rows.Scan(&d.Name, &sent); err != nil {
			return nil, err
		}
		d.SentAt = time.UnixMilli(sent)
		devices = append(devices, d)
	}
	return devices, rows.Err()
}

type dayRow struct {
	Day string
	Row
}

// usage returns the rows from day from to day to, summed over devices. An empty device means all.
func (s *Store) usage(from, to, device string) ([]dayRow, error) {
	rows, err := s.db.Query(`SELECT day, app, detail, SUM(seconds) FROM usage
		WHERE day BETWEEN ?1 AND ?2 AND (?3 = '' OR device = ?3)
		GROUP BY day, app, detail`, from, to, device)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dayRow
	for rows.Next() {
		var r dayRow
		if err := rows.Scan(&r.Day, &r.App, &r.Detail, &r.Seconds); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
