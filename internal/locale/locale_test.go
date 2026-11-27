package locale

import (
	"net/http/httptest"
	"testing"
)

func TestResolve(t *testing.T) {
	s := NewSet("CZ,SK,GB")
	cases := []struct {
		cookie, geo, lang string
		want              string
		src               Source
	}{
		{"", "", "", "CZ", SourceDefault},
		{"sk", "", "", "SK", SourceChoice},
		{"DE", "", "", "CZ", SourceDefault},              // disabled choice ignored
		{"", "SK", "cs", "SK", SourceLocation},           // location beats language
		{"", "DE", "", "CZ", SourceDefault},              // detected but not live
		{"", "", "en-GB,en;q=0.8", "GB", SourceLanguage}, // region match
		{"", "", "en-US,cs;q=0.5", "CZ", SourceLanguage}, // US not live → next language
		{"", "", "de-AT,de", "CZ", SourceDefault},        // nothing live
		{"GB", "SK", "cs-CZ", "GB", SourceChoice},        // explicit choice wins
		{"", "xx", "\x00;;,,,-,", "CZ", SourceDefault},   // garbage
	}
	for i, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		if c.cookie != "" {
			r.Header.Set("Cookie", CookieName+"="+c.cookie)
		}
		if c.geo != "" {
			r.Header.Set("CF-IPCountry", c.geo)
		}
		r.Header.Set("Accept-Language", c.lang)
		got, src := s.Resolve(r, "CF-IPCountry")
		if got.Code != c.want || src != c.src {
			t.Errorf("case %d: got %s/%d want %s/%d", i, got.Code, src, c.want, c.src)
		}
	}
	// geo header is ignored unless a trusted proxy name is configured
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("CF-IPCountry", "SK")
	if got, _ := s.Resolve(r, ""); got.Code != "CZ" {
		t.Fatal("untrusted geo header used")
	}
}

func TestNewSetDefaults(t *testing.T) {
	if s := NewSet(""); s.Default.Code != "CZ" || !s.Enabled("CZ") {
		t.Fatal("empty set")
	}
	if s := NewSet("xx, gb ,CZ"); s.Default.Code != "GB" || !s.Enabled("CZ") {
		t.Fatal("parse")
	}
}
