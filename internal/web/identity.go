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

// Cookie names. In production the __Host- / __Secure- prefixes make the
// browser refuse cookies set by a sibling subdomain or over plain HTTP, so
// nobody can plant their own identity on a visitor (cookie tossing).
func (s *Server) tokenCookie() string {
	if s.cfg.Production {
		return "__Host-h"
	}
	return "h"
}

func (s *Server) adminCookie() string {
	if s.cfg.Production {
		return "__Secure-ha"
	}
	return "ha"
}

// TokenMaxAge: browser identities older than this are no longer accepted
// (matches the cookie lifetime).
const TokenMaxAge = 400 * 24 * 3600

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
	c, err := r.Cookie(s.tokenCookie())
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
	if now := s.now().Unix(); issued > now+60 || now-issued > TokenMaxAge {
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
	if !s.allowIP(r, "newtoken") {
		return nil, false
	}
	t := &token{raw: make([]byte, 16), issued: s.now().Unix()}
	rand.Read(t.raw)
	http.SetCookie(w, &http.Cookie{
		Name: s.tokenCookie(), Value: s.encodeToken(t), Path: "/",
		MaxAge: TokenMaxAge, HttpOnly: true, Secure: s.cfg.Production, SameSite: http.SameSiteLaxMode,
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
	origin := s.sameOrigin(r)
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

// sameOrigin compares Origin (or Referer) with the site. With HLAS_BASE_URL
// configured, scheme and host must both match it (so an http:// page cannot
// post to the https:// site); without it, the request's Host is used.
func (s *Server) sameOrigin(r *http.Request) originResult {
	check := func(v string) originResult {
		u, err := url.Parse(v)
		if err != nil || u.Host == "" {
			return originMismatch
		}
		if s.base != nil {
			if strings.EqualFold(u.Scheme, s.base.Scheme) && strings.EqualFold(u.Host, s.base.Host) {
				return originMatch
			}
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

// clientKeys identifies a client for rate limiting only. The keys live in
// memory and are never written to disk or logs.
//
// IPv4: the address. IPv6: the /64, /56 and /48 prefixes. One subscriber
// usually controls a whole /64 and often a /56 or /48, so limits apply at
// every level with growing allowances (see limiter.allowKeys); otherwise a
// single home connection could rotate through 256 or 65 536 /64s.
func clientKeys(r *http.Request, trust string) []string {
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
		return []string{"?"}
	}
	if v4 := p.To4(); v4 != nil {
		return []string{v4.String()}
	}
	return []string{
		p.Mask(net.CIDRMask(64, 128)).String() + "/64",
		p.Mask(net.CIDRMask(56, 128)).String() + "/56",
		p.Mask(net.CIDRMask(48, 128)).String() + "/48",
	}
}

// allowIP applies an action's per-network limit to every key of the client.
func (s *Server) allowIP(r *http.Request, action string) bool {
	return s.limits.allowKeys(action, clientKeys(r, s.cfg.TrustProxy))
}
