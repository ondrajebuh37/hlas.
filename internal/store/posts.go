package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hlas-cz/hlas/internal/rank"
)

// Topics supported on the platform. The list is content-neutral; it only
// helps readers filter.
var Topics = []struct{ ID, Label string }{
	{"politika", "Politika"},
	{"ekonomika", "Ekonomika"},
	{"sport", "Sport"},
	{"technologie", "Technologie"},
	{"veda", "Věda"},
	{"kultura", "Kultura"},
	{"region", "Regiony"},
	{"spolecnost", "Společnost"},
	{"humor", "Humor"},
	{"diskuse", "Obecná diskuse"},
}

func TopicLabel(id string) string {
	for _, t := range Topics {
		if t.ID == id {
			return t.Label
		}
	}
	return ""
}

type Post struct {
	ID            int64
	CreatedAt     time.Time
	Category      string
	Nickname      string
	Tripcode      string
	Body          string
	URL           string
	AuthorKey     []byte
	Nonce         []byte
	Up, Down      int
	score         int // unexported on purpose: read through PublicScore only
	ScorePublic   bool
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
	Category  string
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
	now := s.now()
	h := ContentHash(p.Body, p.URL)
	var n int
	if err := s.w.QueryRow(`SELECT count(*) FROM posts WHERE content_hash = ? AND created_at > ?`, h, now-DuplicateWindow).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, ErrDuplicate
	}
	res, err := s.w.Exec(`INSERT INTO posts (created_at, category, nickname, tripcode, body, url, author_key, nonce, content_hash, hot, is_test)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		now, p.Category, p.Nickname, p.Tripcode, p.Body, p.URL, p.AuthorKey, p.Nonce, h, rank.Hot(now, 0), b2i(p.IsTest))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

const postCols = `id, created_at, category, nickname, tripcode, body, url, author_key, nonce, up, down, score, score_public, comment_count, status, removal_rule, removal_reason, is_test`

func scanPost(sc interface{ Scan(...any) error }) (*Post, error) {
	var p Post
	var created int64
	var pub, test int
	err := sc.Scan(&p.ID, &created, &p.Category, &p.Nickname, &p.Tripcode, &p.Body, &p.URL, &p.AuthorKey, &p.Nonce,
		&p.Up, &p.Down, &p.score, &pub, &p.CommentCount, &p.Status, &p.RemovalRule, &p.RemovalReason, &test)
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

// Sort orders. Every one is content-neutral and identical for every reader.
const (
	SortNew      = "nove"
	SortRelevant = "relevantni"
	SortDay      = "den"
	SortWeek     = "tyden"
	SortMonth    = "mesic"
)

var Sorts = []struct{ ID, Label string }{
	{SortNew, "Nejnovější"},
	{SortRelevant, "Relevantní"},
	{SortDay, "Nejlepší dnes"},
	{SortWeek, "Týden"},
	{SortMonth, "Měsíc"},
}

func ValidSort(v string) bool {
	for _, s := range Sorts {
		if s.ID == v {
			return true
		}
	}
	return false
}

type ListQuery struct {
	Sort     string
	Category string // "" = all
	Page     int    // 0-based
	PerPage  int
}

const MaxPage = 200

// ListPosts returns visible posts for a feed. "Best of" feeds only include
// posts whose score is already public: ranking hidden posts by score would
// leak the hidden score through their position.
func (s *Store) ListPosts(q ListQuery) ([]*Post, bool, error) {
	if q.PerPage <= 0 || q.PerPage > 100 {
		q.PerPage = 30
	}
	if q.Page < 0 || q.Page > MaxPage {
		return nil, false, nil
	}
	top := q.Sort == SortDay || q.Sort == SortWeek || q.Sort == SortMonth
	if top {
		return s.listTop(q)
	}
	where := `status = 'visible'`
	args := []any{}
	if q.Category != "" {
		where += ` AND category = ?`
		args = append(args, q.Category)
	}
	order := `created_at DESC, id DESC`
	if q.Sort == SortRelevant {
		order = `hot DESC, id DESC`
	}
	args = append(args, q.PerPage+1, q.Page*q.PerPage)
	return s.queryPosts(`SELECT `+postCols+` FROM posts WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, q.PerPage, args...)
}

func (s *Store) queryPosts(query string, perPage int, args ...any) ([]*Post, bool, error) {
	rows, err := s.r.Query(query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []*Post
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, p)
	}
	more := len(out) > perPage
	if more {
		out = out[:perPage]
	}
	return out, more, rows.Err()
}

func (s *Store) listTop(q ListQuery) ([]*Post, bool, error) {
	key := fmt.Sprintf("%s|%s|%d|%d", q.Sort, q.Category, q.Page, q.PerPage)
	now := s.Now()
	s.topMu.Lock()
	e, ok := s.topCache[key]
	s.topMu.Unlock()
	if !ok || now.Sub(e.at) > TopCacheTTL || now.Before(e.at) {
		since, _ := rank.Period(q.Sort, now)
		where := `status = 'visible' AND score_public = 1 AND created_at > ?`
		args := []any{since}
		if q.Category != "" {
			where += ` AND category = ?`
			args = append(args, q.Category)
		}
		args = append(args, q.PerPage+1, q.Page*q.PerPage)
		rows, err := s.r.Query(`SELECT id FROM posts WHERE `+where+` ORDER BY score DESC, id DESC LIMIT ? OFFSET ?`, args...)
		if err != nil {
			return nil, false, err
		}
		e = topEntry{at: now}
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			e.ids = append(e.ids, id)
		}
		rows.Close()
		if e.more = len(e.ids) > q.PerPage; e.more {
			e.ids = e.ids[:q.PerPage]
		}
		s.topMu.Lock()
		if len(s.topCache) > 5000 {
			s.topCache = map[string]topEntry{}
		}
		s.topCache[key] = e
		s.topMu.Unlock()
	}
	// Fetch current rows so status changes (removal, deletion) apply at once.
	var out []*Post
	for _, id := range e.ids {
		p, err := s.GetPost(id)
		if err == nil && p.Status == "visible" {
			out = append(out, p)
		}
	}
	return out, e.more, nil
}

// Search uses FTS5 (sqlite-specific). Results are ordered by recency, not
// by score, so search cannot be used to probe hidden scores.
func (s *Store) Search(query string, page, perPage int) ([]*Post, bool, error) {
	terms := strings.Fields(query)
	if len(terms) == 0 || page < 0 || page > MaxPage {
		return nil, false, nil
	}
	if len(terms) > 8 {
		terms = terms[:8]
	}
	// Each term is quoted as an FTS5 string, so no FTS syntax from the user
	// is ever interpreted. Prefix match on each term.
	var b strings.Builder
	for i, t := range terms {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte('"')
		b.WriteString(strings.ReplaceAll(t, `"`, `""`))
		b.WriteString(`"*`)
	}
	rows, err := s.r.Query(`SELECT `+prefixed("p.", postCols)+` FROM posts_fts f JOIN posts p ON p.id = f.rowid
		WHERE posts_fts MATCH ? AND p.status = 'visible' ORDER BY p.created_at DESC LIMIT ? OFFSET ?`,
		b.String(), perPage+1, page*perPage)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []*Post
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, p)
	}
	more := len(out) > perPage
	if more {
		out = out[:perPage]
	}
	return out, more, rows.Err()
}

func prefixed(prefix, cols string) string {
	parts := strings.Split(cols, ",")
	for i, p := range parts {
		parts[i] = prefix + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

// DeleteOwnPost erases the content (right to erasure). The row stays so that
// links and comments do not break; votes are removed.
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
	return tx.Commit()
}

type Comment struct {
	ID            int64
	PostID        int64
	CreatedAt     time.Time
	Nickname      string
	Tripcode      string
	Body          string
	AuthorKey     []byte
	Nonce         []byte
	Status        string
	RemovalRule   string
	RemovalReason string
	IsTest        bool
}

type NewComment struct {
	PostID    int64
	Nickname  string
	Tripcode  string
	Body      string
	AuthorKey []byte
	Nonce     []byte
	IsTest    bool
}

func (s *Store) AddComment(c NewComment) (int64, error) {
	tx, err := s.w.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var status string
	if err := tx.QueryRow(`SELECT status FROM posts WHERE id = ?`, c.PostID).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	if status != "visible" {
		return 0, ErrState
	}
	res, err := tx.Exec(`INSERT INTO comments (post_id, created_at, nickname, tripcode, body, author_key, nonce, is_test) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		c.PostID, s.now(), c.Nickname, c.Tripcode, c.Body, c.AuthorKey, c.Nonce, b2i(c.IsTest))
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.Exec(`UPDATE posts SET comment_count = comment_count + 1 WHERE id = ?`, c.PostID); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

const commentCols = `id, post_id, created_at, nickname, tripcode, body, author_key, nonce, status, removal_rule, removal_reason, is_test`

func scanComment(sc interface{ Scan(...any) error }) (*Comment, error) {
	var c Comment
	var created int64
	var test int
	if err := sc.Scan(&c.ID, &c.PostID, &created, &c.Nickname, &c.Tripcode, &c.Body, &c.AuthorKey, &c.Nonce, &c.Status, &c.RemovalRule, &c.RemovalReason, &test); err != nil {
		return nil, err
	}
	c.CreatedAt = time.Unix(created, 0)
	c.IsTest = test == 1
	return &c, nil
}

// MaxComments shown on one post page; older discussion beyond this is paged.
const MaxComments = 500

func (s *Store) ListComments(postID int64) ([]*Comment, error) {
	rows, err := s.r.Query(`SELECT `+commentCols+` FROM comments WHERE post_id = ? ORDER BY created_at, id LIMIT ?`, postID, MaxComments)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Comment
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetComment(id int64) (*Comment, error) {
	c, err := scanComment(s.r.QueryRow(`SELECT `+commentCols+` FROM comments WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

func (s *Store) DeleteOwnComment(id int64) error {
	res, err := s.w.Exec(`UPDATE comments SET status='deleted', body='', nickname='', tripcode='' WHERE id = ? AND status='visible'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrState
	}
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
