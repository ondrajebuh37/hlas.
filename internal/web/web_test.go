package web

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hlas-cz/hlas/internal/auth"
	"github.com/hlas-cz/hlas/internal/mod"
	"github.com/hlas-cz/hlas/internal/store"
)

type env struct {
	t   *testing.T
	srv *Server
	st  *store.Store
	ts  *httptest.Server
	clk time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{t: t, st: st, clk: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)}
	st.Now = func() time.Time { return e.clk }
	srv, err := New(Config{}, st, bytes.Repeat([]byte("k"), 32), &mod.Mailer{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	srv.now = func() time.Time { return e.clk }
	e.srv = srv
	e.ts = httptest.NewServer(srv.Handler())
	t.Cleanup(e.ts.Close)
	return e
}

func (e *env) tick(d time.Duration) { e.clk = e.clk.Add(d) }

type client struct {
	e      *env
	c      *http.Client
	origin bool
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, origin: true, c: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *client) get(path string) (*http.Response, string) {
	c.e.t.Helper()
	resp, err := c.c.Get(c.e.ts.URL + path)
	if err != nil {
		c.e.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

func (c *client) post(path string, form url.Values, hdr ...string) (*http.Response, string) {
	c.e.t.Helper()
	req, _ := http.NewRequest("POST", c.e.ts.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c.origin {
		req.Header.Set("Origin", c.e.ts.URL)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := c.c.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

var csrfRe = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

func (c *client) csrf(path string) string {
	c.e.t.Helper()
	_, body := c.get(path)
	m := csrfRe.FindStringSubmatch(body)
	if m == nil {
		c.e.t.Fatalf("no csrf on %s", path)
	}
	return m[1]
}

// publish creates a post the way a browser without JavaScript would.
func (c *client) publish(text string) int64 {
	c.e.t.Helper()
	tok := c.csrf("/napsat")
	c.e.tick(3 * time.Second)
	resp, body := c.post("/p", url.Values{"csrf": {tok}, "text": {text}})
	if resp.StatusCode != http.StatusSeeOther {
		c.e.t.Fatalf("publish: %d %s", resp.StatusCode, body)
	}
	var id int64
	fmt.Sscanf(resp.Header.Get("Location"), "/p/%d", &id)
	return id
}

func (c *client) vote(id int64, v string, json bool) (*http.Response, string) {
	tok := c.csrf(fmt.Sprintf("/p/%d", id))
	if json {
		return c.post(fmt.Sprintf("/p/%d/hlas", id), url.Values{"csrf": {tok}, "v": {v}}, "Accept", "application/json")
	}
	return c.post(fmt.Sprintf("/p/%d/hlas", id), url.Values{"csrf": {tok}, "v": {v}, "zpet": {"/"}})
}

func TestNoJSFullFlow(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	id := c.publish("První příspěvek na hlas.")
	_, body := c.get(fmt.Sprintf("/p/%d", id))
	if !strings.Contains(body, "První příspěvek na hlas.") {
		t.Fatal("post not shown")
	}
	resp, _ := c.vote(id, "1", false)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != fmt.Sprintf("/#p%d", id) {
		t.Fatalf("vote redirect %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	_, body = c.get("/")
	if !strings.Contains(body, `aria-pressed="true"`) {
		t.Fatal("own vote state not shown")
	}
	// comment
	tok := c.csrf(fmt.Sprintf("/p/%d", id))
	e.tick(3 * time.Second)
	resp, _ = c.post(fmt.Sprintf("/p/%d/komentar", id), url.Values{"csrf": {tok}, "text": {"Souhlasím."}, "prezdivka": {"Jana"}})
	if resp.StatusCode != 303 {
		t.Fatalf("comment %d", resp.StatusCode)
	}
	_, body = c.get(fmt.Sprintf("/p/%d", id))
	if !strings.Contains(body, "Souhlasím.") || !strings.Contains(body, "Jana") || !strings.Contains(body, "1 komentář") {
		t.Fatal("comment not shown")
	}
	// sorting pages render
	for _, s := range []string{"nove", "relevantni", "den", "tyden", "mesic"} {
		if r, _ := c.get("/?razeni=" + s); r.StatusCode != 200 {
			t.Fatalf("sort %s", s)
		}
	}
	// report
	tok = c.csrf(fmt.Sprintf("/nahlasit?p=%d", id))
	e.tick(3 * time.Second)
	resp, body = c.post("/nahlasit", url.Values{"csrf": {tok}, "typ": {"post"}, "id": {fmt.Sprint(id)}, "kategorie": {"spam"}, "dobra_vira": {"1"}})
	if resp.StatusCode != 200 || !strings.Contains(body, "hlášení přijato") {
		t.Fatalf("report %d", resp.StatusCode)
	}
	// search
	_, body = c.get("/hledat?q=prvni")
	if !strings.Contains(body, "První příspěvek") {
		t.Fatal("search")
	}
	// static pages
	for _, p := range []string{"/pravidla", "/soukromi", "/podminky", "/provozovatel", "/instalace", "/algoritmus", "/transparentnost", "/offline"} {
		if r, _ := c.get(p); r.StatusCode != 200 {
			t.Fatalf("%s: %d", p, r.StatusCode)
		}
	}
}

func TestHiddenScoreNeverLeaks(t *testing.T) {
	e := newEnv(t)
	author := e.client()
	warm := author.publish("Rozcvička")
	// Voters' identities must be older than rank.RevealMinAge to count
	// towards the reveal: mint them with a vote elsewhere, then let time pass.
	voters := make([]*client, 5)
	for i := range voters {
		voters[i] = e.client()
		voters[i].vote(warm, "1", true)
	}
	e.tick(2 * time.Hour)
	id := author.publish("Skryté skóre")
	for i := 0; i < 4; i++ {
		c := voters[i]
		resp, body := c.vote(id, "1", true)
		if resp.StatusCode != 200 {
			t.Fatalf("vote %d %s", resp.StatusCode, body)
		}
		var out map[string]any
		json.Unmarshal([]byte(body), &out)
		if _, ok := out["score"]; ok || out["public"] != false {
			t.Fatalf("score leaked in JSON: %s", body)
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("JSON cacheable")
		}
	}
	for _, path := range []string{"/", fmt.Sprintf("/p/%d", id), "/?razeni=relevantni", "/hledat?q=skryte"} {
		resp, body := author.get(path)
		if strings.Contains(body, "+4") || strings.Contains(body, "&#43;4") || strings.Contains(body, "4 pro") {
			t.Fatalf("score leaked on %s", path)
		}
		if !strings.Contains(body, "skryto") {
			t.Fatalf("hidden marker missing on %s", path)
		}
		if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "private") {
			t.Fatalf("page publicly cacheable: %s", cc)
		}
	}
	// best-of lists exclude hidden posts so position cannot leak the score
	if _, body := author.get("/?razeni=den"); strings.Contains(body, "Skryté skóre") {
		t.Fatal("hidden post in top list")
	}
	// fifth vote reveals
	_, body := voters[4].vote(id, "-1", true)
	if !strings.Contains(body, `"score":3`) {
		t.Fatalf("not revealed: %s", body)
	}
	if _, body := author.get(fmt.Sprintf("/p/%d", id)); !strings.Contains(body, "&#43;3") {
		t.Fatal("revealed score not shown")
	}
}

func TestVoteToggleAndChange(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	id := c.publish("Hlasování")
	_, b := c.vote(id, "1", true)
	if !strings.Contains(b, `"my":1`) {
		t.Fatal(b)
	}
	_, b = c.vote(id, "1", true) // same button again removes the vote
	if !strings.Contains(b, `"my":0`) {
		t.Fatal(b)
	}
	c.vote(id, "1", true)
	_, b = c.vote(id, "-1", true)
	if !strings.Contains(b, `"my":-1`) {
		t.Fatal(b)
	}
	// The vote count itself is hidden from package web (score not public
	// yet); the JSON above already confirmed the reader's own state.
}

func TestCSRF(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	id := c.publish("CSRF")
	tok := c.csrf("/")
	// missing token
	if r, _ := c.post(fmt.Sprintf("/p/%d/hlas", id), url.Values{"v": {"1"}}); r.StatusCode != 403 {
		t.Fatalf("no token: %d", r.StatusCode)
	}
	// forged token
	if r, _ := c.post(fmt.Sprintf("/p/%d/hlas", id), url.Values{"v": {"1"}, "csrf": {"123.abcd"}}); r.StatusCode != 403 {
		t.Fatal("forged token")
	}
	// foreign origin with valid token
	if r, _ := c.post(fmt.Sprintf("/p/%d/hlas", id), url.Values{"v": {"1"}, "csrf": {tok}}, "Origin", "https://evil.example"); r.StatusCode != 403 {
		t.Fatal("foreign origin")
	}
	// token from another browser is not valid for this one
	other := e.client()
	other.publish("jiný prohlížeč")
	otherTok := other.csrf("/")
	if r, _ := c.post(fmt.Sprintf("/p/%d/hlas", id), url.Values{"v": {"1"}, "csrf": {otherTok}}); r.StatusCode != 403 {
		t.Fatal("cross-browser token")
	}
	// anonymous token without Origin/Referer is refused
	fresh := e.client()
	fresh.origin = false
	anonTok := fresh.csrf("/")
	if r, _ := fresh.post(fmt.Sprintf("/p/%d/hlas", id), url.Values{"v": {"1"}, "csrf": {anonTok}}); r.StatusCode != 403 {
		t.Fatal("anon token without origin")
	}
	// ... but accepted with a same-origin Referer (old browsers without Origin)
	if r, _ := fresh.post(fmt.Sprintf("/p/%d/hlas", id), url.Values{"v": {"1"}, "csrf": {anonTok}}, "Referer", e.ts.URL+"/"); r.StatusCode != 303 {
		t.Fatalf("referer fallback: %d", r.StatusCode)
	}
	// expired token
	e.tick(13 * time.Hour)
	if r, _ := c.post(fmt.Sprintf("/p/%d/hlas", id), url.Values{"v": {"1"}, "csrf": {tok}}); r.StatusCode != 403 {
		t.Fatal("expired token")
	}
}

func TestAntiBot(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	tok := c.csrf("/napsat")
	// submitted instantly
	if r, _ := c.post("/p", url.Values{"csrf": {tok}, "text": {"rychlý bot"}}); r.StatusCode != 400 {
		t.Fatalf("too fast: %d", r.StatusCode)
	}
	e.tick(3 * time.Second)
	// honeypot
	if r, _ := c.post("/p", url.Values{"csrf": {tok}, "text": {"bot s medem"}, "web": {"http://spam"}}); r.StatusCode != 403 {
		t.Fatalf("honeypot: %d", r.StatusCode)
	}
	// per-browser post rate limit: 3 per 10 minutes
	for i := 0; i < 3; i++ {
		c.publish(fmt.Sprintf("příspěvek %d", i))
	}
	tok = c.csrf("/napsat")
	e.tick(3 * time.Second)
	if r, _ := c.post("/p", url.Values{"csrf": {tok}, "text": {"čtvrtý"}}); r.StatusCode != 429 {
		t.Fatalf("rate limit: %d", r.StatusCode)
	}
	// duplicate content
	d := e.client()
	tok = d.csrf("/napsat")
	e.tick(3 * time.Second)
	if r, _ := d.post("/p", url.Values{"csrf": {tok}, "text": {"příspěvek 0"}}); r.StatusCode != 409 {
		t.Fatalf("duplicate: %d", r.StatusCode)
	}
}

func TestXSSAndInputValidation(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	payloads := []string{
		`<script>alert(1)</script>`,
		`<img src=x onerror=alert(1)>`,
		`https://example.org/"><script>alert(2)</script>`,
		`https://example.org/?a=1&b="onmouseover=alert(3)`,
		"javascript:alert(4)",
	}
	id := c.publish(strings.Join(payloads, "\n"))
	_, body := c.get(fmt.Sprintf("/p/%d", id))
	for _, bad := range []string{"<script>alert", "<img src=x", `"onmouseover=`, `href="javascript:`} {
		if strings.Contains(body, bad) {
			t.Fatalf("unescaped %q in output", bad)
		}
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatal("escaped text missing")
	}
	// URL field validation
	for _, u := range []string{"javascript:alert(1)", "data:text/html,x", "https://user:pw@evil.example", "ftp://x.cz", "http://localhost"} {
		tok := c.csrf("/napsat")
		e.tick(3 * time.Second)
		r, _ := c.post("/p", url.Values{"csrf": {tok}, "text": {"odkaz " + u}, "odkaz": {u}})
		if r.StatusCode != 400 {
			t.Fatalf("url %q accepted: %d", u, r.StatusCode)
		}
	}
	// reserved nickname
	tok := c.csrf("/napsat")
	e.tick(3 * time.Second)
	if r, _ := c.post("/p", url.Values{"csrf": {tok}, "text": {"oficiální"}, "prezdivka": {"Moderátor"}}); r.StatusCode != 400 {
		t.Fatal("reserved nickname accepted")
	}
}

func TestSQLInjectionInputs(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	for _, q := range []string{`' OR 1=1 --`, `"; DROP TABLE posts; --`, `*`, `NEAR(`, `%27`} {
		if r, _ := c.get("/hledat?q=" + url.QueryEscape(q)); r.StatusCode != 200 {
			t.Fatalf("search %q: %d", q, r.StatusCode)
		}
	}
	for _, p := range []string{"/p/1%20OR%201=1", "/p/-1", "/?tema=' OR 1=1", "/?razeni=;DROP", "/?strana=-5", "/?strana=99999999999"} {
		if r, _ := c.get(p); r.StatusCode >= 500 {
			t.Fatalf("%s: %d", p, r.StatusCode)
		}
	}
	if _, err := e.st.GetPost(1); err != nil && err != store.ErrNotFound {
		t.Fatal(err)
	}
}

func TestOpenRedirect(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	id := c.publish("redirect")
	for _, z := range []string{"//evil.example", "https://evil.example", "/\\evil.example", "/x\r\nSet-Cookie: a=b"} {
		tok := c.csrf("/")
		r, _ := c.post(fmt.Sprintf("/p/%d/hlas", id), url.Values{"csrf": {tok}, "v": {"1"}, "zpet": {z}})
		if loc := r.Header.Get("Location"); !strings.HasPrefix(loc, fmt.Sprintf("/p/%d", id)) {
			t.Fatalf("open redirect via %q -> %q", z, loc)
		}
	}
}

func TestDeleteOwnOnly(t *testing.T) {
	e := newEnv(t)
	a, b := e.client(), e.client()
	id := a.publish("můj příspěvek")
	_, body := a.get(fmt.Sprintf("/p/%d", id))
	if !strings.Contains(body, "Smazat můj příspěvek") {
		t.Fatal("author has no delete button")
	}
	b.publish("cizí")
	tok := b.csrf(fmt.Sprintf("/p/%d", id))
	if r, _ := b.post(fmt.Sprintf("/p/%d/smazat", id), url.Values{"csrf": {tok}}); r.StatusCode != 403 {
		t.Fatal("other browser deleted post")
	}
	tok = a.csrf(fmt.Sprintf("/p/%d", id))
	if r, _ := a.post(fmt.Sprintf("/p/%d/smazat", id), url.Values{"csrf": {tok}}); r.StatusCode != 303 {
		t.Fatal("author delete")
	}
	if _, body := a.get(fmt.Sprintf("/p/%d", id)); strings.Contains(body, "můj příspěvek") || !strings.Contains(body, "Smazáno autorem") {
		t.Fatal("not erased")
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	r, _ := e.client().get("/")
	for h, want := range map[string]string{
		"Content-Security-Policy": "default-src 'none'",
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "same-origin",
	} {
		if !strings.Contains(r.Header.Get(h), want) {
			t.Errorf("%s = %q", h, r.Header.Get(h))
		}
	}
	if strings.Contains(r.Header.Get("Content-Security-Policy"), "unsafe-inline") {
		t.Fatal("unsafe-inline in CSP")
	}
	// cookie is only set on first action, not on reading
	if len(r.Cookies()) != 0 {
		t.Fatal("cookie set on read")
	}
	c := e.client()
	c.publish("cookie")
	u, _ := url.Parse(e.ts.URL)
	for _, ck := range c.c.Jar.Cookies(u) {
		if ck.Name == e.srv.tokenCookie() && ck.Value == "" {
			t.Fatal("empty cookie")
		}
	}
}

func TestBodyLimit(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	tok := c.csrf("/napsat")
	e.tick(3 * time.Second)
	r, _ := c.post("/p", url.Values{"csrf": {tok}, "text": {strings.Repeat("a", 100<<10)}})
	if r.StatusCode < 400 {
		t.Fatal("huge body accepted")
	}
}

func setupModerators(t *testing.T, e *env) (string, string) {
	h, _ := auth.HashPassword("heslo-pro-test-123")
	sec1, sec2 := auth.NewTOTPSecret(), auth.NewTOTPSecret()
	e.st.CreateModerator("anna", h, sec1, "moderator")
	e.st.CreateModerator("boris", h, sec2, "admin")
	return sec1, sec2
}

func (c *client) login(name, secret string) *http.Response {
	tok := c.csrf("/admin/login")
	code, _ := auth.TOTP(secret, c.e.clk)
	r, _ := c.post("/admin/login", url.Values{"csrf": {tok}, "jmeno": {name}, "heslo": {"heslo-pro-test-123"}, "kod": {code}})
	return r
}

func TestAdminFlow(t *testing.T) {
	e := newEnv(t)
	sec1, sec2 := setupModerators(t, e)
	user := e.client()
	id := user.publish("Výhrůžka testovací")
	tok := user.csrf(fmt.Sprintf("/nahlasit?p=%d", id))
	e.tick(3 * time.Second)
	user.post("/nahlasit", url.Values{"csrf": {tok}, "typ": {"post"}, "id": {fmt.Sprint(id)}, "kategorie": {"threat"}, "dobra_vira": {"1"}})

	anon := e.client()
	if r, _ := anon.get("/admin"); r.StatusCode != 303 || r.Header.Get("Location") != "/admin/login" {
		t.Fatal("admin not protected")
	}
	// wrong TOTP
	tok = anon.csrf("/admin/login")
	if r, _ := anon.post("/admin/login", url.Values{"csrf": {tok}, "jmeno": {"anna"}, "heslo": {"heslo-pro-test-123"}, "kod": {"000000"}}); r.StatusCode != 401 {
		t.Fatal("wrong totp accepted")
	}
	// unknown user gets the same answer
	if r, _ := anon.post("/admin/login", url.Values{"csrf": {tok}, "jmeno": {"nikdo"}, "heslo": {"x"}, "kod": {"000000"}}); r.StatusCode != 401 {
		t.Fatal("unknown user")
	}

	anna := e.client()
	if r := anna.login("anna", sec1); r.StatusCode != 303 {
		t.Fatalf("login %d", r.StatusCode)
	}
	u, _ := url.Parse(e.ts.URL + "/admin")
	var adminCk *http.Cookie
	for _, ck := range anna.c.Jar.Cookies(u) {
		if ck.Name == e.srv.adminCookie() {
			adminCk = ck
		}
	}
	if adminCk == nil {
		t.Fatal("no admin cookie")
	}
	_, body := anna.get("/admin")
	if !strings.Contains(body, "Výhrůžky") {
		t.Fatal("queue")
	}
	caseID := int64(1)
	_, body = anna.get(fmt.Sprintf("/admin/case/%d", caseID))
	if !strings.Contains(body, "Výhrůžka testovací") {
		t.Fatal("case page")
	}
	acsrf := csrfRe.FindStringSubmatch(body)[1]
	// missing admin CSRF
	if r, _ := anna.post(fmt.Sprintf("/admin/case/%d/rozhodnuti", caseID), url.Values{"rozhodnuti": {"remove"}, "pravidlo": {"P3"}, "oduvodneni": {"Výhrůžka."}}); r.StatusCode != 403 {
		t.Fatal("admin csrf")
	}
	// public form token is not valid for admin
	pub := anna.csrf("/")
	if r, _ := anna.post(fmt.Sprintf("/admin/case/%d/rozhodnuti", caseID), url.Values{"csrf": {pub}, "rozhodnuti": {"remove"}, "pravidlo": {"P3"}, "oduvodneni": {"Výhrůžka."}}); r.StatusCode != 403 {
		t.Fatal("public token accepted by admin")
	}
	if r, _ := anna.post(fmt.Sprintf("/admin/case/%d/rozhodnuti", caseID), url.Values{"csrf": {acsrf}, "rozhodnuti": {"remove"}, "pravidlo": {"P3"}, "oduvodneni": {"Výhrůžka konkrétní osobě."}}); r.StatusCode != 303 {
		t.Fatalf("decide %d", r.StatusCode)
	}
	_, body = user.get(fmt.Sprintf("/p/%d", id))
	if strings.Contains(body, "Výhrůžka testovací") || !strings.Contains(body, "Výhrůžka konkrétní osobě.") {
		t.Fatal("removal / statement of reasons")
	}
	// author appeals
	_, body = user.get(fmt.Sprintf("/pripad/%d", caseID))
	if !strings.Contains(body, "Požádat o přezkum") {
		t.Fatal("author cannot appeal")
	}
	tok = csrfRe.FindStringSubmatch(body)[1]
	e.tick(3 * time.Second)
	if r, _ := user.post(fmt.Sprintf("/pripad/%d/prezkum", caseID), url.Values{"csrf": {tok}, "text": {"Šlo o citaci z filmu, ne o výhrůžku."}}); r.StatusCode != 200 {
		t.Fatalf("appeal %d", r.StatusCode)
	}
	// stranger cannot appeal
	stranger := e.client()
	stranger.publish("cizinec")
	if _, body := stranger.get(fmt.Sprintf("/pripad/%d", caseID)); strings.Contains(body, "Požádat o přezkum") {
		t.Fatal("stranger sees appeal form")
	}
	tok = stranger.csrf("/")
	e.tick(3 * time.Second)
	if r, _ := stranger.post(fmt.Sprintf("/pripad/%d/prezkum", caseID), url.Values{"csrf": {tok}, "text": {"Chci také přezkum."}}); r.StatusCode != 403 {
		t.Fatal("stranger appealed")
	}
	// anna (moderator role, original decider) cannot decide the appeal
	_, body = anna.get(fmt.Sprintf("/admin/case/%d", caseID))
	acsrf = csrfRe.FindStringSubmatch(body)[1]
	if r, _ := anna.post(fmt.Sprintf("/admin/case/%d/prezkum", caseID), url.Values{"csrf": {acsrf}, "vysledek": {"reversed"}, "oduvodneni": {"sama sobě"}}); r.StatusCode != 403 {
		t.Fatal("separation of duties")
	}
	boris := e.client()
	if r := boris.login("boris", sec2); r.StatusCode != 303 {
		t.Fatal("boris login")
	}
	_, body = boris.get(fmt.Sprintf("/admin/case/%d", caseID))
	bcsrf := csrfRe.FindStringSubmatch(body)[1]
	if r, _ := boris.post(fmt.Sprintf("/admin/case/%d/prezkum", caseID), url.Values{"csrf": {bcsrf}, "vysledek": {"reversed"}, "oduvodneni": {"Zjevná citace."}}); r.StatusCode != 303 {
		t.Fatalf("appeal decision %d", r.StatusCode)
	}
	if _, body = user.get(fmt.Sprintf("/p/%d", id)); !strings.Contains(body, "Výhrůžka testovací") {
		t.Fatal("not restored")
	}
	// logout invalidates the session server-side
	boris.post("/admin/logout", url.Values{"csrf": {bcsrf}})
	stolen := e.client()
	stolen.c.Jar.SetCookies(u, []*http.Cookie{{Name: e.srv.adminCookie(), Value: "neplatny", Path: "/admin"}})
	if r, _ := stolen.get("/admin"); r.StatusCode != 303 {
		t.Fatal("invalid session accepted")
	}
	// admin pages are not cacheable
	r, _ := anna.get("/admin")
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("admin cacheable")
	}
}

func TestLoginBruteForce(t *testing.T) {
	e := newEnv(t)
	sec1, _ := setupModerators(t, e)
	c := e.client()
	for i := 0; i < store.MaxFailedLogins; i++ {
		tok := c.csrf("/admin/login")
		c.post("/admin/login", url.Values{"csrf": {tok}, "jmeno": {"anna"}, "heslo": {"spatne-heslo-xyz"}, "kod": {"000000"}})
	}
	// even correct credentials are refused while locked
	d := e.client()
	if r := d.login("anna", sec1); r.StatusCode != 401 {
		t.Fatalf("lockout not enforced: %d", r.StatusCode)
	}
}

var (
	labelForRe = regexp.MustCompile(`<label[^>]*for="([^"]+)"`)
	fieldRe    = regexp.MustCompile(`<(input|select|textarea)\b([^>]*)>`)
	idRe       = regexp.MustCompile(`\bid="([^"]+)"`)
	typeRe     = regexp.MustCompile(`\btype="(hidden|radio|checkbox)"`)
)

// Static accessibility checks on every public page: language, exactly one
// h1, labelled form fields, no inline JS handlers, forms usable without JS.
func TestAccessibilityAndNoJS(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	id := c.publish("Přístupnost")
	pages := []string{"/", "/napsat", fmt.Sprintf("/p/%d", id), "/hledat?q=pristupnost", fmt.Sprintf("/nahlasit?p=%d", id),
		"/pravidla", "/soukromi", "/algoritmus", "/transparentnost", "/admin/login", "/neexistuje"}
	for _, p := range pages {
		_, body := c.get(p)
		if !strings.Contains(body, `<html lang="cs">`) {
			t.Errorf("%s: missing lang", p)
		}
		if n := strings.Count(body, "<h1"); n != 1 {
			t.Errorf("%s: %d h1", p, n)
		}
		if regexp.MustCompile(`\son[a-z]+=`).MatchString(body) {
			t.Errorf("%s: inline event handler", p)
		}
		labels := map[string]bool{}
		for _, m := range labelForRe.FindAllStringSubmatch(body, -1) {
			labels[m[1]] = true
		}
		for _, m := range fieldRe.FindAllStringSubmatch(body, -1) {
			attrs := m[2]
			if typeRe.MatchString(attrs) || strings.Contains(attrs, `name="web"`) {
				continue // hidden, radio/checkbox wrapped in label, honeypot
			}
			idm := idRe.FindStringSubmatch(attrs)
			if idm == nil || !labels[idm[1]] {
				t.Errorf("%s: unlabelled field %s", p, m[0])
			}
		}
		for _, f := range regexp.MustCompile(`<form\b[^>]*>`).FindAllString(body, -1) {
			if !strings.Contains(f, "action=") || !strings.Contains(f, "method=") {
				t.Errorf("%s: form without action/method (needs JS?): %s", p, f)
			}
		}
		if !strings.Contains(body, `name="viewport"`) {
			t.Errorf("%s: no viewport meta (responsive)", p)
		}
	}
}

// Performance budget: HTML + CSS + JS of the start page under 50 kB gzipped.
func TestPerformanceBudget(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 30; i++ {
		c2 := e.client()
		c2.publish(fmt.Sprintf("Příspěvek číslo %d s nějakým běžně dlouhým textem, aby stránka odpovídala realitě. https://example.org/%d", i, i))
	}
	total := 0
	for _, p := range []string{"/", "/static/style.css?v=" + e.srv.assetVer, "/static/app.js?v=" + e.srv.assetVer} {
		req, _ := http.NewRequest("GET", e.ts.URL+p, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.Header.Get("Content-Encoding") != "gzip" {
			t.Fatalf("%s not compressed", p)
		}
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(zr)
		t.Logf("%s: %d B gzip (%d B raw)", p, len(b), len(raw))
		total += len(b)
	}
	t.Logf("total: %d B", total)
	if total > 50*1024 {
		t.Fatalf("budget exceeded: %d B", total)
	}
}

func TestStaticAssetsAndPWA(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	r, body := c.get("/manifest.webmanifest")
	if r.StatusCode != 200 || !strings.Contains(body, `"display": "standalone"`) {
		t.Fatal("manifest")
	}
	r, body = c.get("/sw.js")
	if r.StatusCode != 200 || strings.Contains(body, "__VERSION__") || r.Header.Get("Cache-Control") != "no-cache" {
		t.Fatal("service worker")
	}
	r, _ = c.get("/static/app.js?v=" + e.srv.assetVer)
	if !strings.Contains(r.Header.Get("Cache-Control"), "immutable") {
		t.Fatal("asset caching")
	}
	for _, p := range []string{"/static/icon-192.png", "/static/icon-512.png", "/apple-touch-icon.png", "/favicon.ico", "/robots.txt"} {
		if r, _ := c.get(p); r.StatusCode != 200 {
			t.Fatalf("%s %d", p, r.StatusCode)
		}
	}
	if r, _ := c.get("/static/../../go.mod"); r.StatusCode == 200 {
		t.Fatal("path traversal")
	}
}

func TestRenderBody(t *testing.T) {
	cases := map[string]string{
		"a <b> c":                     "a &lt;b&gt; c",
		"viz https://x.cz/a?b=1&c=2.": `viz <a href="https://x.cz/a?b=1&amp;c=2" rel="nofollow ugc noopener noreferrer">https://x.cz/a?b=1&amp;c=2</a>.`,
		"řádek\nřádek":                "řádek<br>řádek",
	}
	for in, want := range cases {
		if got := string(renderBody(in)); got != want {
			t.Errorf("%q:\n got %s\nwant %s", in, got, want)
		}
	}
}

// Regression (pentest #1, review L2): a TOTP code works only once.
func TestTOTPSingleUse(t *testing.T) {
	e := newEnv(t)
	sec1, _ := setupModerators(t, e)
	if r := e.client().login("anna", sec1); r.StatusCode != 303 {
		t.Fatal("first login")
	}
	if r := e.client().login("anna", sec1); r.StatusCode != 401 {
		t.Fatalf("replayed TOTP accepted: %d", r.StatusCode)
	}
	e.tick(30 * time.Second)
	if r := e.client().login("anna", sec1); r.StatusCode != 303 {
		t.Fatal("next step's code rejected")
	}
}
