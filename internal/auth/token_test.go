package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func TestPasswordHashAndCheck(t *testing.T) {
	hash, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$2a$12$") {
		t.Errorf("hash should use bcrypt cost 12: %s", hash[:7])
	}
	if !CheckPassword(hash, "correct horse") || CheckPassword(hash, "wrong horse") {
		t.Error("check mismatch")
	}
	if _, err := HashPassword("short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Errorf("short err = %v", err)
	}
	if _, err := HashPassword(strings.Repeat("x", 73)); !errors.Is(err, ErrPasswordTooLong) {
		t.Errorf("long err = %v", err)
	}
	if CheckPassword(hash, strings.Repeat("x", 100)) {
		t.Error("over-long password must not match")
	}
	if ValidatePassword("ééééé日本語!") != nil {
		t.Error("8 multi-byte characters should be accepted")
	}
	DummyCheck("anything") // must not panic
}

func TestTokenRoundTrip(t *testing.T) {
	tok := NewTokens(testSecret)
	signed, exp, err := tok.Issue(42)
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(exp) < SessionTTL-time.Minute {
		t.Errorf("expiry too soon: %v", exp)
	}
	id, err := tok.Parse(signed)
	if err != nil || id != 42 {
		t.Fatalf("parse = %d %v", id, err)
	}
}

func TestTokenRejections(t *testing.T) {
	tok := NewTokens(testSecret)
	signed, _, _ := tok.Issue(7)

	expired := NewTokens(testSecret)
	expired.now = func() time.Time { return time.Now().Add(-SessionTTL - time.Hour) }
	oldToken, _, _ := expired.Issue(7)

	other := NewTokens(strings.Repeat("z", 32))
	foreign, _, _ := other.Issue(7)

	parts := strings.Split(signed, ".")
	tampered := parts[0] + "." + parts[1] + "x." + parts[2]

	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.RegisteredClaims{
		Issuer: issuer, Subject: "7", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}).SignedString(jwt.UnsafeAllowNoneSignatureType)

	noExp, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{Issuer: issuer, Subject: "7"}).
		SignedString([]byte(testSecret))
	wrongIssuer, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Issuer: "someone-else", Subject: "7", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}).SignedString([]byte(testSecret))
	badSubject, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Issuer: issuer, Subject: "admin", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}).SignedString([]byte(testSecret))

	cases := map[string]string{
		"expired": oldToken, "other secret": foreign, "tampered": tampered, "alg none": none,
		"no expiry": noExp, "wrong issuer": wrongIssuer, "non-numeric subject": badSubject,
		"garbage": "not.a.token", "empty": "",
	}
	for name, token := range cases {
		if _, err := tok.Parse(token); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%s: err = %v, want ErrInvalidToken", name, err)
		}
	}
}

func TestTokenSessionVersion(t *testing.T) {
	tok := NewTokens(strings.Repeat("k", 32))
	signed, _, err := tok.IssueVersion(9, 3)
	if err != nil {
		t.Fatal(err)
	}
	id, version, err := tok.ParseSession(signed)
	if err != nil || id != 9 || version != 3 {
		t.Fatalf("parse = %d %d %v", id, version, err)
	}
	// Tokens from before session versions carry none: version 0.
	old, _, _ := tok.Issue(9)
	if _, version, err := tok.ParseSession(old); err != nil || version != 0 {
		t.Fatalf("old token = %d %v", version, err)
	}
}
