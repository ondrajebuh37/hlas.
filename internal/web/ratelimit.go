package web

import (
	"sync"
	"time"
)

// limiter implements fixed-window counters in memory. Keys contain client
// IPs; they are kept only for the length of a window and never persisted.
// Limits are generous per IP because Czech mobile networks put many users
// behind one address (CGNAT); per-browser limits are stricter.
type limiter struct {
	mu     sync.Mutex
	rules  map[string]rule
	counts map[string]*window
	now    func() time.Time
}

type rule struct {
	n   int
	per time.Duration
}

type window struct {
	start time.Time
	n     int
	per   time.Duration
}

func defaultRules() map[string]rule {
	return map[string]rule{
		"req":       {600, time.Minute},      // any request, per IP
		"newtoken":  {30, time.Hour},         // new browser identities, per IP
		"post":      {30, 10 * time.Minute},  // per IP
		"post-t":    {3, 10 * time.Minute},   // per browser
		"comment":   {120, 10 * time.Minute}, // per IP
		"comment-t": {10, 10 * time.Minute},  // per browser
		"vote":      {600, time.Minute},      // per IP
		"vote-t":    {60, time.Minute},       // per browser
		"report":    {100, time.Hour},        // per IP
		"report-t":  {10, time.Hour},         // per browser
		"search":    {60, time.Minute},       // per IP
		"login":     {10, 15 * time.Minute},  // per IP
		"appeal":    {10, time.Hour},         // per IP
	}
}

func newLimiter(now func() time.Time) *limiter {
	l := &limiter{rules: defaultRules(), counts: map[string]*window{}, now: now}
	return l
}

func (l *limiter) allow(action, key string) bool {
	r, ok := l.rules[action]
	if !ok {
		return true
	}
	now := l.now()
	k := action + "|" + key
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.counts[k]
	if w == nil || now.Sub(w.start) >= r.per {
		w = &window{start: now, per: r.per}
		l.counts[k] = w
	}
	if w.n >= r.n {
		return false
	}
	w.n++
	return true
}

// sweep drops expired windows so memory stays bounded.
func (l *limiter) sweep() {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, w := range l.counts {
		if now.Sub(w.start) >= w.per {
			delete(l.counts, k)
		}
	}
}
