package feed

import (
	"database/sql"
	"fmt"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	keepItems = 30 * 24 * time.Hour
	// How long an ID is remembered after its feed stopped listing it.
	keepSeen = 365 * 24 * time.Hour
)

// entry is one item as fetched, already plain text with a safe link.
type entry struct {
	ID, Title, Link, Author, Summary string
	// Published is zero when the feed gives no date.
	Published time.Time
}

type item struct {
	ID                                   int64
	Title, Link, Author, Source, Summary string
	Published                            time.Time
	// ReadAt is zero for an unread item.
	ReadAt time.Time
}

// sourceStatus is a source from the last good sources file and how its last fetch went.
// Times are zero for "never".
type sourceStatus struct {
	Source
	CheckedAt time.Time
	OKAt      time.Time
	Error     string
}

type Store struct {
	db  *sql.DB
	now func() time.Time

	mu      sync.Mutex
	fileErr string
}

// seen has every ID a feed has listed. Items are deleted after 30 days while their feed may list them
// for years, so this is what keeps a deleted item from coming back as new.
const schema = `
CREATE TABLE IF NOT EXISTS sources (
	key        TEXT PRIMARY KEY,
	kind       TEXT NOT NULL,
	name       TEXT NOT NULL,
	url        TEXT NOT NULL,
	position   INTEGER NOT NULL,
	checked_at INTEGER NOT NULL DEFAULT 0,
	ok_at      INTEGER NOT NULL DEFAULT 0,
	error      TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS items (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	source    TEXT NOT NULL,
	item_id   TEXT NOT NULL,
	title     TEXT NOT NULL,
	link      TEXT NOT NULL,
	author    TEXT NOT NULL,
	summary   TEXT NOT NULL,
	published INTEGER NOT NULL,
	read_at   INTEGER,
	UNIQUE (source, item_id)
);
CREATE INDEX IF NOT EXISTS items_published ON items (published DESC, id);
CREATE TABLE IF NOT EXISTS seen (
	source  TEXT NOT NULL,
	item_id TEXT NOT NULL,
	seen_at INTEGER NOT NULL,
	PRIMARY KEY (source, item_id)
) WITHOUT ROWID`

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

// fileError is why the sources file can't be used, or "".
func (s *Store) fileError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fileErr
}

func (s *Store) setFileError(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fileErr = msg
}

// setSources makes list the current sources. Items of a source that's gone are no longer shown, but
// stay until they're 30 days old, so putting the source back also brings back what was read.
func (s *Store) setSources(list []Source) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE sources SET position = -1"); err != nil {
		return err
	}
	for i, src := range list {
		if _, err := tx.Exec(`INSERT INTO sources (key, kind, name, url, position) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (key) DO UPDATE SET kind = excluded.kind, name = excluded.name, position = excluded.position`,
			src.key(), src.Kind, src.Name, src.URL, i); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("DELETE FROM sources WHERE position = -1"); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) sources() ([]sourceStatus, error) {
	rows, err := s.db.Query("SELECT kind, name, url, checked_at, ok_at, error FROM sources ORDER BY position")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []sourceStatus
	for rows.Next() {
		var st sourceStatus
		var checked, ok int64
		if err := rows.Scan(&st.Kind, &st.Name, &st.URL, &checked, &ok, &st.Error); err != nil {
			return nil, err
		}
		st.CheckedAt, st.OKAt = fromUnix(checked), fromUnix(ok)
		list = append(list, st)
	}
	return list, rows.Err()
}

func fromUnix(sec int64) time.Time {
	if sec == 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0)
}

// saveError records a failed fetch. The source's items stay.
func (s *Store) saveError(source, msg string) error {
	_, err := s.db.Exec("UPDATE sources SET checked_at = ?, error = ? WHERE key = ?", s.now().Unix(), msg, source)
	return err
}

// saveEntries records a successful fetch. An item that's already stored gets the new text but keeps
// its date and read state.
func (s *Store) saveEntries(source string, entries []entry) error {
	now := s.now()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range entries {
		if err := saveEntry(tx, source, e, now); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("UPDATE sources SET checked_at = ?1, ok_at = ?1, error = '' WHERE key = ?2", now.Unix(), source); err != nil {
		return err
	}
	return tx.Commit()
}

func saveEntry(tx *sql.Tx, source string, e entry, now time.Time) error {
	res, err := tx.Exec("INSERT INTO seen (source, item_id, seen_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING", source, e.ID, now.Unix())
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		if _, err := tx.Exec("UPDATE seen SET seen_at = ? WHERE source = ? AND item_id = ?", now.Unix(), source, e.ID); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE items SET title = ?, link = ?, author = ?, summary = ? WHERE source = ? AND item_id = ?",
			e.Title, e.Link, e.Author, e.Summary, source, e.ID)
		return err
	}
	published := e.Published
	if published.IsZero() || published.After(now) {
		published = now
	}
	if published.Before(now.Add(-keepItems)) {
		return nil
	}
	_, err = tx.Exec("INSERT INTO items (source, item_id, title, link, author, summary, published) VALUES (?, ?, ?, ?, ?, ?, ?)",
		source, e.ID, e.Title, e.Link, e.Author, e.Summary, published.Unix())
	return err
}

func (s *Store) prune() error {
	now := s.now()
	if _, err := s.db.Exec("DELETE FROM items WHERE published < ?1 AND (read_at IS NULL OR read_at < ?1)", now.Add(-keepItems).Unix()); err != nil {
		return err
	}
	_, err := s.db.Exec("DELETE FROM seen WHERE seen_at < ?", now.Add(-keepSeen).Unix())
	return err
}

// cursor is the position of the last item on a page: its date, or when it was read in the read view.
// The zero cursor is the top of the list.
type cursor struct {
	at, id int64
}

// items returns up to limit items after the cursor: unread ones by date, or with read, the ones read in
// the last 30 days by when they were read, both newest first. An empty kind means all.
// Unread items with the same date keep their feed's order.
func (s *Store) items(kind string, read bool, after cursor, limit int) ([]item, error) {
	at := "i.published"
	if read {
		at = "i.read_at"
	}
	rows, err := s.db.Query(`SELECT i.id, i.title, i.link, i.author, s.name, i.summary, i.published, COALESCE(i.read_at, 0)
		FROM items i JOIN sources s ON s.key = i.source
		WHERE (i.read_at IS NOT NULL) = ?1 AND `+at+` >= ?2 AND (?3 = '' OR s.kind = ?3)
		AND (?5 = 0 OR `+at+` < ?4 OR (`+at+` = ?4 AND i.id > ?5))
		ORDER BY `+at+` DESC, i.id LIMIT ?6`,
		read, s.now().Add(-keepItems).Unix(), kind, after.at, after.id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []item
	for rows.Next() {
		var it item
		var published, readAt int64
		if err := rows.Scan(&it.ID, &it.Title, &it.Link, &it.Author, &it.Source, &it.Summary, &published, &readAt); err != nil {
			return nil, err
		}
		it.Published, it.ReadAt = time.Unix(published, 0), fromUnix(readAt)
		list = append(list, it)
	}
	return list, rows.Err()
}

// markRead reports whether there's such an item. One that's already read keeps its place in the read view.
func (s *Store) markRead(id int64) (bool, error) {
	// Items read within the same second get increasing times, so the read view has them in the right order.
	return s.update(`UPDATE items SET read_at = COALESCE(read_at,
		MAX(?, 1 + COALESCE((SELECT MAX(read_at) FROM items), 0))) WHERE id = ?`, s.now().Unix(), id)
}

// markUnread reports whether there's such an item that the unread view would still show.
func (s *Store) markUnread(id int64) (bool, error) {
	return s.update("UPDATE items SET read_at = NULL WHERE id = ? AND published >= ?", id, s.now().Add(-keepItems).Unix())
}

func (s *Store) update(q string, args ...any) (bool, error) {
	res, err := s.db.Exec(q, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
