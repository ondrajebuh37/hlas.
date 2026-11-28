package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hlas-cz/hlas/internal/store"
)

// Benchmarks bypass rate limiting to measure raw handler throughput.
// Run: go test -run x -bench . -benchtime 5s ./internal/web/
func benchEnv(b *testing.B, posts int) *env {
	t := &testing.T{}
	e := newEnv(t)
	e.srv.limits.rules = map[string]rule{}
	for i := 0; i < posts; i++ {
		e.st.CreatePost(store.NewPost{Country: "CZ", Body: fmt.Sprintf("Příspěvek %d s běžným textem pro měření výkonu.", i), AuthorKey: []byte("a"), Nonce: []byte("n")})
	}
	return e
}

func BenchmarkFeedPage(b *testing.B) {
	e := benchEnv(b, 5000)
	h := e.srv.Handler()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			r := httptest.NewRequest("GET", "/?razeni=relevantni", nil)
			r.Header.Set("Accept-Encoding", "gzip")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				b.Fatal(w.Code)
			}
		}
	})
}

func BenchmarkVote(b *testing.B) {
	e := benchEnv(b, 1000)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			i++
			e.st.Vote(int64(i%1000+1), []byte(fmt.Sprintf("v%d-%p", i, pb)), 1, true)
		}
	})
}
