package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/hlas-cz/hlas/internal/rank"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newStore(t *testing.T) (*Store, *clock) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	c := &clock{time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)}
	s.Now = c.now
	return s, c
}

func key(s string) []byte { return []byte(s) }

func mkPost(t *testing.T, s *Store, body string) int64 {
	t.Helper()
	id, err := s.CreatePost(NewPost{Category: "diskuse", Body: body, AuthorKey: key("a"), Nonce: key("n")})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCreateAndDuplicate(t *testing.T) {
	s, c := newStore(t)
	id := mkPost(t, s, "Ahoj světe")
	p, err := s.GetPost(id)
	if err != nil || p.Body != "Ahoj světe" || p.ScorePublic {
		t.Fatalf("bad post %+v %v", p, err)
	}
	if _, err := s.CreatePost(NewPost{Category: "diskuse", Body: "  ahoj   SVĚTE ", AuthorKey: key("b"), Nonce: key("n")}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("expected duplicate, got %v", err)
	}
	c.t = c.t.Add(25 * time.Hour)
	if _, err := s.CreatePost(NewPost{Category: "diskuse", Body: "ahoj světe", AuthorKey: key("b"), Nonce: key("n")}); err != nil {
		t.Fatalf("after window should be allowed: %v", err)
	}
}

func TestVoteChangeRemoveDuplicate(t *testing.T) {
	s, _ := newStore(t)
	id := mkPost(t, s, "x")
	r, err := s.Vote(id, key("v1"), 1)
	if err != nil || r.My != 1 || r.Public {
		t.Fatalf("%+v %v", r, err)
	}
	// duplicate vote from same key changes nothing
	s.Vote(id, key("v1"), 1)
	p, _ := s.GetPost(id)
	if p.Up != 1 || p.Down != 0 {
		t.Fatalf("duplicate vote counted: %d/%d", p.Up, p.Down)
	}
	// change
	s.Vote(id, key("v1"), -1)
	p, _ = s.GetPost(id)
	if p.Up != 0 || p.Down != 1 || p.score != -1 {
		t.Fatalf("change failed: %d/%d %d", p.Up, p.Down, p.score)
	}
	// remove
	s.Vote(id, key("v1"), 0)
	p, _ = s.GetPost(id)
	if p.Up != 0 || p.Down != 0 || p.score != 0 {
		t.Fatalf("remove failed")
	}
	if _, err := s.Vote(id, key("v1"), 2); err == nil {
		t.Fatal("invalid value accepted")
	}
	if _, err := s.Vote(9999, key("v1"), 1); !errors.Is(err, ErrNotFound) {
		t.Fatal("vote on missing post")
	}
}

func TestScoreHiddenUntilThresholdAndNeverRehidden(t *testing.T) {
	s, _ := newStore(t)
	id := mkPost(t, s, "x")
	for i := 0; i < 4; i++ {
		r, _ := s.Vote(id, key(fmt.Sprint("v", i)), 1)
		if r.Public {
			t.Fatalf("revealed after %d votes", i+1)
		}
		p, _ := s.GetPost(id)
		if _, _, _, ok := p.PublicScore(); ok {
			t.Fatal("PublicScore leaked")
		}
		if p.ScorePublic {
			t.Fatal("public flag")
		}
	}
	// 5th vote counts total votes, even a downvote
	r, _ := s.Vote(id, key("v4"), -1)
	if !r.Public || r.Score != 3 {
		t.Fatalf("should reveal at 5 total votes: %+v", r)
	}
	// removing votes does not re-hide
	for i := 0; i < 5; i++ {
		s.Vote(id, key(fmt.Sprint("v", i)), 0)
	}
	p, _ := s.GetPost(id)
	if sc, _, _, ok := p.PublicScore(); !ok || sc != 0 {
		t.Fatal("score re-hidden")
	}
}

func TestHiddenScoreDoesNotAffectOrdering(t *testing.T) {
	s, c := newStore(t)
	a := mkPost(t, s, "a")
	c.t = c.t.Add(time.Minute)
	b := mkPost(t, s, "b")
	// a gets 4 upvotes (hidden), b gets 4 downvotes (hidden)
	for i := 0; i < 4; i++ {
		s.Vote(a, key(fmt.Sprint("x", i)), 1)
		s.Vote(b, key(fmt.Sprint("y", i)), -1)
	}
	list, _, _ := s.ListPosts(ListQuery{Sort: SortRelevant})
	if len(list) != 2 || list[0].ID != b {
		t.Fatal("hidden scores influenced relevant order; newer post b must be first")
	}
	// best-of excludes hidden scores entirely
	list, _, _ = s.ListPosts(ListQuery{Sort: SortDay})
	if len(list) != 0 {
		t.Fatal("hidden posts in top list")
	}
}

func TestSorting(t *testing.T) {
	s, c := newStore(t)
	var ids []int64
	for i := 0; i < 3; i++ {
		ids = append(ids, mkPost(t, s, fmt.Sprint("post ", i)))
		c.t = c.t.Add(time.Hour)
	}
	// post 0: +6, post 1: -6, post 2: 0 votes
	for i := 0; i < 6; i++ {
		s.Vote(ids[0], key(fmt.Sprint("a", i)), 1)
		s.Vote(ids[1], key(fmt.Sprint("b", i)), -1)
	}
	newest, _, _ := s.ListPosts(ListQuery{Sort: SortNew})
	if newest[0].ID != ids[2] || newest[2].ID != ids[0] {
		t.Fatal("new order wrong")
	}
	top, _, _ := s.ListPosts(ListQuery{Sort: SortDay})
	if len(top) != 2 || top[0].ID != ids[0] || top[1].ID != ids[1] {
		t.Fatal("top order wrong")
	}
	// negative score never removes: still in new feed and reachable
	if p, err := s.GetPost(ids[1]); err != nil || p.Status != "visible" {
		t.Fatal("negative post not reachable")
	}
	// week includes, after 2 days day excludes
	c.t = c.t.Add(48 * time.Hour)
	if top, _, _ := s.ListPosts(ListQuery{Sort: SortDay}); len(top) != 0 {
		t.Fatal("day window")
	}
	if top, _, _ := s.ListPosts(ListQuery{Sort: SortWeek}); len(top) != 2 {
		t.Fatal("week window")
	}
	// category filter
	if l, _, _ := s.ListPosts(ListQuery{Sort: SortNew, Category: "sport"}); len(l) != 0 {
		t.Fatal("category filter")
	}
	// pagination
	l, more, _ := s.ListPosts(ListQuery{Sort: SortNew, PerPage: 2})
	if len(l) != 2 || !more {
		t.Fatal("pagination")
	}
}

func TestSearchDiacriticsAndInjection(t *testing.T) {
	s, _ := newStore(t)
	mkPost(t, s, "Příliš žluťoučký kůň úpěl")
	for _, q := range []string{"zlutoucky", "žluťoučký", "kun", "zlut"} {
		l, _, err := s.Search(q, 0, 10)
		if err != nil || len(l) != 1 {
			t.Fatalf("search %q: %v %d", q, err, len(l))
		}
	}
	for _, q := range []string{`"`, `' OR 1=1 --`, `kun OR NOT x`, `body:*`, `NEAR(a b)`, `)(`} {
		if _, _, err := s.Search(q, 0, 10); err != nil {
			t.Fatalf("query %q errored: %v", q, err)
		}
	}
}

func TestAdaptiveThreshold(t *testing.T) {
	s, c := newStore(t)
	if v, _ := s.Threshold(); v != rank.ThresholdMin {
		t.Fatalf("initial threshold %d", v)
	}
	// Simulate 10 days with 1 post/day each receiving 100 votes.
	for d := 0; d < 10; d++ {
		id := mkPost(t, s, fmt.Sprint("day ", d))
		for i := 0; i < 100; i++ {
			s.Vote(id, key(fmt.Sprint(d, "-", i)), 1)
		}
		c.t = c.t.Add(24 * time.Hour)
	}
	v, err := s.Threshold()
	if err != nil {
		t.Fatal(err)
	}
	// Raw target is ceil(0.2*100) = 20, but the threshold may only move by
	// ceil(20%) per daily recomputation: day7 5->6, day8 6->8, day9 8->10, day10 10->12.
	if v != 12 {
		t.Fatalf("expected step-limited threshold 12, got %d", v)
	}
	// recomputed at most once per day
	same, _ := s.Threshold()
	if same != v {
		t.Fatal("recomputed within the day")
	}
	hist, _ := s.ThresholdHistory(100)
	if len(hist) < 2 {
		t.Fatalf("history %d", len(hist))
	}
}

func TestThresholdDropRevealsEqually(t *testing.T) {
	s, c := newStore(t)
	s.w.Exec(`INSERT INTO thresholds (day, value, mean7, mean30, age_days, computed_at) VALUES (?, 10, 0, 0, 0, 0)`, c.t.UTC().Format("2006-01-02"))
	id := mkPost(t, s, "x")
	for i := 0; i < 7; i++ {
		s.Vote(id, key(fmt.Sprint(i)), 1)
	}
	if p, _ := s.GetPost(id); p.ScorePublic {
		t.Fatal("revealed below threshold 10")
	}
	c.t = c.t.Add(24 * time.Hour) // next day: activity low, threshold steps down to 8
	v, _ := s.Threshold()
	if v != 8 {
		t.Fatalf("threshold %d", v)
	}
	c.t = c.t.Add(24 * time.Hour) // then 7 (step limit 2 → max(5,…))
	v, _ = s.Threshold()
	if p, _ := s.GetPost(id); !p.ScorePublic || v > 7 {
		t.Fatalf("post with 7 votes should be revealed at threshold %d", v)
	}
}

func TestCommentsAndDelete(t *testing.T) {
	s, _ := newStore(t)
	id := mkPost(t, s, "x")
	cid, err := s.AddComment(NewComment{PostID: id, Body: "k", AuthorKey: key("a"), Nonce: key("n")})
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := s.ListComments(id)
	if len(cs) != 1 || cs[0].ID != cid {
		t.Fatal("comment list")
	}
	if p, _ := s.GetPost(id); p.CommentCount != 1 {
		t.Fatal("count")
	}
	if err := s.DeleteOwnPost(id); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetPost(id)
	if p.Status != "deleted" || p.Body != "" {
		t.Fatal("not erased")
	}
	if _, err := s.AddComment(NewComment{PostID: id, Body: "k2", AuthorKey: key("a"), Nonce: key("n")}); !errors.Is(err, ErrState) {
		t.Fatal("comment on deleted post")
	}
	if _, err := s.Vote(id, key("z"), 1); !errors.Is(err, ErrState) {
		t.Fatal("vote on deleted post")
	}
}

func TestTestDataGuard(t *testing.T) {
	s, _ := newStore(t)
	s.CreatePost(NewPost{Category: "diskuse", Body: "TEST", AuthorKey: key("a"), Nonce: key("n"), IsTest: true})
	if n, _ := s.TestDataCount(); n != 1 {
		t.Fatal("test count")
	}
	s.PurgeTestData()
	if n, _ := s.TestDataCount(); n != 0 {
		t.Fatal("purge")
	}
}

func TestBackup(t *testing.T) {
	s, _ := newStore(t)
	mkPost(t, s, "zaloha")
	path := filepath.Join(t.TempDir(), "b.db")
	if err := s.Backup(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if l, _, _ := b.ListPosts(ListQuery{}); len(l) != 1 {
		t.Fatal("backup content")
	}
}
