package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Browser identity without accounts.
//
// On the first write action (vote, post, comment, report) the browser gets a
// random 128-bit token in a cookie. The token is signed so the server can
// trust its issue time without storing anything. The raw token is never
// stored. Every database key is derived from it with a purpose- and
// object-specific HMAC, e.g. voter key = HMAC(secret, "vote"|token|postID),
// so rows in different tables or for different posts cannot be linked to
// each other without the token itself.
//
// This is a pseudonymous browser identity, not a person: clearing cookies
// yields a new identity. See PRIVACY.md for the trade-off.

const cookieName = "h"

type token struct {
	raw    []byte // 16 random bytes
	issued int64
}

func (t *token) age(now time.Time) int64 { return now.Unix() - t.issued }

func (s *Server) mac(parts ...string) []byte {
	m := hmac.New(sha256.New, s.secret)
	for _, p := range parts {
		m.Write([]byte(p))
		m.Write([]byte{0})
	}
	return m.Sum(nil)
}

func (s *Server) encodeToken(t *token) string {
	b := make([]byte, 24)
	copy(b, t.raw)
	binary.BigEndian.PutUint64(b[16:], uint64(t.issued))
	sig := s.mac("token", string(b))[:16]
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (s *Server) readToken(r *http.Request) *token {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	a, b, ok := strings.Cut(c.Value, ".")
	if !ok {
		return nil
	}
	raw, err1 := base64.RawURLEncoding.DecodeString(a)
	sig, err2 := base64.RawURLEncoding.DecodeString(b)
	if err1 != nil || err2 != nil || len(raw) != 24 {
		return nil
	}
	if !hmac.Equal(sig, s.mac("token", string(raw))[:16]) {
		return nil
	}
	issued := int64(binary.BigEndian.Uint64(raw[16:]))
	if issued > s.now().Unix()+60 {
		return nil
	}
	return &token{raw: raw[:16], issued: issued}
}

// ensureToken returns the browser token, issuing one if needed. Issuing is
// rate limited per IP, which bounds how fast one machine can mint fresh
// identities to vote repeatedly.
func (s *Server) ensureToken(w http.ResponseWriter, r *http.Request) (*token, bool) {
	if t := s.readToken(r); t != nil {
		return t, true
	}
	if !s.limits.allow("newtoken", clientKey(r, s.cfg.TrustProxy)) {
		return nil, false
	}
	t := &token{raw: make([]byte, 16), issued: s.now().Unix()}
	rand.Read(t.raw)
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: s.encodeToken(t), Path: "/",
		MaxAge: 400 * 24 * 3600, HttpOnly: true, Secure: s.cfg.Production, SameSite: http.SameSiteLaxMode,
	})
	return t, true
}

func (s *Server) key(purpose string, t *token, extra string) []byte {
	return s.mac(purpose, string(t.raw), extra)[:16]
}

func (s *Server) voterKey(t *token, postID int64) []byte {
	return s.key("vote", t, strconv.FormatInt(postID, 10))
}

func (s *Server) authorKey(t *token, nonce []byte) []byte {
	return s.key("author", t, string(nonce))
}

func (s *Server) reporterKey(t *token, target string) []byte {
	return s.key("report", t, target)
}

var tripEnc = base32.NewEncoding("abcdefghijkmnpqrstuvwxyz23456789").WithPadding(base32.NoPadding)

// tripcode is a 4-character public tag derived from token and nickname.
// The same nickname from another browser gets a different tag, so
// impersonation is visible. It is only shown when a nickname is used.
func (s *Server) tripcode(t *token, nickname string) string {
	if nickname == "" {
		return ""
	}
	return tripEnc.EncodeToString(s.key("trip", t, strings.ToLower(nickname)))[:4]
}

func (s *Server) isAuthor(t *token, nonce, authorKey []byte) bool {
	if t == nil {
		return false
	}
	return subtle.ConstantTimeCompare(s.authorKey(t, nonce), authorKey) == 1
}

func newNonce() []byte {
	b := make([]byte, 12)
	rand.Read(b)
	return b
}

// Form tokens combine CSRF protection with a simple anti-bot timing check.
// Format: <unix-ms>.<hex mac>. The MAC binds the token to the browser token
// when one exists ("anon" otherwise).
const (
	formMaxAge     = 12 * time.Hour
	formMinAgeSlow = 2 * time.Second // posts, comments, reports
)

func (s *Server) formBind(t *token) string {
	if t == nil {
		return "anon"
	}
	return hex.EncodeToString(s.key("csrf", t, ""))
}

func (s *Server) formToken(r *http.Request) string {
	ts := strconv.FormatInt(s.now().UnixMilli(), 10)
	return ts + "." + hex.EncodeToString(s.mac("form", ts, s.formBind(s.readToken(r)))[:16])
}

type formCheck int

const (
	formOK formCheck = iota
	formBad
	formTooFast
)

// checkForm validates CSRF: Origin/Referer must match when present, and the
// signed form token must be valid. A token rendered before the browser had a
// cookie ("anon") is accepted only together with a matching Origin/Referer.
func (s *Server) checkForm(r *http.Request, slow bool) formCheck {
	origin := sameOrigin(r)
	if origin == originMismatch {
		return formBad
	}
	ts, sig, ok := strings.Cut(r.PostFormValue("csrf"), ".")
	if !ok {
		return formBad
	}
	ms, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return formBad
	}
	got, err := hex.DecodeString(sig)
	if err != nil {
		return formBad
	}
	if t := s.readToken(r); t != nil && hmac.Equal(got, s.mac("form", ts, s.formBind(t))[:16]) {
		// bound to this browser: valid on its own
	} else if !hmac.Equal(got, s.mac("form", ts, "anon")[:16]) || origin != originMatch {
		return formBad
	}
	age := s.now().Sub(time.UnixMilli(ms))
	if age > formMaxAge || age < -time.Minute {
		return formBad
	}
	if slow && age < formMinAgeSlow {
		return formTooFast
	}
	// Honeypot: a field hidden from humans; bots tend to fill it.
	if r.PostFormValue("web") != "" {
		return formBad
	}
	return formOK
}

type originResult int

const (
	originUnknown originResult = iota
	originMatch
	originMismatch
)

func sameOrigin(r *http.Request) originResult {
	check := func(v string) originResult {
		u, err := url.Parse(v)
		if err != nil || u.Host == "" {
			return originMismatch
		}
		if strings.EqualFold(u.Host, r.Host) {
			return originMatch
		}
		return originMismatch
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" {
		return check(o)
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		return check(ref)
	}
	return originUnknown
}

// clientKey identifies a client for rate limiting only. It lives in memory
// and is never written to disk or logs. IPv6 clients are grouped by /64,
// since a single subscriber usually controls a whole /64.
func clientKey(r *http.Request, trust string) string {
	ip := ""
	switch trust {
	case "cloudflare":
		ip = r.Header.Get("CF-Connecting-IP")
	case "xff":
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			ip = strings.TrimSpace(parts[len(parts)-1])
		}
	}
	if ip == "" {
		ip, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	p := net.ParseIP(ip)
	if p == nil {
		return "?"
	}
	if p.To4() == nil {
		return p.Mask(net.CIDRMask(64, 128)).String()
	}
	return p.String()
}
