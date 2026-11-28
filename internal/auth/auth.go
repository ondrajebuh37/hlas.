// Package auth implements moderator authentication: password hashing and
// TOTP second factor. Both use only the Go standard library.
package auth

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// PBKDF2-HMAC-SHA256 with 600 000 iterations (OWASP 2023 recommendation).
// PBKDF2 is in the standard library; argon2id would be stronger against GPU
// attacks but needs an external module. Moderator accounts are few and also
// protected by TOTP and lockout, so this trade-off is acceptable.
const iterations = 600_000

func HashPassword(pw string) (string, error) {
	if len(pw) < 12 {
		return "", errors.New("heslo musí mít alespoň 12 znaků")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	k, err := pbkdf2.Key(sha256.New, pw, salt, iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(k)), nil
}

func CheckPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	it, err := strconv.Atoi(parts[1])
	if err != nil || it < 100_000 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, it, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// DummyCheck spends the same time as CheckPassword so that unknown user
// names cannot be told apart by timing.
func DummyCheck() {
	pbkdf2.Key(sha256.New, "x", []byte("0123456789abcdef"), iterations, 32)
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func NewTOTPSecret() string {
	b := make([]byte, 20)
	rand.Read(b)
	return b32.EncodeToString(b)
}

// TOTPURI is the otpauth:// URI for authenticator apps.
func TOTPURI(secret, account string) string {
	return "otpauth://totp/" + url.PathEscape("hlas.:"+account) + "?secret=" + secret + "&issuer=hlas.&algorithm=SHA1&digits=6&period=30"
}

// TOTP computes the RFC 6238 code for the given time step.
func TOTP(secret string, t time.Time) (string, error) {
	key, err := b32.DecodeString(strings.ToUpper(strings.TrimRight(secret, "=")))
	if err != nil {
		return "", err
	}
	return hotp(key, uint64(t.Unix()/30)), nil
}

func hotp(key []byte, counter uint64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := (binary.BigEndian.Uint32(sum[off:]) & 0x7fffffff) % 1_000_000
	return fmt.Sprintf("%06d", code)
}

// MatchTOTP accepts the current code and one step either side (clock
// skew) and returns the matched time step. Callers must reject a step that
// was already used (single-use codes, RFC 6238 §5.2).
func MatchTOTP(secret, code string, now time.Time) (int64, bool) {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return 0, false
	}
	var step int64
	ok := 0
	for _, d := range []int64{-1, 0, 1} {
		st := now.Unix()/30 + d
		c, err := TOTP(secret, time.Unix(st*30, 0))
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(c), []byte(code)) == 1 {
			ok, step = 1, st
		}
	}
	return step, ok == 1
}

// CheckTOTP reports whether code is valid now (without replay tracking).
func CheckTOTP(secret, code string, now time.Time) bool {
	_, ok := MatchTOTP(secret, code, now)
	return ok
}

// RandomToken returns a URL-safe random token with n bytes of entropy.
func RandomToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func SHA256(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}
