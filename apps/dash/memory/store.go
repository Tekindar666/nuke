package memory

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const maxName = 60

var (
	errNotFound = errors.New("note not found")
	nameRE      = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

// invalidError is bad input from the client (400).
type invalidError string

func (e invalidError) Error() string { return string(e) }

type Note struct {
	Name        string
	Description string
	Confirmed   string // YYYY-MM-DD
	Text        string
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

const schema = `CREATE TABLE IF NOT EXISTS notes (
	name        TEXT PRIMARY KEY,
	description TEXT NOT NULL,
	confirmed   TEXT NOT NULL,
	text        TEXT NOT NULL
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

func validName(name string) error {
	if len(name) > maxName || !nameRE.MatchString(name) {
		return invalidError(fmt.Sprintf(`name must be a-z, 0-9 and single "-" between them, at most %d characters`, maxName))
	}
	// GET /api/memory/guide is the guide, so a note with this name would be unreachable.
	if name == "guide" {
		return invalidError(`the name "guide" is reserved, pick another name`)
	}
	return nil
}

// list returns the notes that contain every word of query, sorted by name.
// An empty query matches all notes.
func (s *Store) list(query string) ([]Note, error) {
	rows, err := s.db.Query("SELECT name, description, confirmed, text FROM notes ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	words := strings.Fields(strings.ToLower(query))
	var notes []Note
	for rows.Next() {
		var n Note
		if err := rows.Scan(&n.Name, &n.Description, &n.Confirmed, &n.Text); err != nil {
			return nil, err
		}
		if n.contains(words) {
			notes = append(notes, n)
		}
	}
	return notes, rows.Err()
}

// contains expects lowercase words. Matching is done in Go because SQLite's LIKE
// ignores case only for ASCII.
func (n Note) contains(words []string) bool {
	all := strings.ToLower(n.Name + "\n" + n.Description + "\n" + n.Text)
	for _, w := range words {
		if !strings.Contains(all, w) {
			return false
		}
	}
	return true
}

func (s *Store) get(name string) (Note, error) {
	n := Note{Name: name}
	err := s.db.QueryRow("SELECT description, confirmed, text FROM notes WHERE name = ?", name).
		Scan(&n.Description, &n.Confirmed, &n.Text)
	if errors.Is(err, sql.ErrNoRows) {
		return n, errNotFound
	}
	return n, err
}

// save creates or replaces the note called name from its document.
func (s *Store) save(name, doc string) (created bool, err error) {
	if err := validName(name); err != nil {
		return false, err
	}
	n, err := parseNote(doc, s.now().Format(time.DateOnly))
	if err != nil {
		return false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec("UPDATE notes SET description = ?, confirmed = ?, text = ? WHERE name = ?",
		n.Description, n.Confirmed, n.Text, name)
	if err != nil {
		return false, err
	}
	updated, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if updated == 0 {
		if _, err := tx.Exec("INSERT INTO notes (name, description, confirmed, text) VALUES (?, ?, ?, ?)",
			name, n.Description, n.Confirmed, n.Text); err != nil {
			return false, err
		}
	}
	return updated == 0, tx.Commit()
}

func (s *Store) delete(name string) error {
	res, err := s.db.Exec("DELETE FROM notes WHERE name = ?", name)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return errNotFound
	}
	return nil
}
