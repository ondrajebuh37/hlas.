package auth

import (
	"encoding/hex"
	"testing"
	"time"
)

func TestPassword(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("short password accepted")
	}
	h, err := HashPassword("správné-heslo-123")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "správné-heslo-123") || CheckPassword(h, "spatne-heslo-1234") {
		t.Fatal("check")
	}
	if CheckPassword("garbage", "x") || CheckPassword("pbkdf2-sha256$10$a$b", "x") {
		t.Fatal("garbage accepted")
	}
}

// RFC 6238 appendix B test vectors (SHA-1, 8 digits truncated to 6 here).
func TestTOTPRFCVectors(t *testing.T) {
	key, _ := hex.DecodeString("3132333435363738393031323334353637383930")
	secret := b32.EncodeToString(key)
	vectors := map[int64]string{
		59:          "287082",
		1111111109:  "081804",
		1111111111:  "050471",
		1234567890:  "005924",
		2000000000:  "279037",
		20000000000: "353130",
	}
	for ts, want := range vectors {
		got, err := TOTP(secret, time.Unix(ts, 0))
		if err != nil || got != want {
			t.Errorf("t=%d got %s want %s", ts, got, want)
		}
	}
	now := time.Unix(1234567890, 0)
	if !CheckTOTP(secret, "005924", now) || !CheckTOTP(secret, "005924", now.Add(25*time.Second)) {
		t.Fatal("valid code rejected")
	}
	if CheckTOTP(secret, "005924", now.Add(5*time.Minute)) || CheckTOTP(secret, "12345", now) {
		t.Fatal("invalid code accepted")
	}
}
