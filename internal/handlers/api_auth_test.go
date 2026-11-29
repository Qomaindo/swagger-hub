package handlers

import (
	"net/http"
	"strings"
	"testing"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/store"
)

func TestLoginAndLogout(t *testing.T) {
	s := newTestServer(t)
	s.createUser("alex@example.com", "s3cret-pass", store.RoleAdmin, store.StatusActive)
	c := s.client()

	if res := c.do(http.MethodGet, "/api/v1/me", nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous /me = %d", res.Code)
	}

	res := c.do(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": "  ALEX@example.com ", "password": "s3cret-pass"})
	if res.Code != http.StatusOK {
		t.Fatalf("login = %d %s", res.Code, res.Body.String())
	}
	var user store.User
	res.decode(t, &user)
	if user.Email != "alex@example.com" || user.LastLoginAt == nil {
		t.Errorf("login user = %+v", user)
	}
	if strings.Contains(res.Body.String(), "password") || strings.Contains(res.Body.String(), "$2a$") {
		t.Errorf("password hash leaked: %s", res.Body.String())
	}
	ck := res.cookie(auth.CookieName)
	if ck == nil || !ck.HttpOnly {
		t.Fatalf("session cookie = %+v", ck)
	}
	if res.Header().Get("Cache-Control") != "no-store" {
		t.Error("API responses should not be cached")
	}

	if res := c.do(http.MethodGet, "/api/v1/me", nil); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "alex@example.com") {
		t.Errorf("/me after login = %d %s", res.Code, res.Body.String())
	}

	res = c.do(http.MethodPost, "/api/v1/auth/logout", nil)
	if res.Code != http.StatusNoContent || c.session != nil {
		t.Fatalf("logout = %d, session %v", res.Code, c.session)
	}
	if res := c.do(http.MethodGet, "/api/v1/me", nil); res.Code != http.StatusUnauthorized {
		t.Errorf("/me after logout = %d", res.Code)
	}
}

func TestLoginFailures(t *testing.T) {
	s := newTestServer(t)
	s.createUser("alex@example.com", "s3cret-pass", store.RoleAdmin, store.StatusActive)
	s.createUser("gone@example.com", "s3cret-pass", store.RoleViewer, store.StatusInactive)
	c := s.client()

	wrongPw := c.do(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": "alex@example.com", "password": "nope-nope"})
	unknown := c.do(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": "nobody@example.com", "password": "nope-nope"})
	if wrongPw.Code != 401 || unknown.Code != 401 || wrongPw.Body.String() != unknown.Body.String() {
		t.Errorf("wrong password and unknown email must look identical:\n%d %s\n%d %s",
			wrongPw.Code, wrongPw.Body.String(), unknown.Code, unknown.Body.String())
	}
	if wrongPw.cookie(auth.CookieName) != nil {
		t.Error("failed login must not set a cookie")
	}

	missing := c.do(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": ""})
	if e := missing.apiError(t); missing.Code != 400 || e.Fields["email"] == "" || e.Fields["password"] == "" {
		t.Errorf("missing fields = %d %+v", missing.Code, e)
	}

	inactive := c.do(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": "gone@example.com", "password": "s3cret-pass"})
	if inactive.Code != http.StatusForbidden || !strings.Contains(inactive.Body.String(), "deactivated") {
		t.Errorf("inactive user = %d %s", inactive.Code, inactive.Body.String())
	}

	noXHR := &client{s: s, noXHR: true}
	if res := noXHR.do(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": "alex@example.com", "password": "s3cret-pass"}); res.Code != http.StatusForbidden {
		t.Errorf("login without X-Requested-With = %d", res.Code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	s := newTestServer(t)
	c := s.client()
	codes := []int{}
	for i := 0; i < 6; i++ {
		res := c.do(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": "x@example.com", "password": "guess-guess"})
		codes = append(codes, res.Code)
	}
	if codes[4] != http.StatusUnauthorized || codes[5] != http.StatusTooManyRequests {
		t.Errorf("codes = %v, want 5×401 then 429", codes)
	}
}

func TestDeactivatedUserLosesSession(t *testing.T) {
	s := newTestServer(t)
	u := s.createUser("dev@example.com", "s3cret-pass", store.RoleDeveloper, store.StatusActive)
	c := s.client()
	c.login("dev@example.com", "s3cret-pass")

	status := store.StatusInactive
	if _, err := s.store.UpdateUser(t.Context(), u.ID, store.UserUpdate{Status: &status}); err != nil {
		t.Fatal(err)
	}
	if res := c.do(http.MethodGet, "/api/v1/me", nil); res.Code != http.StatusUnauthorized || c.session != nil {
		t.Errorf("deactivated session = %d, cookie kept %v", res.Code, c.session != nil)
	}
}
