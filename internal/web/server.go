// Package web serves the hlas. website: server-rendered HTML that works
// without JavaScript, plus a few JSON responses for progressive enhancement.
package web

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hlas-cz/hlas/internal/locale"
	"github.com/hlas-cz/hlas/internal/mod"
	"github.com/hlas-cz/hlas/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Config comes from environment variables (see .env.example).
type Config struct {
	Production bool
	BaseURL    string // e.g. https://hlas.example
	TrustProxy string // "", "xff" or "cloudflare"
	SourceURL  string // AGPL §13: where users can get the source code

	OperatorName    string
	OperatorAddress string
	OperatorID      string // IČO
	OperatorEmail   string
	Funding         string

	Countries locale.Set // enabled national spaces
	GeoHeader string     // country header from a trusted proxy, e.g. CF-IPCountry

	MaxConcurrent int
}

type Server struct {
	cfg        Config
	st         *store.Store
	secret     []byte
	limits     *limiter
	tpl        map[string]*pageTemplate
	assets     map[string]asset
	assetVer   string
	mailer     *mod.Mailer
	classifier mod.Classifier
	pages      pageCache
	base       *url.URL // parsed HLAS_BASE_URL, nil when not configured
	log        *slog.Logger
	now        func() time.Time
}

type asset struct {
	body, gz []byte
	ctype    string
}

func New(cfg Config, st *store.Store, secret []byte, mailer *mod.Mailer, classifier mod.Classifier, log *slog.Logger) (*Server, error) {
	if len(secret) < 32 {
		return nil, fmt.Errorf("HLAS_SECRET musí mít alespoň 32 bajtů")
	}
	if cfg.MaxConcurrent == 0 {
		cfg.MaxConcurrent = 1024
	}
	if cfg.Countries.Default.Code == "" {
		cfg.Countries = locale.NewSet("CZ")
	}
	if cfg.SourceURL == "" {
		cfg.SourceURL = "https://github.com/hlas-cz/hlas"
	}
	s := &Server{cfg: cfg, st: st, secret: secret, mailer: mailer, classifier: classifier, log: log, now: time.Now}
	s.limits = newLimiter(func() time.Time { return s.now() })
	if cfg.BaseURL != "" {
		u, err := url.Parse(cfg.BaseURL)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("invalid HLAS_BASE_URL %q", cfg.BaseURL)
		}
		s.base = u
	}
	if err := s.loadAssets(); err != nil {
		return nil, err
	}
	if err := s.loadTemplates(); err != nil {
		return nil, err
	}
	return s, nil
}

// loadAssets reads static files into memory, pre-compresses them and derives
// a content version used for cache busting and the service worker.
func (s *Server) loadAssets() error {
	s.assets = map[string]asset{}
	h := sha256.New()
	err := fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := staticFS.ReadFile(p)
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(p, "static/")
		a := asset{body: b, ctype: contentType(name)}
		if compressible(a.ctype) {
			var buf strings.Builder
			zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
			zw.Write(b)
			zw.Close()
			a.gz = []byte(buf.String())
		}
		s.assets[name] = a
		h.Write([]byte(name))
		h.Write(b)
		return nil
	})
	s.assetVer = hex.EncodeToString(h.Sum(nil))[:10]
	return err
}

func contentType(name string) string {
	switch path.Ext(name) {
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".webmanifest":
		return "application/manifest+json"
	case ".html":
		return "text/html; charset=utf-8"
	case ".txt":
		return "text/plain; charset=utf-8"
	}
	return "application/octet-stream"
}

func compressible(ct string) bool {
	return strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "svg")
}

// Handler returns the full HTTP handler with middleware.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// public
	mux.HandleFunc("GET /{$}", s.handleFeed)
	mux.HandleFunc("GET /napsat", s.handleCompose)
	mux.HandleFunc("POST /p", s.handleCreatePost)
	mux.HandleFunc("GET /p/{id}", s.handlePost)
	mux.HandleFunc("POST /p/{id}/hlas", s.handleVote)
	mux.HandleFunc("POST /p/{id}/komentar", s.handleComment)
	mux.HandleFunc("POST /p/{id}/smazat", s.handleDeletePost)
	mux.HandleFunc("POST /k/{id}/smazat", s.handleDeleteComment)
	mux.HandleFunc("GET /nahlasit", s.handleReportForm)
	mux.HandleFunc("POST /nahlasit", s.handleReport)
	mux.HandleFunc("GET /pripad/{id}", s.handleCasePublic)
	mux.HandleFunc("POST /pripad/{id}/prezkum", s.handleAppeal)
	mux.HandleFunc("GET /hledat", s.handleSearch)
	mux.HandleFunc("GET /zeme", s.handleCountries)
	mux.HandleFunc("POST /zeme", s.handleSetCountry)
	mux.HandleFunc("GET /algoritmus", s.handleAlgorithm)
	mux.HandleFunc("GET /transparentnost", s.handleTransparency)
	for slug := range staticPages {
		mux.HandleFunc("GET /"+slug, s.handleStaticPage)
	}
	mux.HandleFunc("GET /static/{file...}", s.handleAsset)
	mux.HandleFunc("GET /sw.js", s.handleSW)
	mux.HandleFunc("GET /manifest.webmanifest", s.handleRootAsset("manifest.webmanifest"))
	mux.HandleFunc("GET /favicon.ico", s.handleRootAsset("icon-192.png"))
	mux.HandleFunc("GET /apple-touch-icon.png", s.handleRootAsset("apple-touch-icon.png"))
	mux.HandleFunc("GET /robots.txt", s.handleRootAsset("robots.txt"))
	mux.HandleFunc("GET /offline", s.handleOffline)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	// admin
	mux.HandleFunc("GET /admin/login", s.handleLoginForm)
	mux.HandleFunc("POST /admin/login", s.handleLogin)
	mux.HandleFunc("POST /admin/logout", s.admin(s.handleLogout))
	mux.HandleFunc("GET /admin", s.admin(s.handleQueue))
	mux.HandleFunc("GET /admin/case/{id}", s.admin(s.handleCase))
	mux.HandleFunc("POST /admin/case/{id}/rozhodnuti", s.admin(s.handleDecide))
	mux.HandleFunc("POST /admin/case/{id}/prezkum", s.admin(s.handleDecideAppeal))
	mux.HandleFunc("POST /admin/case/{id}/odstranit", s.admin(s.handleRemoveAfterAppeal))
	mux.HandleFunc("/", s.handleNotFound)

	var h http.Handler = mux
	h = s.limitBody(h)
	h = gzipMiddleware(h)
	h = s.securityHeaders(h)
	h = s.rateLimitAll(h)
	h = concurrencyLimit(s.cfg.MaxConcurrent, h)
	h = s.recoverer(h)
	return h
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	csp := "default-src 'none'; style-src 'self'; script-src 'self'; img-src 'self'; connect-src 'self'; " +
		"manifest-src 'self'; worker-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", csp)
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "same-origin")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Cross-Origin-Opener-Policy", "same-origin")
		hd.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), interest-cohort=(), browsing-topics=()")
		if s.cfg.Production {
			hd.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) rateLimitAll(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys := clientKeys(r, s.cfg.TrustProxy)
		if !s.limits.allowKeys("req", keys) {
			retry := 60
			for _, k := range keys {
				if until, ok := s.limits.banned("req", k); ok {
					retry = max(retry, int(until.Sub(s.now()).Seconds())+1)
				}
			}
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			http.Error(w, "Příliš mnoho požadavků. Zkuste to prosím později.", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// concurrencyLimit sheds load instead of queueing unboundedly.
func concurrencyLimit(n int, next http.Handler) http.Handler {
	sem := make(chan struct{}, n)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
			next.ServeHTTP(w, r)
		default:
			w.Header().Set("Retry-After", "5")
			http.Error(w, "Služba je přetížená, zkuste to za chvíli.", http.StatusServiceUnavailable)
		}
	})
}

const maxBody = 32 << 10

func (s *Server) limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("panic", "err", fmt.Sprint(v), "path", r.URL.Path)
				http.Error(w, "Interní chyba.", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

var gzPool = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, 5); return w }}

type gzWriter struct {
	http.ResponseWriter
	zw      *gzip.Writer
	decided bool
	use     bool
}

func (g *gzWriter) WriteHeader(code int) {
	if !g.decided {
		g.decided = true
		ct := g.Header().Get("Content-Type")
		if g.Header().Get("Content-Encoding") == "" && compressible(ct) && code != http.StatusNoContent && code != http.StatusNotModified {
			g.use = true
			g.Header().Set("Content-Encoding", "gzip")
			g.Header().Del("Content-Length")
			g.zw.Reset(g.ResponseWriter)
		}
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzWriter) Write(b []byte) (int, error) {
	if !g.decided {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(b))
		}
		g.WriteHeader(http.StatusOK)
	}
	if g.use {
		return g.zw.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Accept-Encoding")
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || strings.HasPrefix(r.URL.Path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		zw := gzPool.Get().(*gzip.Writer)
		g := &gzWriter{ResponseWriter: w, zw: zw}
		next.ServeHTTP(g, r)
		if g.use {
			zw.Close()
		}
		zw.Reset(io.Discard)
		gzPool.Put(zw)
	})
}

// Run starts background jobs: retention purge, daily threshold check, rate
// limit sweeping and, if configured, the AI pre-classifier.
func (s *Server) Run(ctx context.Context) {
	go s.every(ctx, time.Minute, s.limits.sweep)
	go s.every(ctx, 10*time.Minute, func() {
		if err := s.st.Purge(); err != nil {
			s.log.Error("purge", "err", err)
		}
		if _, err := s.st.Threshold(); err != nil {
			s.log.Error("threshold", "err", err)
		}
	})
	if s.classifier != nil {
		go s.every(ctx, 30*time.Second, func() { s.classifyPending(ctx) })
	}
}

func (s *Server) every(ctx context.Context, d time.Duration, f func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	f()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f()
		}
	}
}

// classifyPending runs the optional AI over unclassified open cases. Errors
// are recorded as model "error" so a broken AI never blocks moderation.
func (s *Server) classifyPending(ctx context.Context) {
	cases, err := s.st.CasesAwaitingAI(10)
	if err != nil {
		s.log.Error("ai queue", "err", err)
		return
	}
	for _, c := range cases {
		body, url, _, err := s.st.TargetText(c.TargetType, c.TargetID)
		if err != nil {
			// Mark it, or this case would be retried forever and ten such
			// cases would block the queue.
			s.st.SetAI(c.ID, store.AIAssessment{Model: "error", Reason: "Obsah nelze načíst; posuďte ručně.", PromptVersion: mod.PromptVersion})
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		a, err := s.classifier.Classify(cctx, strings.TrimSpace(body+"\n"+url))
		cancel()
		res := store.AIAssessment{Model: s.classifier.Model(), PromptVersion: mod.PromptVersion}
		if err != nil {
			res.Model = "error"
			res.Reason = "AI klasifikace selhala; posuďte ručně."
			s.log.Warn("ai classify", "case", c.ID, "err", err)
		} else {
			res.Category, res.Confidence, res.Reason, res.Rule, res.Priority = a.Category, a.Confidence, a.Reason, a.Rule, a.Priority
		}
		if err := s.st.SetAI(c.ID, res); err != nil {
			s.log.Error("ai store", "err", err)
		}
	}
}
