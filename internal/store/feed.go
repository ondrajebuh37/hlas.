package store

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hlas-cz/hlas/internal/rank"
)

// Sort orders. Every one is content-neutral and identical for every reader.
const (
	SortNew      = "nove"
	SortRelevant = "relevantni"
	SortDay      = "den"
	SortWeek     = "tyden"
	SortMonth    = "mesic"
)

func ValidSort(v string) bool {
	switch v {
	case SortNew, SortRelevant, SortDay, SortWeek, SortMonth:
		return true
	}
	return false
}

func IsTopSort(v string) bool { return v == SortDay || v == SortWeek || v == SortMonth }

type ListQuery struct {
	Country string
	Tag     string // normalised tag key, "" = all
	Sort    string
	Cursor  string // keyset cursor for "nove" and "relevantni"
	Page    int    // 0-based page for "best of" lists
	PerPage int
}

// Feed is one page of a feed. Next is the opaque continuation: a cursor for
// keyset-paginated feeds, a page number for "best of" lists, "" at the end.
type Feed struct {
	Posts []*Post
	Next  string
}

// MaxPage bounds offset pagination of "best of" lists (the only offset-based feeds).
const MaxPage = 50

// FeedCacheTTL: feeds are identical for every reader, so a page is computed
// once and served from memory for this long. New posts, deletions and
// moderation invalidate the cache at once; votes do not (a score on a cached
// page may be up to this many seconds old, the reader's own vote is always
// fresh because it is read separately).
const FeedCacheTTL = 2 * time.Second

type feedEntry struct {
	at   time.Time
	gen  uint64
	feed Feed
}

type feedCache struct {
	mu  sync.Mutex
	m   map[string]feedEntry
	gen atomic.Uint64
}

const feedCacheMax = 20000

func (s *Store) invalidateFeeds() { s.feeds.gen.Add(1) }

// ListPosts returns one page of a feed: O(1) on a cache hit, otherwise one
// index seek plus PerPage rows.
func (s *Store) ListPosts(q ListQuery) (Feed, error) {
	if q.PerPage <= 0 || q.PerPage > 100 {
		q.PerPage = 30
	}
	if !ValidSort(q.Sort) {
		q.Sort = SortNew
	}
	if q.Page < 0 || q.Page > MaxPage {
		return Feed{}, nil
	}
	key := fmt.Sprintf("%s|%s|%s|%s|%d|%d", q.Country, q.Tag, q.Sort, q.Cursor, q.Page, q.PerPage)
	now := s.Now()
	gen := s.feeds.gen.Load()
	s.feeds.mu.Lock()
	e, ok := s.feeds.m[key]
	s.feeds.mu.Unlock()
	if ok && e.gen == gen && now.Sub(e.at) < FeedCacheTTL && !now.Before(e.at) {
		return e.feed, nil
	}
	f, err := s.listPosts(q, now)
	if err != nil {
		return Feed{}, err
	}
	s.feeds.mu.Lock()
	if len(s.feeds.m) >= feedCacheMax {
		s.feeds.m = make(map[string]feedEntry, feedCacheMax)
	}
	s.feeds.m[key] = feedEntry{at: now, gen: gen, feed: f}
	s.feeds.mu.Unlock()
	return f, nil
}

func (s *Store) listPosts(q ListQuery, now time.Time) (Feed, error) {
	var (
		from  = `posts p`
		where = []string{`p.country = ?`, `p.status = 'visible'`}
		args  = []any{q.Country}
		order string
	)
	if q.Tag != "" {
		from = `post_tags t JOIN posts p ON p.id = t.post_id`
		where = append(where, `t.country = ?`, `t.tag = ?`)
		args = append(args, q.Country, q.Tag)
	}
	switch {
	case IsTopSort(q.Sort):
		// Only public scores: ranking hidden posts would leak their score.
		since, _ := rank.Period(q.Sort, now)
		where = append(where, `p.score_public = 1`, `p.created_at > ?`)
		args = append(args, since)
		order = `p.score DESC, p.id DESC`
	case q.Sort == SortRelevant:
		if h, id, ok := parseCursor(q.Cursor, 'h'); ok {
			where = append(where, `(p.hot, p.id) < (?, ?)`)
			args = append(args, h, id)
		}
		order = `p.hot DESC, p.id DESC`
	default:
		if c, id, ok := parseCursor(q.Cursor, 'c'); ok {
			where = append(where, `(p.created_at, p.id) < (?, ?)`)
			args = append(args, int64(c), id)
		}
		order = `p.created_at DESC, p.id DESC`
	}
	query := `SELECT ` + prefixed("p.", postCols) + ` FROM ` + from + ` WHERE ` + strings.Join(where, " AND ") + ` ORDER BY ` + order + ` LIMIT ?`
	args = append(args, q.PerPage+1)
	if IsTopSort(q.Sort) {
		query += ` OFFSET ?`
		args = append(args, q.Page*q.PerPage)
	}
	posts, more, err := s.queryPosts(query, q.PerPage, args...)
	if err != nil || !more {
		return Feed{Posts: posts}, err
	}
	last := posts[len(posts)-1]
	f := Feed{Posts: posts}
	switch {
	case IsTopSort(q.Sort):
		f.Next = strconv.Itoa(q.Page + 1)
	case q.Sort == SortRelevant:
		f.Next = "h" + strconv.FormatFloat(last.hot, 'g', -1, 64) + "_" + strconv.FormatInt(last.ID, 10)
	default:
		f.Next = "c" + strconv.FormatInt(last.CreatedAt.Unix(), 10) + "_" + strconv.FormatInt(last.ID, 10)
	}
	return f, nil
}

// parseCursor reads "<kind><number>_<id>". Anything malformed means "first page".
func parseCursor(c string, kind byte) (float64, int64, bool) {
	if len(c) < 4 || len(c) > 64 || c[0] != kind {
		return 0, 0, false
	}
	a, b, ok := strings.Cut(c[1:], "_")
	if !ok {
		return 0, 0, false
	}
	v, err1 := strconv.ParseFloat(a, 64)
	id, err2 := strconv.ParseInt(b, 10, 64)
	if err1 != nil || err2 != nil || id <= 0 || v != v { // v != v rejects NaN
		return 0, 0, false
	}
	return v, id, true
}

func (s *Store) queryPosts(query string, perPage int, args ...any) ([]*Post, bool, error) {
	rows, err := s.r.Query(query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]*Post, 0, perPage+1)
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

// Search uses FTS5 (sqlite-specific). Results are ordered by recency, not
// by score, so search cannot be used to probe hidden scores.
func (s *Store) Search(country, query string, page, perPage int) ([]*Post, bool, error) {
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
	return s.queryPosts(`SELECT `+prefixed("p.", postCols)+` FROM posts_fts f JOIN posts p ON p.id = f.rowid
		WHERE posts_fts MATCH ? AND p.country = ? AND p.status = 'visible' ORDER BY p.created_at DESC LIMIT ? OFFSET ?`,
		perPage, b.String(), country, perPage+1, page*perPage)
}

// Trending: the most used hashtags in a country, by number of visible posts
// in the last TrendWindow. Pure popularity, no editorial input, no
// personalisation. Recomputed at most once per TrendTTL per country.
const (
	TrendWindow = 7 * 24 * time.Hour
	TrendTTL    = time.Minute
	TrendLimit  = 12
)

type TrendTag struct {
	Key, Label string
	Posts      int
}

type trendEntry struct {
	at   time.Time
	tags []TrendTag
}

func (s *Store) Trending(country string) ([]TrendTag, error) {
	now := s.Now()
	s.trendMu.Lock()
	defer s.trendMu.Unlock()
	if e, ok := s.trend[country]; ok && now.Sub(e.at) < TrendTTL && !now.Before(e.at) {
		return e.tags, nil
	}
	rows, err := s.r.Query(`SELECT t.tag, g.label, count(*) AS n
		FROM post_tags t JOIN posts p ON p.id = t.post_id JOIN tags g ON g.tag = t.tag
		WHERE t.country = ? AND t.created_at > ? AND p.status = 'visible'
		GROUP BY t.tag ORDER BY n DESC, t.tag LIMIT ?`, country, now.Add(-TrendWindow).Unix(), TrendLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrendTag
	for rows.Next() {
		var t TrendTag
		if err := rows.Scan(&t.Key, &t.Label, &t.Posts); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	s.trend[country] = trendEntry{at: now, tags: out}
	return out, rows.Err()
}

// TagLabel returns the display spelling of a tag key.
func (s *Store) TagLabel(key string) string {
	var l string
	if s.r.QueryRow(`SELECT label FROM tags WHERE tag = ?`, key).Scan(&l) != nil {
		return key
	}
	return l
}
