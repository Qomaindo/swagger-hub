package auth

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// SessionTTL is how long a login lasts.
	SessionTTL = 7 * 24 * time.Hour
	issuer     = "swagger-hub"
)

// ErrInvalidToken covers malformed, tampered, expired and wrongly-signed tokens.
var ErrInvalidToken = errors.New("invalid session token")

// Tokens issues and verifies HS256 session tokens. The token only carries the user ID;
// role and status are read from the database on every request so changes apply immediately.
type Tokens struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

// NewTokens returns a token issuer using the given secret.
func NewTokens(secret string) *Tokens {
	return &Tokens{secret: []byte(secret), ttl: SessionTTL, now: time.Now}
}

// sessionClaims are the registered claims plus the user's session version ("sv"). Resetting a
// password raises the user's version, which ends every session issued before it.
type sessionClaims struct {
	jwt.RegisteredClaims
	Version int `json:"sv,omitempty"`
}

// Issue creates a token for the user and returns it with its expiry time.
func (t *Tokens) Issue(userID int64) (string, time.Time, error) {
	return t.IssueVersion(userID, 0)
}

// IssueVersion creates a token for the user's current session version.
func (t *Tokens) IssueVersion(userID int64, version int) (string, time.Time, error) {
	now := t.now()
	exp := now.Add(t.ttl)
	claims := sessionClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   strconv.FormatInt(userID, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
		Version: version,
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(t.secret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("signing session token: %w", err)
	}
	return signed, exp, nil
}

// Parse verifies a token and returns the user ID it was issued for.
func (t *Tokens) Parse(token string) (int64, error) {
	id, _, err := t.ParseSession(token)
	return id, err
}

// ParseSession verifies a token and returns the user ID and session version it was issued for.
func (t *Tokens) ParseSession(token string) (int64, int, error) {
	var claims sessionClaims
	parsed, err := jwt.ParseWithClaims(token, &claims,
		func(*jwt.Token) (any, error) { return t.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(issuer),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(t.now),
	)
	if err != nil || !parsed.Valid {
		return 0, 0, ErrInvalidToken
	}
	id, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil || id <= 0 {
		return 0, 0, ErrInvalidToken
	}
	return id, claims.Version, nil
}
