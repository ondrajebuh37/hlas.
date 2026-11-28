package store

import (
	"database/sql"
	"errors"
	"time"
)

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

// MaxComments: a post page shows the newest MaxComments comments, oldest
// first. Older ones are not shown (the page says how many were left out);
// the newest must always be visible so a fresh comment's #anchor works.
const MaxComments = 500

func (s *Store) ListComments(postID int64) ([]*Comment, error) {
	rows, err := s.r.Query(`SELECT * FROM (SELECT `+commentCols+` FROM comments WHERE post_id = ? ORDER BY created_at DESC, id DESC LIMIT ?) ORDER BY created_at, id`, postID, MaxComments)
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
	tx, err := s.w.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE comments SET status='deleted', body='', nickname='', tripcode='' WHERE id = ? AND status='visible'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrState
	}
	if _, err := tx.Exec(`UPDATE posts SET comment_count = comment_count - 1 WHERE id = (SELECT post_id FROM comments WHERE id = ?)`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.Checkpoint()
	return nil
}
