package web

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hlas-cz/hlas/internal/auth"
	"github.com/hlas-cz/hlas/internal/mod"
	"github.com/hlas-cz/hlas/internal/store"
)

// Admin authentication: name + password (PBKDF2) + TOTP code. Sessions are
// random 256-bit tokens; only their SHA-256 is stored. The cookie is scoped
// to /admin, HttpOnly, SameSite=Strict and Secure in production. Every
// state-changing admin request needs the per-session CSRF token and a
// same-origin Origin/Referer.

const adminCookie = "ha"

type ctxKey int

const (
	ctxModerator ctxKey = iota
	ctxCSRF
)

func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		c, err := r.Cookie(adminCookie)
		if err != nil {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		m, csrf, err := s.st.Session(auth.SHA256(c.Value))
		if err != nil {
			http.SetCookie(w, &http.Cookie{Name: adminCookie, Path: "/admin", MaxAge: -1})
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost {
			if sameOrigin(r) != originMatch || subtle.ConstantTimeCompare([]byte(r.PostFormValue("csrf")), []byte(csrf)) != 1 {
				s.errorPage(w, r, http.StatusForbidden, "Neplatný CSRF token.")
				return
			}
		}
		ctx := context.WithValue(r.Context(), ctxModerator, m)
		ctx = context.WithValue(ctx, ctxCSRF, csrf)
		h(w, r.WithContext(ctx))
	}
}

func (s *Server) adminPage(r *http.Request, title string, data any) Page {
	m, _ := r.Context().Value(ctxModerator).(*store.Moderator)
	csrf, _ := r.Context().Value(ctxCSRF).(string)
	return Page{Title: title + " – hlas. správa", NoIndex: true, Admin: m, AdminCSRF: csrf, CSRF: csrf, Data: data}
}

func (s *Server) handleLoginForm(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, 200, "admin_login", Page{Title: "Přihlášení – hlas.", NoIndex: true})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int) {
		// One generic message: do not reveal whether the name, the password
		// or the code was wrong, or that the account is locked.
		s.render(w, r, status, "admin_login", Page{Title: "Přihlášení – hlas.", NoIndex: true, Data: "Přihlášení se nezdařilo."})
	}
	if !s.limits.allow("login", clientKey(r, s.cfg.TrustProxy)) {
		fail(http.StatusTooManyRequests)
		return
	}
	if s.checkForm(r, false) != formOK {
		fail(http.StatusForbidden)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("jmeno"))
	m, err := s.st.ModeratorByName(name)
	if err != nil {
		auth.DummyCheck()
		fail(http.StatusUnauthorized)
		return
	}
	if m.Disabled || m.LockedUntil > s.now().Unix() {
		auth.DummyCheck()
		fail(http.StatusUnauthorized)
		return
	}
	if !auth.CheckPassword(m.PwHash, r.PostFormValue("heslo")) || !auth.CheckTOTP(m.TOTPSecret, r.PostFormValue("kod"), s.now()) {
		s.st.LoginFailed(m.ID)
		s.log.Warn("admin login failed", "moderator", m.Name)
		fail(http.StatusUnauthorized)
		return
	}
	s.st.LoginOK(m.ID)
	tok := auth.RandomToken(32)
	if err := s.st.CreateSession(auth.SHA256(tok), m.ID, auth.RandomToken(32)); err != nil {
		s.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: adminCookie, Value: tok, Path: "/admin", HttpOnly: true, Secure: s.cfg.Production,
		SameSite: http.SameSiteStrictMode, MaxAge: store.SessionMaxAge})
	s.log.Info("admin login", "moderator", m.Name)
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(adminCookie); err == nil {
		s.st.DeleteSession(auth.SHA256(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: adminCookie, Path: "/admin", MaxAge: -1, HttpOnly: true, Secure: s.cfg.Production, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
}

type queueData struct {
	Status string
	Cases  []*store.Case
}

func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("stav")
	switch status {
	case "open", "appealed", "decided", "closed":
	default:
		status = "open"
	}
	cases, err := s.st.Queue(status, 200)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, 200, "admin_queue", s.adminPage(r, "Fronta", queueData{Status: status, Cases: cases}))
}

type adminCaseData struct {
	Case        *store.Case
	Body, URL   string
	PostID      int64
	Reports     []store.CaseReport
	Log         []store.LogEntry
	Names       map[int64]string
	DefaultRule string
	CanAppeal   bool
	Error       string
}

func (s *Server) handleCase(w http.ResponseWriter, r *http.Request) {
	s.showAdminCase(w, r, 200, "")
}

func (s *Server) showAdminCase(w http.ResponseWriter, r *http.Request, status int, msg string) {
	id, ok := idParam(r)
	if !ok {
		s.handleNotFound(w, r)
		return
	}
	c, err := s.st.GetCase(id)
	if errors.Is(err, store.ErrNotFound) {
		s.handleNotFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := adminCaseData{Case: c, Error: msg}
	d.Body, d.URL, d.PostID, _ = s.st.TargetText(c.TargetType, c.TargetID)
	d.Reports, _ = s.st.CaseReports(id)
	d.Log, _ = s.st.CaseLog(id)
	d.Names, _ = s.st.ModeratorNames()
	if cat, ok := mod.CategoryByID(c.Category); ok {
		d.DefaultRule = cat.Rule
	}
	m := r.Context().Value(ctxModerator).(*store.Moderator)
	d.CanAppeal = m.Role == "admin" && m.ID != c.DecidedBy
	s.render(w, r, status, "admin_case", s.adminPage(r, fmt.Sprintf("Případ #%d", id), d))
}

func (s *Server) handleDecide(w http.ResponseWriter, r *http.Request) {
	id, _ := idParam(r)
	m := r.Context().Value(ctxModerator).(*store.Moderator)
	decision := r.PostFormValue("rozhodnuti")
	rule := r.PostFormValue("pravidlo")
	if decision == "keep" {
		rule = ""
	}
	reason := cleanText(r.PostFormValue("oduvodneni"))
	if err := s.st.Decide(id, m.ID, decision, rule, reason); err != nil {
		s.showAdminCase(w, r, http.StatusBadRequest, "Rozhodnutí nelze uložit: odstranění vyžaduje pravidlo a každé rozhodnutí odůvodnění (min. 5 znaků); případ musí být otevřený.")
		return
	}
	s.log.Info("moderation decision", "case", id, "moderator", m.Name, "decision", decision, "rule", rule)
	http.Redirect(w, r, fmt.Sprintf("/admin/case/%d", id), http.StatusSeeOther)
}

func (s *Server) handleDecideAppeal(w http.ResponseWriter, r *http.Request) {
	id, _ := idParam(r)
	m := r.Context().Value(ctxModerator).(*store.Moderator)
	if m.Role != "admin" {
		s.showAdminCase(w, r, http.StatusForbidden, "Přezkum smí rozhodnout pouze role admin.")
		return
	}
	outcome := r.PostFormValue("vysledek")
	reason := cleanText(r.PostFormValue("oduvodneni"))
	err := s.st.DecideAppeal(id, m.ID, outcome, reason)
	if errors.Is(err, store.ErrForbidden) {
		s.showAdminCase(w, r, http.StatusForbidden, "Přezkum musí provést jiný moderátor než ten, kdo rozhodl původně.")
		return
	}
	if err != nil {
		s.showAdminCase(w, r, http.StatusBadRequest, "Přezkum nelze uložit: vyberte výsledek a uveďte odůvodnění.")
		return
	}
	s.log.Info("appeal decision", "case", id, "moderator", m.Name, "outcome", outcome)
	http.Redirect(w, r, fmt.Sprintf("/admin/case/%d", id), http.StatusSeeOther)
}

func (s *Server) handleRemoveAfterAppeal(w http.ResponseWriter, r *http.Request) {
	id, _ := idParam(r)
	m := r.Context().Value(ctxModerator).(*store.Moderator)
	if m.Role != "admin" {
		s.showAdminCase(w, r, http.StatusForbidden, "Pouze role admin.")
		return
	}
	if err := s.st.RemoveAfterAppeal(id, m.ID, r.PostFormValue("pravidlo"), cleanText(r.PostFormValue("oduvodneni"))); err != nil {
		s.showAdminCase(w, r, http.StatusBadRequest, "Odstranění nelze provést.")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/admin/case/%d", id), http.StatusSeeOther)
}
