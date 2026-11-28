package store

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/hlas-cz/hlas/internal/rank"
)

// VoteResult is what the voter may learn after voting: their own vote and,
// only if the score is public, the score.
type VoteResult struct {
	My       int
	Public   bool
	Score    int
	Up, Down int
}

// Vote sets the voter's vote on a post. value is -1, 1, or 0 (remove).
// The (post, voter_key) primary key makes duplicate votes from one browser
// identity impossible; changing a vote replaces the previous one. mature says
// whether the identity is old enough to count towards revealing the score.
func (s *Store) Vote(postID int64, voterKey []byte, value int, mature bool) (VoteResult, error) {
	return s.vote(postID, voterKey, value, mature, false)
}

// ToggleVote is Vote, except that repeating the current vote removes it. The
// comparison happens inside the transaction, so a double click cannot race.
func (s *Store) ToggleVote(postID int64, voterKey []byte, value int, mature bool) (VoteResult, error) {
	return s.vote(postID, voterKey, value, mature, true)
}

func (s *Store) vote(postID int64, voterKey []byte, value int, mature, toggle bool) (VoteResult, error) {
	if value < -1 || value > 1 {
		return VoteResult{}, ErrState
	}
	thr, err := s.Threshold()
	if err != nil {
		return VoteResult{}, err
	}
	tx, err := s.w.Begin()
	if err != nil {
		return VoteResult{}, err
	}
	defer tx.Rollback()

	var created int64
	var status string
	var pub int
	if err := tx.QueryRow(`SELECT created_at, status, score_public FROM posts WHERE id = ?`, postID).Scan(&created, &status, &pub); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return VoteResult{}, ErrNotFound
		}
		return VoteResult{}, err
	}
	if status != "visible" {
		return VoteResult{}, ErrState
	}
	var prev, prevMature int
	err = tx.QueryRow(`SELECT value, mature FROM votes WHERE post_id = ? AND voter_key = ?`, postID, voterKey).Scan(&prev, &prevMature)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return VoteResult{}, err
	}
	if toggle && prev == value {
		value = 0
	}
	m := b2i(mature)
	if value == 0 {
		m = 0
	}
	if prev != value || prevMature != m {
		switch {
		case value == 0:
			_, err = tx.Exec(`DELETE FROM votes WHERE post_id = ? AND voter_key = ?`, postID, voterKey)
		case prev == 0:
			_, err = tx.Exec(`INSERT INTO votes (post_id, voter_key, value, mature, created_at) VALUES (?, ?, ?, ?, ?)`, postID, voterKey, value, m, s.now())
		default:
			_, err = tx.Exec(`UPDATE votes SET value = ?, mature = ?, created_at = ? WHERE post_id = ? AND voter_key = ?`, value, m, s.now(), postID, voterKey)
		}
		if err != nil {
			return VoteResult{}, err
		}
		dUp := b2i(value == 1) - b2i(prev == 1)
		dDown := b2i(value == -1) - b2i(prev == -1)
		if _, err := tx.Exec(`UPDATE posts SET up = up + ?, down = down + ?, score = score + ? - ?, mature_votes = mature_votes + ? WHERE id = ?`,
			dUp, dDown, dUp, dDown, m-prevMature, postID); err != nil {
			return VoteResult{}, err
		}
	}
	var up, down, score, matureVotes int
	if err := tx.QueryRow(`SELECT up, down, score, mature_votes FROM posts WHERE id = ?`, postID).Scan(&up, &down, &score, &matureVotes); err != nil {
		return VoteResult{}, err
	}
	// Visibility is monotonic: once public, always public.
	if pub == 0 && rank.Revealed(matureVotes, thr) {
		pub = 1
		if _, err := tx.Exec(`UPDATE posts SET score_public = 1, revealed_at = ? WHERE id = ?`, s.now(), postID); err != nil {
			return VoteResult{}, err
		}
	}
	eff := 0
	if pub == 1 {
		eff = score
	}
	if _, err := tx.Exec(`UPDATE posts SET hot = ? WHERE id = ?`, rank.Hot(created, eff), postID); err != nil {
		return VoteResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return VoteResult{}, err
	}
	r := VoteResult{My: value}
	if pub == 1 {
		r.Public, r.Score, r.Up, r.Down = true, score, up, down
	}
	return r, nil
}

// MyVotes returns the reader's own votes for a set of posts. keys maps post
// id to that reader's voter key for the post. One query for the whole page.
func (s *Store) MyVotes(keys map[int64][]byte) (map[int64]int, error) {
	out := make(map[int64]int, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	var b strings.Builder
	args := make([]any, 0, 2*len(keys))
	b.WriteString(`SELECT post_id, value FROM votes WHERE (post_id, voter_key) IN (VALUES `)
	i := 0
	for id, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`(?,?)`)
		args = append(args, id, k)
		i++
	}
	b.WriteByte(')')
	rows, err := s.r.Query(b.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var v int
		if err := rows.Scan(&id, &v); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

// Threshold returns today's reveal threshold, computing it at most once per
// UTC day (lazily, on first use that day).
func (s *Store) Threshold() (int, error) {
	day := s.Now().UTC().Format("2006-01-02")
	s.thrMu.Lock()
	defer s.thrMu.Unlock()
	if s.thrDay == day {
		return s.thrVal, nil
	}
	var v int
	err := s.w.QueryRow(`SELECT value FROM thresholds WHERE day = ?`, day).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		v, err = s.recomputeThreshold(day)
	}
	if err != nil {
		return 0, err
	}
	s.thrDay, s.thrVal = day, v
	return v, nil
}

// Activity measures mean valid votes per post. Posts younger than one day are
// excluded because they have not yet had time to collect votes; test data and
// removed posts are excluded so they cannot skew the threshold.
func (s *Store) Activity() (rank.Activity, error) {
	now := s.now()
	var a rank.Activity
	var first sql.NullInt64
	if err := s.w.QueryRow(`SELECT min(created_at) FROM posts WHERE is_test = 0`).Scan(&first); err != nil {
		return a, err
	}
	if !first.Valid {
		return a, nil
	}
	a.PlatformAgeDays = int((now - first.Int64) / 86400)
	mean := func(days int64) (float64, error) {
		var m sql.NullFloat64
		err := s.w.QueryRow(`SELECT avg(up + down) FROM posts WHERE is_test = 0 AND status = 'visible' AND created_at <= ? AND created_at > ?`,
			now-86400, now-86400-days*86400).Scan(&m)
		return m.Float64, err
	}
	var err error
	if a.Mean7, err = mean(7); err != nil {
		return a, err
	}
	a.Mean30, err = mean(30)
	return a, err
}

func (s *Store) recomputeThreshold(day string) (int, error) {
	a, err := s.Activity()
	if err != nil {
		return 0, err
	}
	prev := 0
	err = s.w.QueryRow(`SELECT value FROM thresholds ORDER BY day DESC LIMIT 1`).Scan(&prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	v := rank.NextThreshold(prev, a)
	tx, err := s.w.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// sqlite-specific: INSERT OR IGNORE (ON CONFLICT DO NOTHING in PostgreSQL)
	if _, err := tx.Exec(`INSERT OR IGNORE INTO thresholds (day, value, mean7, mean30, age_days, computed_at) VALUES (?, ?, ?, ?, ?, ?)`,
		day, v, a.Mean7, a.Mean30, a.PlatformAgeDays, s.now()); err != nil {
		return 0, err
	}
	// If the threshold dropped, posts that now meet it are revealed. The
	// same rule applies to every post.
	if err := revealAtThreshold(tx, v, s.now()); err != nil {
		return 0, err
	}
	return v, tx.Commit()
}

func revealAtThreshold(tx *sql.Tx, thr int, now int64) error {
	rows, err := tx.Query(`SELECT id, created_at, score FROM posts WHERE score_public = 0 AND status = 'visible' AND mature_votes >= ?`, thr)
	if err != nil {
		return err
	}
	type r struct {
		id, created int64
		score       int
	}
	var list []r
	for rows.Next() {
		var x r
		if err := rows.Scan(&x.id, &x.created, &x.score); err != nil {
			rows.Close()
			return err
		}
		list = append(list, x)
	}
	rows.Close()
	for _, x := range list {
		if _, err := tx.Exec(`UPDATE posts SET score_public = 1, revealed_at = ?, hot = ? WHERE id = ?`, now, rank.Hot(x.created, x.score), x.id); err != nil {
			return err
		}
	}
	return nil
}

type ThresholdDay struct {
	Day    string
	Value  int
	Mean7  float64
	Mean30 float64
	Age    int
}

// ThresholdHistory is public: it is shown on the algorithm page.
func (s *Store) ThresholdHistory(limit int) ([]ThresholdDay, error) {
	rows, err := s.r.Query(`SELECT day, value, mean7, mean30, age_days FROM thresholds ORDER BY day DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ThresholdDay
	for rows.Next() {
		var d ThresholdDay
		if err := rows.Scan(&d.Day, &d.Value, &d.Mean7, &d.Mean30, &d.Age); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
