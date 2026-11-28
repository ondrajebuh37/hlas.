package web

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hlas-cz/hlas/internal/store"
)

// pageCache holds fully rendered, pre-compressed feed pages for readers
// without a browser cookie. Such readers have no own votes to show, so every
// one of them gets byte-identical HTML; serving it is a map lookup and a
// write. The embedded form token is bound to "anon" and only accepted
// together with a same-origin Origin/Referer, so sharing it is safe.
type pageCache struct {
	mu    sync.Mutex
	m     map[string]cachedPage
	bytes int
}

type cachedPage struct {
	at      time.Time
	gen     uint64
	raw, gz []byte
	noIndex bool
}

// Bounds: entries and total bytes. When either is exceeded the cache starts
// over; a refill costs one render per page, so this is cheap and simple.
const (
	pageCacheMax   = 2000
	pageCacheBytes = 32 << 20
)

func (c *pageCache) get(key string, now time.Time, gen uint64) (cachedPage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.m[key]
	if !ok || p.gen != gen || now.Sub(p.at) >= store.FeedCacheTTL || now.Before(p.at) {
		return cachedPage{}, false
	}
	return p, true
}

func (c *pageCache) put(key string, p cachedPage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	size := len(p.raw) + len(p.gz)
	if c.m == nil || len(c.m) >= pageCacheMax || c.bytes+size > pageCacheBytes {
		c.m = make(map[string]cachedPage, 64)
		c.bytes = 0
	}
	if old, ok := c.m[key]; ok {
		c.bytes -= len(old.raw) + len(old.gz)
	}
	c.m[key] = p
	c.bytes += size
}

func newCachedPage(raw []byte, now time.Time, gen uint64, noIndex bool) cachedPage {
	var b bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	zw.Write(raw)
	zw.Close()
	// Copy to exact size: the render buffer is over-allocated on purpose.
	return cachedPage{at: now, gen: gen, raw: bytes.Clone(raw), gz: bytes.Clone(b.Bytes()), noIndex: noIndex}
}

// write serves a cached page. Content-Encoding is set here, so the gzip
// middleware passes the bytes through untouched.
func (p cachedPage) write(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "private, no-cache")
	if p.noIndex {
		h.Set("X-Robots-Tag", "noindex, nofollow")
	}
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		w.Write(p.gz)
		return
	}
	w.Write(p.raw)
}
