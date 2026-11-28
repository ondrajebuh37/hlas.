package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hlas-cz/hlas/internal/locale"
)

// An IP sending more than BanThreshold requests a minute is refused for
// BanDuration, even after the minute is over; then it is allowed again.
func TestFloodBan(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	for i := 0; i < BanThreshold; i++ {
		resp, _ := c.get("/healthz")
		if resp.StatusCode != 200 {
			t.Fatalf("request %d refused early: %d", i, resp.StatusCode)
		}
	}
	resp, _ := c.get("/")
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("flood not stopped: %d", resp.StatusCode)
	}
	if ra := resp.Header.Get("Retry-After"); ra == "" || ra == "60" {
		t.Fatalf("Retry-After should reflect the 10 min ban, got %q", ra)
	}
	e.tick(2 * time.Minute) // window over, ban still active
	if resp, _ := c.get("/"); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatal("ban lifted too early")
	}
	e.tick(BanDuration)
	if resp, _ := c.get("/"); resp.StatusCode != 200 {
		t.Fatalf("ban not lifted: %d", resp.StatusCode)
	}
}

func TestCountries(t *testing.T) {
	e := newEnv(t)
	e.srv.cfg.Countries = locale.NewSet("CZ,GB")
	cz := e.client()
	cz.publish("Příspěvek v Česku #test")

	// browser language picks the space; brand and language follow
	req, _ := http.NewRequest("GET", e.ts.URL+"/", nil)
	req.Header.Set("Accept-Language", "en-GB,en;q=0.9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b := readAll(resp)
	if !strings.Contains(b, `lang="en"`) || !strings.Contains(b, "vote<span>.</span>") || strings.Contains(b, "Příspěvek v Česku") {
		t.Fatal("GB space not separate")
	}

	// explicit choice via POST /zeme (GET cannot switch)
	gb := e.client()
	tok := gb.csrf("/zeme")
	if r, _ := gb.post("/zeme", url.Values{"csrf": {tok}, "zeme": {"GB"}}); r.StatusCode != 303 {
		t.Fatalf("set country %d", r.StatusCode)
	}
	if _, body := gb.get("/"); !strings.Contains(body, "Everyone has a voice.") {
		t.Fatal("choice not applied")
	}
	id := gb.publish("A post in the UK space")
	if _, body := cz.get("/"); strings.Contains(body, "UK space") {
		t.Fatal("GB post leaked into CZ feed")
	}
	// a shared link renders in the post's own brand, whatever the reader's country
	if _, body := cz.get(fmt.Sprintf("/p/%d", id)); !strings.Contains(body, "vote<span>.</span>") {
		t.Fatal("post page not in its own brand")
	}
	// countries that are not live cannot be chosen
	tok = gb.csrf("/zeme")
	if r, _ := gb.post("/zeme", url.Values{"csrf": {tok}, "zeme": {"DE"}}); r.StatusCode != 400 {
		t.Fatal("disabled country accepted")
	}
	if _, body := gb.get("/zeme"); !strings.Contains(body, "wahl.") || !strings.Contains(body, "coming soon") {
		t.Fatal("country list")
	}
}

func TestTranslationsComplete(t *testing.T) {
	for key := range messages["cs"] {
		if _, ok := messages["en"][key]; !ok {
			t.Errorf("en missing %q", key)
		}
	}
	for key := range messages["en"] {
		if _, ok := messages["cs"][key]; !ok {
			t.Errorf("cs missing %q", key)
		}
	}
	for _, c := range locale.All {
		if tr(c.Lang, "slogan") == "slogan" {
			t.Errorf("%s: no slogan", c.Code)
		}
	}
	if tr("sk", "compose.title") != messages["cs"]["compose.title"] {
		t.Error("sk should fall back to cs")
	}
	if tr("de", "share") != "Share" {
		t.Error("de should fall back to en")
	}
}

func TestHashtagsAndTrendingBar(t *testing.T) {
	e := newEnv(t)
	for _, txt := range []string{"Názor k #ANO", "Jiný k #ano a #ODS", "Třetí #ODS"} {
		e.client().publish(txt)
	}
	c := e.client()
	_, body := c.get("/")
	if !strings.Contains(body, `href="/?tag=ano"`) || !strings.Contains(body, `class="chips"`) {
		t.Fatal("trending bar / tag links missing")
	}
	_, body = c.get("/?tag=ods")
	if strings.Count(body, `class="post`) != 2 || !strings.Contains(body, `<h1 class="title">#ODS</h1>`) {
		t.Fatal("tag feed")
	}
	// hostile tag parameter
	for _, q := range []string{"<script>", "' OR 1=1", strings.Repeat("a", 500)} {
		if r, b := c.get("/?tag=" + url.QueryEscape(q)); r.StatusCode != 200 || strings.Contains(b, "<script>") {
			t.Fatalf("tag %q", q)
		}
	}
}

func TestKeysetPagerLinks(t *testing.T) {
	e := newEnv(t)
	e.srv.limits.rules = map[string]rule{} // this test is about paging, not limits
	for i := 0; i < perPage+2; i++ {
		e.client().publish(fmt.Sprintf("Příspěvek %d", i))
		e.tick(time.Second)
	}
	c := e.client()
	_, body := c.get("/")
	i := strings.Index(body, `rel="next"`)
	if i < 0 {
		t.Fatal("no next link")
	}
	href := body[strings.LastIndex(body[:i], `href="`)+6 : i-2]
	href = strings.ReplaceAll(href, "&amp;", "&")
	if !strings.Contains(href, "po=c") {
		t.Fatalf("not a keyset link: %s", href)
	}
	_, body = c.get(href)
	if strings.Count(body, `class="post`) != 2 || !strings.Contains(body, "Příspěvek 0") {
		t.Fatal("second page wrong")
	}
}

func readAll(r *http.Response) string {
	defer r.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := r.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			return b.String()
		}
	}
}

func TestAnonymousPageCache(t *testing.T) {
	e := newEnv(t)
	anon := e.client()
	_, first := anon.get("/")
	_, second := anon.get("/")
	if first != second {
		t.Fatal("anonymous feed not served from cache")
	}
	// a new post invalidates immediately, even within the TTL
	author := e.client()
	id := author.publish("Čerstvý příspěvek")
	if _, b := anon.get("/"); !strings.Contains(b, "Čerstvý příspěvek") {
		t.Fatal("cache not invalidated by new post")
	}
	// readers with a cookie are never served the shared page: own vote shows at once
	author.vote(id, "1", false)
	if _, b := author.get("/"); !strings.Contains(b, `aria-pressed="true"`) {
		t.Fatal("own vote missing")
	}
	// cached response is gzip when accepted, plain otherwise
	req, _ := http.NewRequest("GET", e.ts.URL+"/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "gzip" || resp.Header.Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("headers %v", resp.Header)
	}
}

// Regression (review M2): junk query parameters must not create cache entries.
func TestPageCacheIgnoresJunkParams(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	for i := 0; i < 50; i++ {
		c.get(fmt.Sprintf("/?x=%d", i))
	}
	c.get("/")
	c.get("/?razeni=relevantni")
	e.srv.pages.mu.Lock()
	n := len(e.srv.pages.m)
	e.srv.pages.mu.Unlock()
	if n != 2 {
		t.Fatalf("cache entries %d, want 2", n)
	}
}
