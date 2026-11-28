package web

import (
	"hash/maphash"
	"sync"
	"time"
)

// limiter implements fixed-window counters and temporary bans in memory.
// Keys contain client IPs; they live only for the length of a window or ban
// and are never persisted or logged. Every operation is O(1).
//
// Limits are generous per IP because Czech mobile networks put many users
// behind one address (CGNAT); per-browser limits are stricter.
type limiter struct {
	rules  map[string]rule
	shards [64]shard
	seed   maphash.Seed
	now    func() time.Time
}

type shard struct {
	mu     sync.Mutex
	counts map[string]*window
	bans   map[string]time.Time
}

type rule struct {
	n   int
	per time.Duration
	ban time.Duration // >0: exceeding the limit bans the key for this long
}

type window struct {
	start time.Time
	n     int
	per   time.Duration
}

// Flood protection: an IP sending more than BanThreshold requests per
// minute is refused entirely for BanDuration.
const (
	BanThreshold = 1000
	BanDuration  = 10 * time.Minute
	// maxKeysPerShard bounds memory under a flood of spoofed/rotating keys.
	maxKeysPerShard = 20000
)

func defaultRules() map[string]rule {
	return map[string]rule{
		"req":       {BanThreshold, time.Minute, BanDuration}, // any request, per IP
		"newtoken":  {30, time.Hour, 0},                       // new browser identities, per IP
		"post":      {30, 10 * time.Minute, 0},                // per IP
		"post-t":    {3, 10 * time.Minute, 0},                 // per browser
		"comment":   {120, 10 * time.Minute, 0},               // per IP
		"comment-t": {10, 10 * time.Minute, 0},                // per browser
		"vote":      {600, time.Minute, 0},                    // per IP
		"vote-t":    {60, time.Minute, 0},                     // per browser
		"report":    {100, time.Hour, 0},                      // per IP
		"report-t":  {10, time.Hour, 0},                       // per browser
		"search":    {60, time.Minute, 0},                     // per IP
		"login":     {10, 15 * time.Minute, 0},                // per IP
		"appeal":    {10, time.Hour, 0},                       // per IP
	}
}

func newLimiter(now func() time.Time) *limiter {
	l := &limiter{rules: defaultRules(), seed: maphash.MakeSeed(), now: now}
	for i := range l.shards {
		l.shards[i].counts = map[string]*window{}
		l.shards[i].bans = map[string]time.Time{}
	}
	return l
}

func (l *limiter) shard(k string) *shard {
	return &l.shards[maphash.String(l.seed, k)%uint64(len(l.shards))]
}

// banned reports whether key is currently banned for action and until when.
func (l *limiter) banned(action, key string) (time.Time, bool) {
	k := action + "|" + key
	sh := l.shard(k)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	until, ok := sh.bans[k]
	if ok && l.now().Before(until) {
		return until, true
	}
	return time.Time{}, false
}

// allowKeys checks a client's keys from the most to the least specific.
// The i-th key (e.g. IPv6 /64, /56, /48) gets 4^i times the base limit, so a
// household that rotates /64s still hits the wider limit. It stops at the
// first refusal, so one noisy /64 cannot exhaust (or get banned) its whole
// /56 or /48. O(number of keys) = O(1).
func (l *limiter) allowKeys(action string, keys []string) bool {
	for i, k := range keys {
		if !l.allowN(action, k, 1<<(2*i)) {
			return false
		}
	}
	return true
}

func (l *limiter) allow(action, key string) bool { return l.allowN(action, key, 1) }

func (l *limiter) allowN(action, key string, mult int) bool {
	r, ok := l.rules[action]
	if !ok {
		return true
	}
	r.n *= mult
	now := l.now()
	k := action + "|" + key
	sh := l.shard(k)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if until, ok := sh.bans[k]; ok {
		if now.Before(until) {
			return false
		}
		delete(sh.bans, k)
	}
	w := sh.counts[k]
	if w == nil || now.Sub(w.start) >= r.per {
		if w == nil && len(sh.counts) >= maxKeysPerShard {
			// Table full (likely a distributed flood): let plain requests
			// through, refuse every limited action (writes, search, login).
			// Network-level DDoS belongs to the CDN.
			return action == "req"
		}
		w = &window{start: now, per: r.per}
		sh.counts[k] = w
	}
	if w.n >= r.n {
		if r.ban > 0 {
			sh.bans[k] = now.Add(r.ban)
		}
		return false
	}
	w.n++
	return true
}

// sweep drops expired windows and bans so memory stays bounded.
func (l *limiter) sweep() {
	now := l.now()
	for i := range l.shards {
		sh := &l.shards[i]
		sh.mu.Lock()
		for k, w := range sh.counts {
			if now.Sub(w.start) >= w.per {
				delete(sh.counts, k)
			}
		}
		for k, until := range sh.bans {
			if !now.Before(until) {
				delete(sh.bans, k)
			}
		}
		sh.mu.Unlock()
	}
}
