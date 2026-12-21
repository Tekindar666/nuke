package projects

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var statuses = []string{"idea", "active", "paused", "done", "archived"}

const briefTemplate = "## Description\n\n## Features\n\n## Roadmap\n\n## Goals\n"

var (
	errNotFound  = errors.New("project not found")
	errDuplicate = errors.New("a project with this slug already exists")
)

// invalidError is bad input from the client (400).
type invalidError string

func (e invalidError) Error() string { return string(e) }

type Meta struct {
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Repo      string    `json:"repo"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Project struct {
	Meta
	Brief    string `json:"brief"`
	Progress string `json:"progress"`
}

// Nil fields are left unchanged.
type metaPatch struct {
	Name   *string `json:"name"`
	Status *string `json:"status"`
	Repo   *string `json:"repo"`
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

const schema = `CREATE TABLE IF NOT EXISTS projects (
	slug       TEXT PRIMARY KEY,
	name       TEXT NOT NULL,
	status     TEXT NOT NULL,
	repo       TEXT NOT NULL DEFAULT '',
	brief      TEXT NOT NULL DEFAULT '',
	progress   TEXT NOT NULL DEFAULT '',
	updated_at INTEGER NOT NULL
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

// slugify lowercases name and turns every run of characters outside a-z0-9 into one "-".
func slugify(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	return b.String()
}

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", invalidError("name is required")
	}
	return name, nil
}

func validStatus(status string) error {
	if !slices.Contains(statuses, status) {
		return invalidError("status must be one of: " + strings.Join(statuses, ", "))
	}
	return nil
}

func validRepo(repo string) (string, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return "", nil
	}
	u, err := url.Parse(repo)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", invalidError("repo must be an http(s) URL")
	}
	return repo, nil
}

func (s *Store) stamp() int64 { return s.now().UnixMilli() }

const metaCols = "slug, name, status, repo, updated_at"

type scanner interface{ Scan(...any) error }

func scanMeta(row scanner, extra ...any) (Meta, error) {
	var m Meta
	var updated int64
	err := row.Scan(append([]any{&m.Slug, &m.Name, &m.Status, &m.Repo, &updated}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return m, errNotFound
	}
	m.UpdatedAt = time.UnixMilli(updated)
	return m, err
}

// list returns projects, newest change first. An empty status means all statuses.
func (s *Store) list(status string) ([]Meta, error) {
	q := "SELECT " + metaCols + " FROM projects"
	var args []any
	if status != "" {
		if err := validStatus(status); err != nil {
			return nil, err
		}
		q += " WHERE status = ?"
		args = append(args, status)
	}
	rows, err := s.db.Query(q+" ORDER BY updated_at DESC, slug", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	projects := []Meta{}
	for rows.Next() {
		m, err := scanMeta(rows)
		if err != nil {
			return nil, err
		}
		projects = append(projects, m)
	}
	return projects, rows.Err()
}

func (s *Store) create(name, status, repo string, brief *string) (Meta, error) {
	name, err := validName(name)
	if err != nil {
		return Meta{}, err
	}
	if status == "" {
		status = "idea"
	}
	if err := validStatus(status); err != nil {
		return Meta{}, err
	}
	if repo, err = validRepo(repo); err != nil {
		return Meta{}, err
	}
	slug := slugify(name)
	if slug == "" {
		return Meta{}, invalidError("name needs at least one letter or digit")
	}
	// /projects/new is the web form, so a project page with this slug would be unreachable.
	if slug == "new" {
		return Meta{}, invalidError(`the slug "new" is reserved, pick another name`)
	}
	b := briefTemplate
	if brief != nil {
		b = *brief
	}
	res, err := s.db.Exec(`INSERT INTO projects (slug, name, status, repo, brief, updated_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (slug) DO NOTHING`,
		slug, name, status, repo, b, s.stamp())
	if err != nil {
		return Meta{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return Meta{}, err
	} else if n == 0 {
		return Meta{}, fmt.Errorf("%w: %s", errDuplicate, slug)
	}
	return s.meta(slug)
}

func (s *Store) meta(slug string) (Meta, error) {
	return scanMeta(s.db.QueryRow("SELECT "+metaCols+" FROM projects WHERE slug = ?", slug))
}

func (s *Store) get(slug string) (Project, error) {
	var p Project
	m, err := scanMeta(s.db.QueryRow("SELECT "+metaCols+", brief, progress FROM projects WHERE slug = ?", slug),
		&p.Brief, &p.Progress)
	p.Meta = m
	return p, err
}

func (s *Store) update(slug string, p metaPatch) (Meta, error) {
	if p.Name != nil {
		name, err := validName(*p.Name)
		if err != nil {
			return Meta{}, err
		}
		p.Name = &name
	}
	if p.Status != nil {
		if err := validStatus(*p.Status); err != nil {
			return Meta{}, err
		}
	}
	if p.Repo != nil {
		repo, err := validRepo(*p.Repo)
		if err != nil {
			return Meta{}, err
		}
		p.Repo = &repo
	}
	return scanMeta(s.db.QueryRow(`UPDATE projects SET
		name = COALESCE(?, name), status = COALESCE(?, status), repo = COALESCE(?, repo), updated_at = ?
		WHERE slug = ? RETURNING `+metaCols,
		p.Name, p.Status, p.Repo, s.stamp(), slug))
}

func (s *Store) delete(slug string) error {
	return s.exec("DELETE FROM projects WHERE slug = ?", slug)
}

func (s *Store) setBrief(slug, brief string) error {
	return s.exec("UPDATE projects SET brief = ?, updated_at = ? WHERE slug = ?", brief, s.stamp(), slug)
}

func (s *Store) setProgress(slug, progress string) error {
	return s.exec("UPDATE projects SET progress = ?, updated_at = ? WHERE slug = ?", progress, s.stamp(), slug)
}

// appendProgress adds entry under a "## <date time>" heading, with a blank line before it.
func (s *Store) appendProgress(slug, entry string) error {
	entry = strings.TrimRight(entry, "\r\n\t ")
	if strings.TrimSpace(entry) == "" {
		return invalidError("entry is empty")
	}
	now := s.now()
	section := "## " + now.Format("2006-01-02 15:04") + "\n\n" + entry + "\n"
	// One statement, so concurrent appends can't drop each other's entries.
	return s.exec(`UPDATE projects SET
		progress = CASE WHEN trim(progress, char(9, 10, 13, 32)) = '' THEN ?1
			ELSE rtrim(progress, char(9, 10, 13, 32)) || char(10, 10) || ?1 END,
		updated_at = ?2
		WHERE slug = ?3`, section, now.UnixMilli(), slug)
}

func (s *Store) exec(q string, args ...any) error {
	res, err := s.db.Exec(q, args...)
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
