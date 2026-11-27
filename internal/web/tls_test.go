package web

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A modern client (Go ≥1.24, Chrome ≥131, Firefox ≥132) negotiates the
// post-quantum hybrid key exchange with our TLS configuration.
func TestPostQuantumKeyExchange(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.TLS = TLSConfig()
	srv.StartTLS()
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.TLS.CurveID; got != tls.X25519MLKEM768 {
		t.Fatalf("negotiated %v, want X25519MLKEM768", got)
	}
	if resp.TLS.Version != tls.VersionTLS13 {
		t.Fatalf("TLS version %x", resp.TLS.Version)
	}

	// A classical-only client still connects (fallback to X25519).
	resp, err = clientWith(srv, func(c *tls.Config) { c.CurvePreferences = []tls.CurveID{tls.X25519} }).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.TLS.CurveID != tls.X25519 {
		t.Fatalf("fallback negotiated %v", resp.TLS.CurveID)
	}

	// TLS 1.1 and older are refused.
	if _, err := clientWith(srv, func(c *tls.Config) { c.MaxVersion = tls.VersionTLS11 }).Get(srv.URL); err == nil {
		t.Fatal("TLS 1.1 accepted")
	}
}

// clientWith returns a fresh client (own connection pool) trusting srv.
func clientWith(srv *httptest.Server, f func(*tls.Config)) *http.Client {
	tr := srv.Client().Transport.(*http.Transport).Clone()
	f(tr.TLSClientConfig)
	return &http.Client{Transport: tr}
}
