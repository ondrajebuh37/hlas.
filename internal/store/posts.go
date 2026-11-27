package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/hlas-cz/hlas/internal/rank"
)

type Post struct {
	ID            int64
	CreatedAt     time.Time
	Country       string
	Nickname      string
	Tripcode      string
	Body          string
	URL           string
	AuthorKey     []byte
	Nonce         []byte
	Up, Down      int
	score         int // unexported on purpose: read through PublicScore only
	ScorePublic   bool
	hot           float64
	CommentCount  int
	Status        string
	RemovalRule   string
	RemovalReason string
	IsTest        bool
}

// PublicScore is the only way to read a post's score outside this package.
// It returns ok=false while the score is hidden, so templates and JSON cannot
// accidentally leak it.
func (p *Post) PublicScore() (score, up, down int, ok bool) {
	if !p.ScorePublic {
		return 0, 0, 0, false
	}
	return p.score, p.Up, p.Down, true
}

type NewPost struct {
	Country   string
	Nickname  string
	Tripcode  string
	Body      string
	URL       string
	AuthorKey []byte
	Nonce     []byte
	IsTest    bool
}

// ContentHash normalises whitespace and case so trivial variations of the
// same spam are caught.
func ContentHash(body, url string) []byte {
	n := strings.Join(strings.Fields(strings.ToLower(body+" "+url)), " ")
	h := sha256.Sum256([]byte(n))
	return h[:16]
}

// DuplicateWindow: identical content posted again within this window is refused.
const DuplicateWindow = 24 * 3600

func (s *Store) CreatePost(p NewPost) (int64, error) {
	if p.Country == "" {
		return 0, ErrState
	}
	now := s.now()
	h := ContentHash(p.Body, p.URL)
	tx, err := s.w.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var dup int
	if err := tx.QueryRow(`SELECT count(*) FROM posts WHERE content_hash = ? AND created_at > ?`, h, now-DuplicateWindow).Scan(&dup); err != nil {
		return 0, err
	}
	if dup > 0 {
		return 0, ErrDuplicate
	}
	res, err := tx.Exec(`INSERT INTO posts (created_at, country, nickname, tripcode, body, url, author_key, nonce, content_hash, hot, is_test)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		now, p.Country, p.Nickname, p.Tripcode, p.Body, p.URL, p.AuthorKey, p.Nonce, h, rank.Hot(now, 0), b2i(p.IsTest))
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	for _, t := range ExtractTags(p.Body) {
		// sqlite-specific: INSERT OR IGNORE keeps the first spelling as label.
		if _, err := tx.Exec(`INSERT OR IGNORE INTO tags (tag, label) VALUES (?, ?)`, t.Key, t.Label); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO post_tags (tag, post_id, country, created_at) VALUES (?, ?, ?, ?)`, t.Key, id, p.Country, now); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.invalidateFeeds()
	return id, nil
}

const postCols = `id, created_at, country, nickname, tripcode, body, url, author_key, nonce, up, down, score, score_public, hot, comment_count, status, removal_rule, removal_reason, is_test`

func scanPost(sc interface{ Scan(...any) error }) (*Post, error) {
	var p Post
	var created int64
	var pub, test int
	err := sc.Scan(&p.ID, &created, &p.Country, &p.Nickname, &p.Tripcode, &p.Body, &p.URL, &p.AuthorKey, &p.Nonce,
		&p.Up, &p.Down, &p.score, &pub, &p.hot, &p.CommentCount, &p.Status, &p.RemovalRule, &p.RemovalReason, &test)
	if err != nil {
		return nil, err
	}
	p.CreatedAt = time.Unix(created, 0)
	p.ScorePublic = pub == 1
	p.IsTest = test == 1
	return &p, nil
}

func (s *Store) GetPost(id int64) (*Post, error) {
	p, err := scanPost(s.r.QueryRow(`SELECT `+postCols+` FROM posts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// DeleteOwnPost erases the content (right to erasure). The row stays so that
// links and comments do not break; votes and tags are removed.
func (s *Store) DeleteOwnPost(id int64) error {
	tx, err := s.w.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE posts SET status='deleted', body='', url='', nickname='', tripcode='', hot=-1e9 WHERE id = ? AND status = 'visible'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrState
	}
	if _, err := tx.Exec(`DELETE FROM votes WHERE post_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM post_tags WHERE post_id = ?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateFeeds()
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
