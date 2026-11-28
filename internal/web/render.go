package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/hlas-cz/hlas/internal/locale"
	"github.com/hlas-cz/hlas/internal/mod"
	"github.com/hlas-cz/hlas/internal/store"
)

type pageTemplate struct{ t *template.Template }

// Page is the data passed to every template.
type Page struct {
	Title     string
	Desc      string
	Canonical string
	CSRF      string
	Ver       string
	Cfg       Config
	Admin     *store.Moderator
	AdminCSRF string
	NoIndex   bool
	Home      bool // the front page shows the poster-size wordmark
	Country   locale.Country
	Source    locale.Source
	Threshold int
	Data      any

	srv *Server
}

// Translation helpers available in templates as {{$.T "key"}} etc.
func (p Page) T(key string) string              { return tr(p.Country.Lang, key) }
func (p Page) Tf(key string, a ...any) string   { return trf(p.Country.Lang, key, a...) }
func (p Page) Plural(n int, base string) string { return plural(p.Country.Lang, n, base) }
func (p Page) Ago(t time.Time) string           { return p.srv.agoIn(p.Country.Lang, t) }
func (p Page) Lang() string                     { return p.Country.Lang }
func (p Page) Brand() string                    { return p.Country.Brand }

func (s *Server) loadTemplates() error {
	funcs := template.FuncMap{
		"iso":        func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
		"date":       func(t time.Time) string { return t.In(prague).Format("2. 1. 2006 15:04") },
		"body":       renderBody,
		"countries":  func() any { return locale.All },
		"categories": func() any { return mod.Categories },
		"rules":      func() any { return mod.Rules },
		"catLabel":   catLabel,
		"ruleTitle":  ruleTitle,
		"pct":        func(f float64) string { return fmt.Sprintf("%.0f %%", f*100) },
		"f1":         func(f float64) string { return fmt.Sprintf("%.1f", f) },
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
		"list":    func(v ...string) []string { return v },
		"sub":     func(a, b int) int { return a - b },
		"feedurl": func(sort, tag string) string { return feedURL(sort, tag, "", 0) },
	}
	layout, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/partials.html")
	if err != nil {
		return err
	}
	pages := []string{"feed", "post", "compose", "report", "reported", "case", "search", "algorithm",
		"transparency", "error", "offline", "countries", "admin_login", "admin_queue", "admin_case"}
	for slug := range staticPages {
		pages = append(pages, "page_"+slug)
	}
	s.tpl = map[string]*pageTemplate{}
	for _, p := range pages {
		t, err := template.Must(layout.Clone()).ParseFS(templateFS, "templates/"+p+".html")
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		s.tpl[p] = &pageTemplate{t}
	}
	return nil
}

var prague = func() *time.Location {
	l, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		return time.FixedZone("CET", 3600)
	}
	return l
}()

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, p Page) {
	b, err := s.renderHTML(r, name, &p)
	if err != nil {
		s.log.Error("render", "tpl", name, "err", err)
		http.Error(w, "Interní chyba.", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	// Pages contain the reader's own vote state, so they are private.
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "private, no-cache")
	}
	if p.NoIndex {
		h.Set("X-Robots-Tag", "noindex, nofollow")
	}
	w.WriteHeader(status)
	w.Write(b)
}

// renderHTML fills the common page fields and executes the template.
func (s *Server) renderHTML(r *http.Request, name string, p *Page) ([]byte, error) {
	p.Ver = s.assetVer
	p.Cfg = s.cfg
	p.srv = s
	if p.Country.Code == "" {
		p.Country, p.Source = s.country(r)
	}
	if p.Threshold == 0 {
		p.Threshold, _ = s.st.Threshold()
	}
	if p.CSRF == "" {
		p.CSRF = s.formToken(r)
	}
	if p.Canonical == "" && s.cfg.BaseURL != "" {
		p.Canonical = strings.TrimRight(s.cfg.BaseURL, "/") + r.URL.RequestURI()
	}
	var buf bytes.Buffer
	buf.Grow(48 << 10)
	err := s.tpl[name].t.ExecuteTemplate(&buf, "layout.html", *p)
	return buf.Bytes(), err
}

func (s *Server) errorPage(w http.ResponseWriter, r *http.Request, status int, msg string) {
	if wantsJSON(r) {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	s.render(w, r, status, "error", Page{Title: "Chyba – hlas.", NoIndex: true, Data: msg})
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func catLabel(id string) string {
	if c, ok := mod.CategoryByID(id); ok {
		return c.Label
	}
	if id == "none" {
		return "bez porušení"
	}
	return id
}

func ruleTitle(id string) string {
	if r, ok := mod.RuleByID(id); ok {
		return r.ID + " " + r.Title
	}
	return id
}

var urlRe = regexp.MustCompile(`https?://[^\s<>"'\x60]+`)

// renderBody escapes user text and turns URLs and #hashtags into links.
// Everything is escaped first: only the literal <a> and <br> tags written
// here are ever emitted as markup.
func renderBody(text string) template.HTML {
	var b strings.Builder
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			b.WriteString("<br>")
		}
		last := 0
		for _, m := range urlRe.FindAllStringIndex(line, -1) {
			u := trimURL(line[m[0]:m[1]])
			end := m[0] + len(u)
			writeTags(&b, line[last:m[0]])
			if pu, err := url.Parse(u); err == nil && (pu.Scheme == "http" || pu.Scheme == "https") && pu.Host != "" {
				fmt.Fprintf(&b, `<a href="%s" rel="nofollow ugc noopener noreferrer">%s</a>`, html.EscapeString(pu.String()), html.EscapeString(u))
			} else {
				b.WriteString(html.EscapeString(u))
			}
			last = end
		}
		writeTags(&b, line[last:])
	}
	return template.HTML(b.String())
}

// trimURL drops trailing punctuation that belongs to the sentence, keeping a
// closing parenthesis that balances one inside the URL (…/Foo_(bar)).
func trimURL(u string) string {
	for len(u) > 0 {
		c := u[len(u)-1]
		if strings.IndexByte(".,;:!?", c) >= 0 || (c == ')' && strings.Count(u, "(") < strings.Count(u, ")")) {
			u = u[:len(u)-1]
			continue
		}
		return u
	}
	return u
}

// writeTags escapes text and links hashtags, using the same rules as
// store.ExtractTags so that every link leads to a real tag feed.
func writeTags(b *strings.Builder, text string) {
	last := 0
	for _, loc := range store.ExtractTagSpans(text) {
		b.WriteString(html.EscapeString(text[last:loc[0]]))
		label := text[loc[0]+1 : loc[1]]
		fmt.Fprintf(b, `<a class="tag" href="/?tag=%s">#%s</a>`, url.QueryEscape(store.NormalizeTag(label)), html.EscapeString(label))
		last = loc[1]
	}
	b.WriteString(html.EscapeString(text[last:]))
}

// PostView is the template-facing representation of a post. Score fields are
// only filled when the score is public; there is no other path for the
// score to reach HTML.
type PostView struct {
	ID          int64
	CreatedAt   time.Time
	Country     string
	Nickname    string
	Tripcode    string
	Body        string
	URL         string
	Domain      string
	Public      bool
	Score       string
	Up, Down    int
	My          int
	Comments    int
	Status      string
	RemovalRule string
	RemovalWhy  string
	IsTest      bool
}

func viewPost(p *store.Post, my int) PostView {
	v := PostView{
		ID: p.ID, CreatedAt: p.CreatedAt, Country: p.Country,
		Nickname: p.Nickname, Tripcode: p.Tripcode, Body: p.Body, URL: p.URL, My: my,
		Comments: p.CommentCount, Status: p.Status, RemovalRule: p.RemovalRule, RemovalWhy: p.RemovalReason, IsTest: p.IsTest,
	}
	if u, err := url.Parse(p.URL); err == nil {
		v.Domain = strings.TrimPrefix(u.Hostname(), "www.")
	}
	if sc, up, down, ok := p.PublicScore(); ok {
		v.Public, v.Up, v.Down = true, up, down
		v.Score = fmt.Sprintf("%+d", sc)
		if sc == 0 {
			v.Score = "0"
		}
	}
	return v
}
