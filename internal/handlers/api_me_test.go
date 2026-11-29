package handlers

import (
	"net/http"
	"testing"

	"swagger-hub/internal/store"
)

func TestPatchMe(t *testing.T) {
	s := newTestServer(t)
	s.createUser("taken@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	s.createUser("me@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	c := s.client()
	c.login("me@example.com", "s3cret-pass")

	res := c.do(http.MethodPatch, "/api/v1/me", map[string]any{
		"name":        "  Morgan Lee ",
		"email":       "Morgan@Example.com",
		"avatar_url":  "https://cdn.example.com/a.png",
		"preferences": map[string]any{"json_indent": 4},
		"role":        "admin", // ignored: users cannot promote themselves
	})
	if res.Code != http.StatusOK {
		t.Fatalf("patch = %d %s", res.Code, res.Body.String())
	}
	var u store.User
	res.decode(t, &u)
	if u.Name != "Morgan Lee" || u.Email != "morgan@example.com" || u.AvatarURL != "https://cdn.example.com/a.png" ||
		u.Preferences.JSONIndent != 4 || u.Role != store.RoleViewer {
		t.Errorf("patched user = %+v", u)
	}

	// Preferences merge: setting default_env keeps json_indent.
	res = c.do(http.MethodPatch, "/api/v1/me", map[string]any{"preferences": map[string]any{"default_env": "Staging"}})
	res.decode(t, &u)
	if u.Preferences.DefaultEnv != "Staging" || u.Preferences.JSONIndent != 4 {
		t.Errorf("merged preferences = %+v", u.Preferences)
	}

	// Clearing the avatar is allowed.
	res = c.do(http.MethodPatch, "/api/v1/me", map[string]any{"avatar_url": ""})
	res.decode(t, &u)
	if u.AvatarURL != "" {
		t.Errorf("avatar not cleared: %q", u.AvatarURL)
	}

	bad := c.do(http.MethodPatch, "/api/v1/me", map[string]any{
		"name": " ", "email": "not-an-email", "avatar_url": "javascript:alert(1)",
		"preferences": map[string]any{"json_indent": 3},
	})
	e := bad.apiError(t)
	for _, f := range []string{"name", "email", "avatar_url", "preferences.json_indent"} {
		if e.Fields[f] == "" {
			t.Errorf("missing validation error for %s: %+v", f, e.Fields)
		}
	}
	if bad.Code != http.StatusBadRequest {
		t.Errorf("validation status = %d", bad.Code)
	}

	dup := c.do(http.MethodPatch, "/api/v1/me", map[string]any{"email": "TAKEN@example.com"})
	if e := dup.apiError(t); dup.Code != http.StatusConflict || e.Fields["email"] == "" {
		t.Errorf("duplicate email = %d %+v", dup.Code, e)
	}

	if res := c.do(http.MethodPatch, "/api/v1/me", `{"name":`); res.Code != http.StatusBadRequest {
		t.Errorf("malformed JSON = %d", res.Code)
	}
}

func TestChangePassword(t *testing.T) {
	s := newTestServer(t)
	s.createUser("me@example.com", "old-password", store.RoleDeveloper, store.StatusActive)
	c := s.client()
	c.login("me@example.com", "old-password")

	cases := []struct {
		current, next, field string
	}{
		{"", "new-password", "current_password"},
		{"wrong-password", "new-password", "current_password"},
		{"old-password", "short", "new_password"},
		{"old-password", "old-password", "new_password"},
	}
	for _, tc := range cases {
		res := c.do(http.MethodPost, "/api/v1/me/password", map[string]string{"current_password": tc.current, "new_password": tc.next})
		if e := res.apiError(t); res.Code != http.StatusBadRequest || e.Fields[tc.field] == "" {
			t.Errorf("%q -> %q: %d %+v", tc.current, tc.next, res.Code, e)
		}
	}

	res := c.do(http.MethodPost, "/api/v1/me/password", map[string]string{"current_password": "old-password", "new_password": "new-password"})
	if res.Code != http.StatusNoContent {
		t.Fatalf("change = %d %s", res.Code, res.Body.String())
	}
	if res := c.do(http.MethodGet, "/api/v1/me", nil); res.Code != http.StatusOK {
		t.Errorf("session should survive a password change: %d", res.Code)
	}

	fresh := s.client()
	if res := fresh.do(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": "me@example.com", "password": "old-password"}); res.Code != http.StatusUnauthorized {
		t.Errorf("old password still works: %d", res.Code)
	}
	fresh.login("me@example.com", "new-password")
}
