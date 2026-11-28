// Package locale defines the countries hlas can run in, their brand names
// and UI languages, and how a request is mapped to a country.
//
// Location is used for exactly one thing: pre-selecting the country. It is
// derived per request from headers and never stored.
package locale

import (
	"net/http"
	"strings"
)

// Country is one national space. Posts belong to exactly one country.
type Country struct {
	Code  string // ISO 3166-1 alpha-2
	Name  string // in its own language
	Flag  string // emoji flag
	Brand string // wordmark without the trailing period
	Lang  string // UI language
}

// All lists every country hlas is prepared for. Which of them are live is
// configuration (HLAS_COUNTRIES); a country should only be enabled once it
// has an operator, legal documents and moderators.
var All = []Country{
	{"CZ", "Česko", "🇨🇿", "hlas", "cs"},
	{"SK", "Slovensko", "🇸🇰", "hlas", "sk"},
	{"PL", "Polska", "🇵🇱", "głos", "pl"},
	{"DE", "Deutschland", "🇩🇪", "wahl", "de"},
	{"AT", "Österreich", "🇦🇹", "wahl", "de"},
	{"GB", "United Kingdom", "🇬🇧", "vote", "en"},
	{"US", "United States", "🇺🇸", "vote", "en"},
}

var byCode = func() map[string]Country {
	m := make(map[string]Country, len(All))
	for _, c := range All {
		m[c.Code] = c
	}
	return m
}()

// ByCode returns the country for an ISO code (case-insensitive).
func ByCode(code string) (Country, bool) {
	c, ok := byCode[strings.ToUpper(strings.TrimSpace(code))]
	return c, ok
}

// Source says how the country was chosen; the UI tells the user.
type Source int

const (
	SourceDefault  Source = iota
	SourceChoice          // explicit choice (cookie)
	SourceLocation        // country header from a trusted proxy (IP geolocation)
	SourceLanguage        // browser language
)

// Set is the configured list of enabled countries.
type Set struct {
	enabled map[string]bool
	Default Country
}

// NewSet parses "CZ,SK". Unknown codes are ignored; the first valid code is
// the default. An empty list means CZ only.
func NewSet(list string) Set {
	s := Set{enabled: map[string]bool{}}
	for _, code := range strings.Split(list, ",") {
		if c, ok := ByCode(code); ok {
			if len(s.enabled) == 0 {
				s.Default = c
			}
			s.enabled[c.Code] = true
		}
	}
	if len(s.enabled) == 0 {
		s.Default = byCode["CZ"]
		s.enabled["CZ"] = true
	}
	return s
}

func (s Set) Enabled(code string) bool { return s.enabled[code] }

// CookieName stores an explicit country choice (only when the user picks one).
const CookieName = "z"

// Resolve picks the country for a request. Detection only ever selects an
// enabled country; a visitor from a country that is not live yet sees the
// default one instead of a dead end. geoHeader is the name of a header set
// by a trusted proxy (e.g. CF-IPCountry), or "" when none is trusted.
func (s Set) Resolve(r *http.Request, geoHeader string) (Country, Source) {
	if c, err := r.Cookie(CookieName); err == nil {
		if cc, ok := ByCode(c.Value); ok && s.enabled[cc.Code] {
			return cc, SourceChoice
		}
	}
	if geoHeader != "" {
		if cc, ok := ByCode(r.Header.Get(geoHeader)); ok && s.enabled[cc.Code] {
			return cc, SourceLocation
		}
	}
	if cc, ok := s.fromLanguage(r.Header.Get("Accept-Language")); ok {
		return cc, SourceLanguage
	}
	return s.Default, SourceDefault
}

// mainCountry maps a bare language to its main country (de→DE, en→US).
var mainCountry = map[string]string{"cs": "CZ", "sk": "SK", "pl": "PL", "de": "DE", "en": "US"}

// fromLanguage maps "cs-CZ,cs;q=0.9,en;q=0.8" to the first enabled country.
func (s Set) fromLanguage(h string) (Country, bool) {
	// Look at the first 8 entries only: bounded work on hostile headers.
	for n := 0; n < 8 && h != ""; n++ {
		var part string
		part, h, _ = strings.Cut(h, ",")
		tag, _, _ := strings.Cut(part, ";")
		tag = strings.TrimSpace(tag)
		lang, region, _ := strings.Cut(tag, "-")
		lang = strings.ToLower(lang)
		if cc, ok := ByCode(region); ok && cc.Lang == lang && s.enabled[cc.Code] {
			return cc, true
		}
		if code, ok := mainCountry[lang]; ok && s.enabled[code] {
			return byCode[code], true
		}
	}
	return Country{}, false
}
