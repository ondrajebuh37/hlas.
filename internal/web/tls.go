package web

import "crypto/tls"

// TLSConfig is used when hlas terminates TLS itself (HLAS_TLS_CERT/KEY).
//
// Key exchange prefers X25519MLKEM768: a hybrid of classical X25519 and
// ML-KEM-768 (NIST FIPS 203). Traffic recorded today stays confidential even
// against a future quantum computer ("harvest now, decrypt later"), and the
// classical half keeps it at least as strong as X25519 if ML-KEM were ever
// broken. X25519 and P-256 remain as fallbacks for older clients.
//
// Not post-quantum yet: certificate signatures (ECDSA/RSA). Public CAs do
// not issue post-quantum certificates yet; signatures only matter at
// handshake time, so recorded traffic is not at risk from that.
func TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:       tls.VersionTLS12,
		CurvePreferences: []tls.CurveID{tls.X25519MLKEM768, tls.X25519, tls.CurveP256},
		CipherSuites: []uint16{ // TLS 1.2 only; TLS 1.3 suites are all AEAD and not configurable
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
		},
	}
}
