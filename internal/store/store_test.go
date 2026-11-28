package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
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
	id, err := s.CreatePost(NewPost{Country: "CZ", Body: body, AuthorKey: key("a"), Nonce: key("n")})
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
	if _, err := s.CreatePost(NewPost{Country: "CZ", Body: "  ahoj   SVĚTE ", AuthorKey: key("b"), Nonce: key("n")}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("expected duplicate, got %v", err)
	}
	c.t = c.t.Add(25 * time.Hour)
	if _, err := s.CreatePost(NewPost{Country: "CZ", Body: "ahoj světe", AuthorKey: key("b"), Nonce: key("n")}); err != nil {
		t.Fatalf("after window should be allowed: %v", err)
	}
}

func TestVoteChangeRemoveDuplicate(t *testing.T) {
	s, _ := newStore(t)
	id := mkPost(t, s, "x")
	r, err := s.Vote(id, key("v1"), 1, true)
	if err != nil || r.My != 1 || r.Public {
		t.Fatalf("%+v %v", r, err)
	}
	// duplicate vote from same key changes nothing
	s.Vote(id, key("v1"), 1, true)
	p, _ := s.GetPost(id)
	if p.up != 1 || p.down != 0 {
		t.Fatalf("duplicate vote counted: %d/%d", p.up, p.down)
	}
	// change
	s.Vote(id, key("v1"), -1, true)
	p, _ = s.GetPost(id)
	if p.up != 0 || p.down != 1 || p.score != -1 {
		t.Fatalf("change failed: %d/%d %d", p.up, p.down, p.score)
	}
	// remove
	s.Vote(id, key("v1"), 0, true)
	p, _ = s.GetPost(id)
	if p.up != 0 || p.down != 0 || p.score != 0 {
		t.Fatalf("remove failed")
	}
	if _, err := s.Vote(id, key("v1"), 2, true); err == nil {
		t.Fatal("invalid value accepted")
	}
	if _, err := s.Vote(9999, key("v1"), 1, true); !errors.Is(err, ErrNotFound) {
		t.Fatal("vote on missing post")
	}
}

func TestScoreHiddenUntilThresholdAndNeverRehidden(t *testing.T) {
	s, _ := newStore(t)
	id := mkPost(t, s, "x")
	for i := 0; i < 4; i++ {
		r, _ := s.Vote(id, key(fmt.Sprint("v", i)), 1, true)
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
	r, _ := s.Vote(id, key("v4"), -1, true)
	if !r.Public || r.Score != 3 {
		t.Fatalf("should reveal at 5 total votes: %+v", r)
	}
	// removing votes does not re-hide
	for i := 0; i < 5; i++ {
		s.Vote(id, key(fmt.Sprint("v", i)), 0, true)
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
		s.Vote(a, key(fmt.Sprint("x", i)), 1, true)
		s.Vote(b, key(fmt.Sprint("y", i)), -1, true)
	}
	f, _ := s.ListPosts(ListQuery{Country: "CZ", Sort: SortRelevant})
	list := f.Posts
	if len(list) != 2 || list[0].ID != b {
		t.Fatal("hidden scores influenced relevant order; newer post b must be first")
	}
	// best-of excludes hidden scores entirely
	f, _ = s.ListPosts(ListQuery{Country: "CZ", Sort: SortDay})
	if len(f.Posts) != 0 {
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
		s.Vote(ids[0], key(fmt.Sprint("a", i)), 1, true)
		s.Vote(ids[1], key(fmt.Sprint("b", i)), -1, true)
	}
	list := func(q ListQuery) Feed {
		q.Country = "CZ"
		f, err := s.ListPosts(q)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	newest := list(ListQuery{Sort: SortNew}).Posts
	if newest[0].ID != ids[2] || newest[2].ID != ids[0] {
		t.Fatal("new order wrong")
	}
	top := list(ListQuery{Sort: SortDay}).Posts
	if len(top) != 2 || top[0].ID != ids[0] || top[1].ID != ids[1] {
		t.Fatal("top order wrong")
	}
	// negative score never removes: still in new feed and reachable
	if p, err := s.GetPost(ids[1]); err != nil || p.Status != "visible" {
		t.Fatal("negative post not reachable")
	}
	// week includes, after 2 days day excludes
	c.t = c.t.Add(48 * time.Hour)
	if len(list(ListQuery{Sort: SortDay}).Posts) != 0 {
		t.Fatal("day window")
	}
	if len(list(ListQuery{Sort: SortWeek}).Posts) != 2 {
		t.Fatal("week window")
	}
	// other country sees nothing
	if f, _ := s.ListPosts(ListQuery{Country: "SK"}); len(f.Posts) != 0 {
		t.Fatal("country partition")
	}
}

func TestKeysetPagination(t *testing.T) {
	s, c := newStore(t)
	for i := 0; i < 7; i++ {
		mkPost(t, s, fmt.Sprint("p", i))
		if i%2 == 0 {
			c.t = c.t.Add(time.Second) // some posts share a timestamp: id breaks ties
		}
	}
	for _, sort := range []string{SortNew, SortRelevant} {
		var seen []int64
		cur := ""
		for pages := 0; pages < 10; pages++ {
			f, err := s.ListPosts(ListQuery{Country: "CZ", Sort: sort, Cursor: cur, PerPage: 3})
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range f.Posts {
				seen = append(seen, p.ID)
			}
			if f.Next == "" {
				break
			}
			cur = f.Next
		}
		if len(seen) != 7 {
			t.Fatalf("%s: paged %d posts: %v", sort, len(seen), seen)
		}
		for i := 1; i < len(seen); i++ {
			if seen[i] >= seen[i-1] {
				t.Fatalf("%s: order/duplicates %v", sort, seen)
			}
		}
	}
	// hostile cursors fall back to the first page
	for _, cur := range []string{"x", "c1_", "cNaN_1", "h1e309_2", "c1_-5", "c' OR 1=1_1"} {
		if _, err := s.ListPosts(ListQuery{Country: "CZ", Cursor: cur}); err != nil {
			t.Fatalf("cursor %q: %v", cur, err)
		}
	}
}

func TestFeedCache(t *testing.T) {
	s, c := newStore(t)
	mkPost(t, s, "a")
	f1, _ := s.ListPosts(ListQuery{Country: "CZ"})
	mkPost(t, s, "b") // new post invalidates at once
	f2, _ := s.ListPosts(ListQuery{Country: "CZ"})
	if len(f1.Posts) != 1 || len(f2.Posts) != 2 {
		t.Fatal("cache not invalidated by new post")
	}
	// a direct DB change (not through the store) stays invisible within the TTL...
	s.w.Exec(`UPDATE posts SET comment_count = 99`)
	f3, _ := s.ListPosts(ListQuery{Country: "CZ"})
	if f3.Posts[0].CommentCount == 99 {
		t.Fatal("cache not used")
	}
	// ...and appears after it
	c.t = c.t.Add(FeedCacheTTL + time.Millisecond)
	f4, _ := s.ListPosts(ListQuery{Country: "CZ"})
	if f4.Posts[0].CommentCount != 99 {
		t.Fatal("cache not expired")
	}
}

func TestTagsAndTrending(t *testing.T) {
	s, c := newStore(t)
	mkPost(t, s, "Volby: #ANO #ODS a #SPD")
	mkPost(t, s, "Znovu #ano, #Áno a e-mail a#b není tag, #x je krátký")
	mkPost(t, s, "#ODS a #Škoda")
	got := ExtractTags("#ANO#ODS ##x #a_b #123 slovo#ne #" + strings.Repeat("y", 31))
	want := []string{"ano", "a_b", "123"}
	if len(got) != len(want) {
		t.Fatalf("extract %v", got)
	}
	for i, g := range got {
		if g.Key != want[i] {
			t.Fatalf("extract %v", got)
		}
	}
	if NormalizeTag("#Škoda") != "skoda" || NormalizeTag("a b") != "" {
		t.Fatal("normalize")
	}
	tr, err := s.Trending("CZ")
	if err != nil || len(tr) != 2 { // #SPD and #Škoda have one author: below TrendMinAuthors
		t.Fatalf("trending %v %v", tr, err)
	}
	if tr[0].Key != "ano" || tr[0].Posts != 2 || tr[1].Key != "ods" || tr[0].Label != "ANO" {
		t.Fatalf("trending order %v", tr)
	}
	f, _ := s.ListPosts(ListQuery{Country: "CZ", Tag: "ods"})
	if len(f.Posts) != 2 {
		t.Fatal("tag feed")
	}
	// one author posting a tag many times counts once (review M3)
	for i := 0; i < 10; i++ {
		s.CreatePost(NewPost{Country: "CZ", Body: fmt.Sprint("#spam ", i), AuthorKey: key("a"), Nonce: key("n"),
			TrendKeys: map[string][]byte{"spam": key("same-author-today")}})
	}
	c.t = c.t.Add(TrendTTL)
	for _, x := range func() []TrendTag { tr, _ := s.Trending("CZ"); return tr }() {
		if x.Key == "spam" {
			t.Fatal("single author made a tag trend")
		}
	}
	// trending is cached, then ages out of the window
	c.t = c.t.Add(TrendWindow + TrendTTL + time.Minute)
	if tr, _ := s.Trending("CZ"); len(tr) != 0 {
		t.Fatal("old tags still trending")
	}
	if tr, _ := s.Trending("SK"); len(tr) != 0 {
		t.Fatal("country partition")
	}
}

func TestSearchDiacriticsAndInjection(t *testing.T) {
	s, _ := newStore(t)
	mkPost(t, s, "Příliš žluťoučký kůň úpěl")
	for _, q := range []string{"zlutoucky", "žluťoučký", "kun", "zlut"} {
		l, _, err := s.Search("CZ", q, 0, 10)
		if err != nil || len(l) != 1 {
			t.Fatalf("search %q: %v %d", q, err, len(l))
		}
	}
	for _, q := range []string{`"`, `' OR 1=1 --`, `kun OR NOT x`, `body:*`, `NEAR(a b)`, `)(`} {
		if _, _, err := s.Search("CZ", q, 0, 10); err != nil {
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
			s.Vote(id, key(fmt.Sprint(d, "-", i)), 1, true)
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
		s.Vote(id, key(fmt.Sprint(i)), 1, true)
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
	if _, err := s.Vote(id, key("z"), 1, true); !errors.Is(err, ErrState) {
		t.Fatal("vote on deleted post")
	}
}

func TestTestDataGuard(t *testing.T) {
	s, _ := newStore(t)
	s.CreatePost(NewPost{Country: "CZ", Body: "TEST", AuthorKey: key("a"), Nonce: key("n"), IsTest: true})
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
	if f, _ := b.ListPosts(ListQuery{Country: "CZ"}); len(f.Posts) != 1 {
		t.Fatal("backup content")
	}
}

// Regression (review M1): votes from fresh identities count in the score but
// cannot force the hidden score public.
func TestFreshIdentitiesCannotForceReveal(t *testing.T) {
	s, _ := newStore(t)
	id := mkPost(t, s, "x")
	s.Vote(id, key("organic1"), -1, true)
	s.Vote(id, key("organic2"), -1, true)
	for i := 0; i < 10; i++ {
		if r, _ := s.Vote(id, key(fmt.Sprint("fresh", i)), 1, false); r.Public {
			t.Fatal("fresh identities revealed the score")
		}
	}
	p, _ := s.GetPost(id)
	if p.ScorePublic || p.up != 10 {
		t.Fatal("fresh votes must still count in the score")
	}
	// a fresh identity that later matures and re-votes counts from then on
	for i := 0; i < 3; i++ {
		s.Vote(id, key(fmt.Sprint("fresh", i)), 0, false)
		s.Vote(id, key(fmt.Sprint("fresh", i)), 1, true)
	}
	if p, _ := s.GetPost(id); !p.ScorePublic {
		t.Fatal("5 mature votes should reveal")
	}
}
