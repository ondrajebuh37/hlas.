// Package store is the only place that talks SQL. Queries use placeholders
// exclusively; no SQL is ever built from user input.
//
// SQLite runs in WAL mode with one writer connection and a pool of readers.
// That handles far more traffic than a single small server can serve over
// HTTP, and keeps operations trivial (one file, online backup with VACUUM INTO).
// The SQL is kept close to standard so that a later move to PostgreSQL is a
// matter of swapping the driver and the few SQLite-specific statements
// (FTS5, VACUUM INTO, INSERT OR IGNORE), all marked "sqlite-specific".
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

var (
	ErrNotFound  = errors.New("nenalezeno")
	ErrDuplicate = errors.New("duplicitní obsah")
	ErrForbidden = errors.New("nepovoleno")
	ErrState     = errors.New("neplatný stav")
)

type Store struct {
	w   *sql.DB // single writer: SQLite serialises writes anyway
	r   *sql.DB // readers
	Now func() time.Time

	thrMu  sync.Mutex
	thrDay string
	thrVal int

	// "Best of" lists sort every post in a time window, so their id lists
	// are cached briefly. They are the same for every reader.
	topMu    sync.Mutex
	topCache map[string]topEntry
}

type topEntry struct {
	at   time.Time
	ids  []int64
	more bool
}

// TopCacheTTL: how stale a "best of" list may be.
const TopCacheTTL = 30 * time.Second

func dsn(path string, readonly bool) string {
	v := url.Values{}
	for _, p := range []string{"journal_mode(WAL)", "busy_timeout(5000)", "foreign_keys(1)", "synchronous(NORMAL)"} {
		v.Add("_pragma", p)
	}
	if readonly {
		v.Add("_pragma", "query_only(1)")
	}
	return "file:" + path + "?" + v.Encode()
}

// Open opens (and creates) the database and applies pending migrations.
func Open(path string) (*Store, error) {
	w, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	s := &Store{w: w, Now: time.Now, topCache: map[string]topEntry{}}
	if err := s.migrate(); err != nil {
		w.Close()
		return nil, fmt.Errorf("migrace: %w", err)
	}
	r, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(runtime.NumCPU() * 4)
	s.r = r
	return s, nil
}

func (s *Store) Close() error {
	s.r.Close()
	return s.w.Close()
}

func (s *Store) migrate() error {
	if _, err := s.w.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return err
	}
	names, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		base := strings.TrimPrefix(name, "migrations/")
		v, err := strconv.Atoi(strings.SplitN(base, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("neplatný název migrace %s", name)
		}
		var n int
		if err := s.w.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version = ?`, v).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		body, err := migrationFS.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := s.w.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("%s: %w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, v, time.Now().Unix()); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Backup writes a consistent copy of the live database to path.
// sqlite-specific: VACUUM INTO is safe while the server is running.
func (s *Store) Backup(ctx context.Context, path string) error {
	_, err := s.w.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

// Ping checks the database for the health endpoint.
func (s *Store) Ping(ctx context.Context) error { return s.r.PingContext(ctx) }

func (s *Store) now() int64 { return s.Now().Unix() }

// TestDataCount returns the number of rows marked as test data. Production
// refuses to start while any exist.
func (s *Store) TestDataCount() (int, error) {
	var n int
	err := s.r.QueryRow(`SELECT (SELECT count(*) FROM posts WHERE is_test=1) + (SELECT count(*) FROM comments WHERE is_test=1)`).Scan(&n)
	return n, err
}

// PurgeTestData removes all test rows.
func (s *Store) PurgeTestData() (int64, error) {
	tx, err := s.w.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM comments WHERE is_test=1`); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM cases WHERE target_type='post' AND target_id IN (SELECT id FROM posts WHERE is_test=1)`); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`DELETE FROM posts WHERE is_test=1`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, tx.Commit()
}

// Retention periods. Documented in PRIVACY.md.
const (
	RetentionContact       = 180 * 24 * 3600 // optional notifier contact on reports
	RetentionRemovedBody   = 180 * 24 * 3600 // body of moderated content, kept for appeals and legal requests
	RetentionAdminSessions = 12 * 3600
)

// Purge enforces the retention periods. Run periodically.
func (s *Store) Purge() error {
	now := s.now()
	stmts := []struct {
		q    string
		args []any
	}{
		{`UPDATE reports SET contact='' WHERE contact != '' AND created_at < ?`, []any{now - RetentionContact}},
		{`UPDATE posts SET body='', url='' WHERE status='removed' AND body != '' AND id IN (
			SELECT target_id FROM cases WHERE target_type='post' AND status IN ('decided','closed') AND COALESCE(appeal_decided_at, decided_at) < ?)`, []any{now - RetentionRemovedBody}},
		{`UPDATE comments SET body='' WHERE status='removed' AND body != '' AND id IN (
			SELECT target_id FROM cases WHERE target_type='comment' AND status IN ('decided','closed') AND COALESCE(appeal_decided_at, decided_at) < ?)`, []any{now - RetentionRemovedBody}},
		{`DELETE FROM admin_sessions WHERE created_at < ?`, []any{now - RetentionAdminSessions}},
	}
	for _, st := range stmts {
		if _, err := s.w.Exec(st.q, st.args...); err != nil {
			return err
		}
	}
	return nil
}
