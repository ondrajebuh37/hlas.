package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hlas-cz/hlas/internal/locale"
	"github.com/hlas-cz/hlas/internal/mod"
	"github.com/hlas-cz/hlas/internal/rank"
	"github.com/hlas-cz/hlas/internal/store"
)

const perPage = 30

// Limits on user input.
const (
	maxPostRunes    = 1000
	maxCommentRunes = 2000
	maxNickRunes    = 30
	maxURLLen       = 500
	maxLinksInBody  = 3
	maxNoteRunes    = 1000
)

type feedData struct {
	Posts    []PostView
	Sort     string
	Tag      string
	TagLabel string
	Trending []store.TrendTag
	Next     string // href of the next page, "" at the end
	First    bool   // first page (no cursor)
	Query    string
	Back     string
}

func pageParam(r *http.Request) int {
	p, _ := strconv.Atoi(r.URL.Query().Get("strana"))
	if p < 1 || p > store.MaxPage+1 {
		p = 1
	}
	return p
}

// feedURL builds a feed link with only the parameters that are set.
func feedURL(sort, tag, cursor string, page int) string {
	v := url.Values{}
	if sort != "" && sort != store.SortNew {
		v.Set("razeni", sort)
	}
	if tag != "" {
		v.Set("tag", tag)
	}
	if cursor != "" {
		v.Set("po", cursor)
	}
	if page > 1 {
		v.Set("strana", strconv.Itoa(page))
	}
	if len(v) == 0 {
		return "/"
	}
	return "/?" + v.Encode()
}

func (s *Server) handleFeed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c, src := s.country(r)
	sort := q.Get("razeni")
	if !store.ValidSort(sort) {
		sort = store.SortNew
	}
	tag := store.NormalizeTag(q.Get("tag"))
	page := pageParam(r)
	cursor := q.Get("po")
	// Readers without a cookie get a shared pre-rendered first page. Only
	// canonical first-page URLs (validated sort and tag, nothing else) are
	// cached, so junk parameters cannot multiply cache entries.
	canonical := feedURL(sort, tag, "", 0)
	anon := s.readToken(r) == nil && cursor == "" && page == 1 && r.URL.RequestURI() == canonical
	key := c.Code + "|" + canonical
	now, gen := s.now(), s.st.FeedGen()
	if anon {
		if p, ok := s.pages.get(key, now, gen); ok {
			p.write(w, r)
			return
		}
	}
	f, err := s.st.ListPosts(store.ListQuery{Country: c.Code, Tag: tag, Sort: sort, Cursor: cursor, Page: page - 1, PerPage: perPage})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	trend, err := s.st.Trending(c.Code)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := feedData{Sort: sort, Tag: tag, Trending: trend, Back: r.URL.RequestURI(), Posts: s.views(r, f.Posts), First: cursor == "" && page == 1}
	if tag != "" {
		d.TagLabel = s.st.TagLabel(tag)
	}
	if f.Next != "" {
		if store.IsTopSort(sort) {
			d.Next = feedURL(sort, tag, "", page+1)
		} else {
			d.Next = feedURL(sort, tag, f.Next, 0)
		}
	}
	title := c.Brand + ". – " + tr(c.Lang, "slogan")
	if tag != "" {
		title = "#" + d.TagLabel + " – " + c.Brand + "."
	}
	pg := Page{Title: title, Desc: tr(c.Lang, "slogan"), Home: d.First && tag == "", Country: c, Source: src, Data: d}
	if !anon {
		s.render(w, r, 200, "feed", pg)
		return
	}
	raw, err := s.renderHTML(r, "feed", &pg)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p := newCachedPage(raw, now, gen, false)
	s.pages.put(key, p)
	p.write(w, r)
}

// views converts posts and attaches the reader's own votes (one query).
func (s *Server) views(r *http.Request, posts []*store.Post) []PostView {
	my := map[int64]int{}
	if t := s.readToken(r); t != nil && len(posts) > 0 {
		keys := make(map[int64][]byte, len(posts))
		for _, p := range posts {
			keys[p.ID] = s.voterKey(t, p.ID)
		}
		my, _ = s.st.MyVotes(keys)
	}
	out := make([]PostView, len(posts))
	for i, p := range posts {
		out[i] = viewPost(p, my[p.ID])
	}
	return out
}

// country resolves the national space for a request (see package locale).
func (s *Server) country(r *http.Request) (locale.Country, locale.Source) {
	return s.cfg.Countries.Resolve(r, s.cfg.GeoHeader)
}

func (s *Server) handleCountries(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, 200, "countries", Page{Title: "Země – hlas.", Data: s.cfg.Countries})
}

// handleSetCountry stores an explicit choice. POST so that third-party
// pages cannot switch a visitor's country with a link or image.
func (s *Server) handleSetCountry(w http.ResponseWriter, r *http.Request) {
	if s.checkForm(r, false) != formOK {
		s.errorPage(w, r, http.StatusForbidden, "Neplatný formulář.")
		return
	}
	c, ok := locale.ByCode(r.PostFormValue("zeme"))
	if !ok || !s.cfg.Countries.Enabled(c.Code) {
		s.errorPage(w, r, http.StatusBadRequest, "Tato země zatím není spuštěna.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: locale.CookieName, Value: c.Code, Path: "/", MaxAge: 400 * 24 * 3600,
		HttpOnly: true, Secure: s.cfg.Production, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleCompose(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, 200, "compose", Page{Title: "Napsat – hlas.", Data: composeData{}})
}

type composeData struct {
	Error, Text, URL, Nick string
}

// cleanText removes control characters (except newlines), normalises line
// endings and collapses long runs of blank lines.
func cleanText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		// Bidi controls (U+202A–E, U+2066–9, LRM/RLM) can visually reorder
		// text, e.g. disguise a link; zero-width ones hide content.
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u200b' || r == '\ufeff' {
			return -1
		}
		return r
	}, s)
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}

var reservedNicks = []string{"admin", "moderator", "moderátor", "hlas", "provozovatel", "správce", "spravce", "system", "systém"}

func cleanNick(n string) (string, error) {
	n = strings.Join(strings.Fields(cleanText(n)), " ")
	if n == "" {
		return "", nil
	}
	if utf8.RuneCountInString(n) > maxNickRunes {
		return "", fmt.Errorf("Přezdívka může mít nejvýše %d znaků.", maxNickRunes)
	}
	for _, r := range n {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" ._-", r)) {
			return "", errors.New("Přezdívka smí obsahovat jen písmena, číslice, mezeru, tečku, podtržítko a pomlčku.")
		}
	}
	low := strings.ToLower(n)
	for _, x := range reservedNicks {
		if strings.Contains(low, x) {
			return "", errors.New("Tuto přezdívku nelze použít, protože by mohla působit jako oficiální účet.")
		}
	}
	return n, nil
}

func cleanURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > maxURLLen {
		return "", errors.New("Odkaz je příliš dlouhý.")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || !strings.Contains(u.Hostname(), ".") {
		return "", errors.New("Odkaz musí být platná adresa začínající http:// nebo https://.")
	}
	return u.String(), nil
}

func (s *Server) handleCreatePost(w http.ResponseWriter, r *http.Request) {
	d := composeData{Text: r.PostFormValue("text"), URL: r.PostFormValue("odkaz"), Nick: r.PostFormValue("prezdivka")}
	fail := func(status int, msg string) {
		d.Error = msg
		s.render(w, r, status, "compose", Page{Title: "Napsat – hlas.", NoIndex: true, Data: d})
	}
	switch s.checkForm(r, true) {
	case formBad:
		fail(http.StatusForbidden, "Formulář vypršel nebo nepochází z tohoto webu. Zkuste to prosím znovu.")
		return
	case formTooFast:
		fail(http.StatusBadRequest, "Odesláno příliš rychle. Zkontrolujte text a odešlete znovu.")
		return
	}
	if !s.allowIP(r, "post") {
		fail(http.StatusTooManyRequests, "Z vaší sítě přišlo příliš mnoho příspěvků. Zkuste to za několik minut.")
		return
	}
	text := cleanText(d.Text)
	n := utf8.RuneCountInString(text)
	if n < 3 {
		fail(http.StatusBadRequest, "Příspěvek musí mít alespoň 3 znaky.")
		return
	}
	if n > maxPostRunes {
		fail(http.StatusBadRequest, fmt.Sprintf("Příspěvek může mít nejvýše %d znaků (máte %d).", maxPostRunes, n))
		return
	}
	if len(urlRe.FindAllString(text, -1)) > maxLinksInBody {
		fail(http.StatusBadRequest, "Příspěvek obsahuje příliš mnoho odkazů.")
		return
	}
	link, err := cleanURL(d.URL)
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	nick, err := cleanNick(d.Nick)
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	t, ok := s.ensureToken(w, r)
	if !ok || !s.limits.allow("post-t", string(t.raw)) {
		fail(http.StatusTooManyRequests, "Publikujete příliš rychle. Zkuste to za několik minut.")
		return
	}
	nonce := newNonce()
	c, _ := s.country(r)
	day := s.now().UTC().Format("2006-01-02")
	trendKeys := map[string][]byte{}
	for _, tg := range store.ExtractTags(text) {
		trendKeys[tg.Key] = s.key("trend", t, tg.Key+"|"+day)
	}
	id, err := s.st.CreatePost(store.NewPost{
		TrendKeys: trendKeys,
		Country:   c.Code, Nickname: nick, Tripcode: s.tripcode(t, nick), Body: text, URL: link,
		AuthorKey: s.authorKey(t, nonce), Nonce: nonce,
	})
	if errors.Is(err, store.ErrDuplicate) {
		fail(http.StatusConflict, "Stejný příspěvek už byl během posledních 24 hodin publikován.")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/p/%d", id), http.StatusSeeOther)
}

type postData struct {
	Post      PostView
	Comments  []commentView
	Own       bool
	Case      *store.Case
	CanAppeal bool
	Error     string
	Back      string
}

type commentView struct {
	*store.Comment
	Own bool
}

func idParam(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) handlePost(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		s.handleNotFound(w, r)
		return
	}
	s.showPost(w, r, id, 200, "")
}

func (s *Server) showPost(w http.ResponseWriter, r *http.Request, id int64, status int, errMsg string) {
	p, err := s.st.GetPost(id)
	if errors.Is(err, store.ErrNotFound) {
		s.handleNotFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	t := s.readToken(r)
	d := postData{Post: s.views(r, []*store.Post{p})[0], Own: p.Status == "visible" && s.isAuthor(t, p.Nonce, p.AuthorKey), Error: errMsg, Back: fmt.Sprintf("/p/%d", id)}
	if p.Status == "removed" {
		if c, err := s.st.LatestDecidedCase("post", id); err == nil {
			d.Case = c
			d.CanAppeal = c.Status == "decided" && c.AppealAt.IsZero() && s.isAuthor(t, p.Nonce, p.AuthorKey)
		}
	}
	cs, err := s.st.ListComments(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, c := range cs {
		d.Comments = append(d.Comments, commentView{c, c.Status == "visible" && s.isAuthor(t, c.Nonce, c.AuthorKey)})
	}
	title := "Příspěvek – hlas."
	desc := ""
	if p.Status == "visible" {
		desc = p.Body
		if utf8.RuneCountInString(desc) > 160 {
			desc = string([]rune(desc)[:157]) + "…"
		}
		title = firstWords(p.Body, 8)
	}
	pg := Page{Title: title, Desc: desc, NoIndex: p.Status != "visible" || p.IsTest, Data: d}
	if c, ok := locale.ByCode(p.Country); ok {
		pg.Country = c // shared links render in the post's own brand
	}
	s.render(w, r, status, "post", pg)
}

func firstWords(s string, n int) string {
	f := strings.Fields(s)
	if len(f) > n {
		return strings.Join(f[:n], " ") + "…"
	}
	return strings.Join(f, " ")
}

// safeBack accepts only local paths so the redirect cannot be abused as an
// open redirect.
func safeBack(v, fallback string) string {
	if v == "" || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.HasPrefix(v, "/\\") || strings.ContainsAny(v, "\r\n") {
		return fallback
	}
	return v
}

func (s *Server) handleVote(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		s.handleNotFound(w, r)
		return
	}
	if s.checkForm(r, false) != formOK {
		s.errorPage(w, r, http.StatusForbidden, "Neplatný formulář. Obnovte stránku a zkuste to znovu.")
		return
	}
	v, err := strconv.Atoi(r.PostFormValue("v"))
	if err != nil || (v != 1 && v != -1 && v != 0) {
		s.errorPage(w, r, http.StatusBadRequest, "Neplatný hlas.")
		return
	}
	if !s.allowIP(r, "vote") {
		s.errorPage(w, r, http.StatusTooManyRequests, "Příliš mnoho hlasů z vaší sítě. Zkuste to za chvíli.")
		return
	}
	t, ok := s.ensureToken(w, r)
	if !ok || !s.limits.allow("vote-t", string(t.raw)) {
		s.errorPage(w, r, http.StatusTooManyRequests, "Hlasujete příliš rychle. Zkuste to za chvíli.")
		return
	}
	// Pressing the same button again removes the vote.
	res, err := s.st.ToggleVote(id, s.voterKey(t, id), v, t.age(s.now()) >= rank.RevealMinAge)
	if errors.Is(err, store.ErrNotFound) {
		s.handleNotFound(w, r)
		return
	}
	if errors.Is(err, store.ErrState) {
		s.errorPage(w, r, http.StatusConflict, "U tohoto příspěvku již nelze hlasovat.")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if wantsJSON(r) {
		out := map[string]any{"my": res.My, "public": res.Public}
		if res.Public {
			out["score"], out["up"], out["down"] = res.Score, res.Up, res.Down
		}
		writeJSON(w, 200, out)
		return
	}
	back := safeBack(r.PostFormValue("zpet"), fmt.Sprintf("/p/%d", id))
	http.Redirect(w, r, back+fmt.Sprintf("#p%d", id), http.StatusSeeOther)
}

func (s *Server) handleComment(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		s.handleNotFound(w, r)
		return
	}
	switch s.checkForm(r, true) {
	case formBad:
		s.showPost(w, r, id, http.StatusForbidden, "Formulář vypršel. Zkuste to prosím znovu.")
		return
	case formTooFast:
		s.showPost(w, r, id, http.StatusBadRequest, "Odesláno příliš rychle. Odešlete prosím znovu.")
		return
	}
	text := cleanText(r.PostFormValue("text"))
	if n := utf8.RuneCountInString(text); n < 1 || n > maxCommentRunes {
		s.showPost(w, r, id, http.StatusBadRequest, fmt.Sprintf("Komentář musí mít 1 až %d znaků.", maxCommentRunes))
		return
	}
	if len(urlRe.FindAllString(text, -1)) > maxLinksInBody {
		s.showPost(w, r, id, http.StatusBadRequest, "Komentář obsahuje příliš mnoho odkazů.")
		return
	}
	nick, err := cleanNick(r.PostFormValue("prezdivka"))
	if err != nil {
		s.showPost(w, r, id, http.StatusBadRequest, err.Error())
		return
	}
	if !s.allowIP(r, "comment") {
		s.showPost(w, r, id, http.StatusTooManyRequests, "Příliš mnoho komentářů z vaší sítě. Zkuste to za chvíli.")
		return
	}
	t, ok := s.ensureToken(w, r)
	if !ok || !s.limits.allow("comment-t", string(t.raw)) {
		s.showPost(w, r, id, http.StatusTooManyRequests, "Komentujete příliš rychle. Zkuste to za chvíli.")
		return
	}
	nonce := newNonce()
	cid, err := s.st.AddComment(store.NewComment{PostID: id, Nickname: nick, Tripcode: s.tripcode(t, nick), Body: text, AuthorKey: s.authorKey(t, nonce), Nonce: nonce})
	if errors.Is(err, store.ErrNotFound) {
		s.handleNotFound(w, r)
		return
	}
	if errors.Is(err, store.ErrState) {
		s.showPost(w, r, id, http.StatusConflict, "K tomuto příspěvku již nelze komentovat.")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/p/%d#k%d", id, cid), http.StatusSeeOther)
}

func (s *Server) handleDeletePost(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok || s.checkForm(r, false) != formOK {
		s.errorPage(w, r, http.StatusForbidden, "Neplatný požadavek.")
		return
	}
	p, err := s.st.GetPost(id)
	if err != nil || !s.isAuthor(s.readToken(r), p.Nonce, p.AuthorKey) {
		s.errorPage(w, r, http.StatusForbidden, "Smazat lze jen vlastní příspěvek z prohlížeče, ve kterém byl napsán.")
		return
	}
	if err := s.st.DeleteOwnPost(id); err != nil {
		s.errorPage(w, r, http.StatusConflict, "Příspěvek nelze smazat.")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/p/%d", id), http.StatusSeeOther)
}

func (s *Server) handleDeleteComment(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok || s.checkForm(r, false) != formOK {
		s.errorPage(w, r, http.StatusForbidden, "Neplatný požadavek.")
		return
	}
	c, err := s.st.GetComment(id)
	if err != nil || !s.isAuthor(s.readToken(r), c.Nonce, c.AuthorKey) {
		s.errorPage(w, r, http.StatusForbidden, "Smazat lze jen vlastní komentář z prohlížeče, ve kterém byl napsán.")
		return
	}
	if err := s.st.DeleteOwnComment(id); err != nil {
		s.errorPage(w, r, http.StatusConflict, "Komentář nelze smazat.")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/p/%d#komentare", c.PostID), http.StatusSeeOther)
}

type reportData struct {
	Type     string // post | comment
	ID       int64
	Text     string
	PostID   int64
	Error    string
	Category string
	Note     string
	Contact  string
}

func (s *Server) reportTarget(typ string, id int64) (text string, postID int64, ok bool) {
	if typ == "comment" {
		c, err := s.st.GetComment(id)
		if err != nil || c.Status != "visible" {
			return "", 0, false
		}
		return c.Body, c.PostID, true
	}
	p, err := s.st.GetPost(id)
	if err != nil || p.Status != "visible" {
		return "", 0, false
	}
	return p.Body, p.ID, true
}

func (s *Server) handleReportForm(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := reportData{Type: "post"}
	raw := q.Get("p")
	if raw == "" {
		d.Type, raw = "comment", q.Get("k")
	}
	d.ID, _ = strconv.ParseInt(raw, 10, 64)
	var ok bool
	d.Text, d.PostID, ok = s.reportTarget(d.Type, d.ID)
	if !ok {
		s.errorPage(w, r, http.StatusNotFound, "Obsah k nahlášení nebyl nalezen nebo již není zveřejněn.")
		return
	}
	s.render(w, r, 200, "report", Page{Title: "Nahlásit – hlas.", NoIndex: true, Data: d})
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	d := reportData{Type: r.PostFormValue("typ"), Category: r.PostFormValue("kategorie"), Note: r.PostFormValue("poznamka"), Contact: r.PostFormValue("kontakt")}
	d.ID, _ = strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if d.Type != "comment" {
		d.Type = "post"
	}
	var ok bool
	d.Text, d.PostID, ok = s.reportTarget(d.Type, d.ID)
	if !ok {
		s.errorPage(w, r, http.StatusNotFound, "Obsah k nahlášení nebyl nalezen nebo již není zveřejněn.")
		return
	}
	fail := func(status int, msg string) {
		d.Error = msg
		s.render(w, r, status, "report", Page{Title: "Nahlásit – hlas.", NoIndex: true, Data: d})
	}
	switch s.checkForm(r, true) {
	case formBad:
		fail(http.StatusForbidden, "Formulář vypršel. Zkuste to prosím znovu.")
		return
	case formTooFast:
		fail(http.StatusBadRequest, "Odesláno příliš rychle. Odešlete prosím znovu.")
		return
	}
	if _, ok := mod.CategoryByID(d.Category); !ok {
		fail(http.StatusBadRequest, "Vyberte důvod nahlášení.")
		return
	}
	note := cleanText(d.Note)
	if utf8.RuneCountInString(note) > maxNoteRunes {
		fail(http.StatusBadRequest, "Odůvodnění je příliš dlouhé.")
		return
	}
	if d.Category == "illegal" && utf8.RuneCountInString(note) < 10 {
		fail(http.StatusBadRequest, "U jiného nezákonného obsahu prosím stručně vysvětlete, proč jej považujete za nezákonný.")
		return
	}
	contact := strings.TrimSpace(d.Contact)
	if len(contact) > 200 {
		fail(http.StatusBadRequest, "Kontakt je příliš dlouhý.")
		return
	}
	if r.PostFormValue("dobra_vira") != "1" {
		fail(http.StatusBadRequest, "Potvrďte prosím, že hlášení podáváte v dobré víře.")
		return
	}
	if !s.allowIP(r, "report") {
		fail(http.StatusTooManyRequests, "Příliš mnoho hlášení z vaší sítě. Zkuste to později.")
		return
	}
	t, ok := s.ensureToken(w, r)
	if !ok || !s.limits.allow("report-t", string(t.raw)) {
		fail(http.StatusTooManyRequests, "Odeslali jste příliš mnoho hlášení. Zkuste to později.")
		return
	}
	target := fmt.Sprintf("%s:%d", d.Type, d.ID)
	out, err := s.st.Report(store.NewReport{
		TargetType: d.Type, TargetID: d.ID, Category: d.Category, Note: note,
		ReporterKey: s.reporterKey(t, target), ReporterTier: mod.AgeTier(t.age(s.now())), Contact: contact,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if out.Severe && !out.Duplicate && s.mailer.Enabled() {
		go func(id int64, cat string) {
			if ok, err := s.st.MarkNotified(id); err == nil && ok {
				if err := s.mailer.Notify(id, cat); err != nil {
					s.log.Warn("mail", "case", id, "err", err)
				}
			}
		}(out.CaseID, d.Category)
	}
	s.render(w, r, 200, "reported", Page{Title: "Hlášení přijato – hlas.", NoIndex: true, Data: out})
}

type caseData struct {
	Case      *store.Case
	PostID    int64
	CanAppeal bool
	Error     string
	Done      bool
}

// handleCasePublic shows the decision and reasons for a case (no reporter
// data, no notes). Reporters and the author may request review here.
func (s *Server) handleCasePublic(w http.ResponseWriter, r *http.Request) {
	s.showCase(w, r, 200, "", false)
}

func (s *Server) showCase(w http.ResponseWriter, r *http.Request, status int, errMsg string, done bool) {
	id, ok := idParam(r)
	if !ok {
		s.handleNotFound(w, r)
		return
	}
	c, err := s.st.GetCase(id)
	if err != nil {
		s.handleNotFound(w, r)
		return
	}
	d := caseData{Case: c, Error: errMsg, Done: done}
	_, _, d.PostID, _ = s.st.TargetText(c.TargetType, c.TargetID)
	d.CanAppeal = c.Status == "decided" && c.AppealAt.IsZero() && s.mayAppeal(r, c)
	s.render(w, r, status, "case", Page{Title: fmt.Sprintf("Případ #%d – hlas.", c.ID), NoIndex: true, Data: d})
}

// mayAppeal: the author of the content or anyone who reported it.
func (s *Server) mayAppeal(r *http.Request, c *store.Case) bool {
	t := s.readToken(r)
	if t == nil {
		return false
	}
	if ok, _ := s.st.ReporterKeyInCase(c.ID, s.reporterKey(t, fmt.Sprintf("%s:%d", c.TargetType, c.TargetID))); ok {
		return true
	}
	if c.TargetType == "post" {
		if p, err := s.st.GetPost(c.TargetID); err == nil {
			return s.isAuthor(t, p.Nonce, p.AuthorKey)
		}
	} else if cm, err := s.st.GetComment(c.TargetID); err == nil {
		return s.isAuthor(t, cm.Nonce, cm.AuthorKey)
	}
	return false
}

func (s *Server) handleAppeal(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		s.handleNotFound(w, r)
		return
	}
	if s.checkForm(r, true) != formOK {
		s.showCase(w, r, http.StatusForbidden, "Formulář vypršel. Zkuste to prosím znovu.", false)
		return
	}
	if !s.allowIP(r, "appeal") {
		s.showCase(w, r, http.StatusTooManyRequests, "Příliš mnoho žádostí. Zkuste to později.", false)
		return
	}
	c, err := s.st.GetCase(id)
	if err != nil || !s.mayAppeal(r, c) {
		s.showCase(w, r, http.StatusForbidden, "O přezkum může požádat autor obsahu nebo oznamovatel z prohlížeče, ze kterého obsah vložil nebo nahlásil.", false)
		return
	}
	text := cleanText(r.PostFormValue("text"))
	if n := utf8.RuneCountInString(text); n < 10 || n > 2000 {
		s.showCase(w, r, http.StatusBadRequest, "Zdůvodnění musí mít 10 až 2000 znaků.", false)
		return
	}
	if err := s.st.Appeal(id, text); err != nil {
		s.showCase(w, r, http.StatusConflict, "O přezkum tohoto rozhodnutí již nelze požádat.", false)
		return
	}
	s.showCase(w, r, 200, "", true)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > 100 {
		q = string([]rune(q)[:100])
	}
	page := pageParam(r)
	d := feedData{Query: q, Back: r.URL.RequestURI()}
	if q != "" {
		if !s.allowIP(r, "search") {
			s.errorPage(w, r, http.StatusTooManyRequests, "Příliš mnoho vyhledávání. Zkuste to za chvíli.")
			return
		}
		c, _ := s.country(r)
		posts, more, err := s.st.Search(c.Code, q, page-1, perPage)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		d.Posts = s.views(r, posts)
		if more {
			d.Next = "/hledat?" + url.Values{"q": {q}, "strana": {strconv.Itoa(page + 1)}}.Encode()
		}
	}
	s.render(w, r, 200, "search", Page{Title: "Hledat – hlas.", NoIndex: true, Data: d})
}

type algoData struct {
	Threshold int
	History   []store.ThresholdDay
	Activity  rank.Activity
	Alpha     float64
	Min, Max  int
	Step      float64
	HalfLife  float64
}

func (s *Server) handleAlgorithm(w http.ResponseWriter, r *http.Request) {
	thr, err := s.st.Threshold()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	hist, _ := s.st.ThresholdHistory(30)
	d := algoData{Threshold: thr, History: hist, Alpha: rank.ThresholdAlpha, Min: rank.ThresholdMin, Max: rank.ThresholdMax, Step: rank.MaxDailyStep, HalfLife: rank.HotHalfLife / 3600}
	s.render(w, r, 200, "algorithm", Page{Title: "Algoritmus – hlas.", Desc: "Jak hlas. řadí příspěvky a kdy zveřejňuje skóre.", Data: d})
}

func (s *Server) handleTransparency(w http.ResponseWriter, r *http.Request) {
	st, err := s.st.Stats()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, 200, "transparency", Page{Title: "Transparentnost – hlas.", Data: st})
}

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	s.errorPage(w, r, http.StatusNotFound, "Stránka nebyla nalezena.")
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.st.Ping(r.Context()); err != nil {
		http.Error(w, "db", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte("ok"))
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("request", "path", r.URL.Path, "err", err)
	s.errorPage(w, r, http.StatusInternalServerError, "Interní chyba. Zkuste to prosím později.")
}

func (s *Server) handleOffline(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=86400")
	s.render(w, r, 200, "offline", Page{Title: "Offline – hlas.", NoIndex: true})
}
