package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"swagger-hub/internal/store"
)

func adminClient(t *testing.T, s *testServer) (*client, *store.User) {
	t.Helper()
	u := s.createUser("admin@example.com", "s3cret-pass", store.RoleAdmin, store.StatusActive)
	c := s.client()
	c.login("admin@example.com", "s3cret-pass")
	return c, u
}

func TestUsersCreateAndList(t *testing.T) {
	s := newTestServer(t)
	admin, _ := adminClient(t, s)

	var u store.User
	res := admin.do(http.MethodPost, "/api/v1/users", map[string]string{
		"name": "Nina Park", "email": "Nina@Example.com", "role": store.RoleDeveloper, "password": "temp-pass-1",
	})
	res.decode(t, &u)
	if res.Code != http.StatusCreated || u.Role != store.RoleDeveloper || u.Status != store.StatusActive {
		t.Fatalf("create = %d %s", res.Code, res.Body.String())
	}
	// The new user can log in with the temporary password.
	nina := s.client()
	nina.login("nina@example.com", "temp-pass-1")

	res = admin.do(http.MethodPost, "/api/v1/users", map[string]string{
		"name": "Dup", "email": "nina@example.com", "role": store.RoleViewer, "password": "temp-pass-1",
	})
	if res.Code != http.StatusConflict || res.apiError(t).Fields["email"] == "" {
		t.Fatalf("duplicate = %d %s", res.Code, res.Body.String())
	}

	res = admin.do(http.MethodPost, "/api/v1/users", map[string]string{"name": "", "email": "bad", "role": "owner", "password": "short"})
	e := res.apiError(t)
	for _, f := range []string{"name", "email", "role", "password"} {
		if e.Fields[f] == "" {
			t.Errorf("missing field error %q in %v", f, e.Fields)
		}
	}

	// Developers can list but not create.
	if res := nina.do(http.MethodPost, "/api/v1/users", map[string]string{"name": "X", "email": "x@example.com", "role": "viewer", "password": "temp-pass-1"}); res.Code != http.StatusForbidden {
		t.Fatalf("developer create = %d", res.Code)
	}
	var list []store.User
	res = nina.do(http.MethodGet, "/api/v1/users", nil)
	res.decode(t, &list)
	if res.Code != 200 || len(list) != 2 {
		t.Fatalf("list = %d %s", res.Code, res.Body.String())
	}
	if strings.Contains(res.Body.String(), "$2a$") || strings.Contains(res.Body.String(), "password") {
		t.Fatal("list exposes password hashes")
	}
}

func TestPatchUser(t *testing.T) {
	s := newTestServer(t)
	admin, me := adminClient(t, s)
	viewer := s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	path := "/api/v1/users/" + itoa(viewer.ID)

	var u store.User
	res := admin.do(http.MethodPatch, path, map[string]string{"role": store.RoleDeveloper, "name": "Vic"})
	res.decode(t, &u)
	if res.Code != 200 || u.Role != store.RoleDeveloper || u.Name != "Vic" {
		t.Fatalf("promote = %d %s", res.Code, res.Body.String())
	}

	// Deactivated users can no longer use their session.
	vc := s.client()
	vc.login("viewer@example.com", "s3cret-pass")
	if res := admin.do(http.MethodPatch, path, map[string]string{"status": store.StatusInactive}); res.Code != 200 {
		t.Fatalf("deactivate = %d", res.Code)
	}
	if res := vc.do(http.MethodGet, "/api/v1/me", nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("inactive session = %d", res.Code)
	}

	// Admins cannot demote or deactivate themselves.
	self := "/api/v1/users/" + itoa(me.ID)
	for _, body := range []map[string]string{{"role": store.RoleViewer}, {"status": store.StatusInactive}} {
		if res := admin.do(http.MethodPatch, self, body); res.Code != http.StatusBadRequest {
			t.Fatalf("self change %v = %d", body, res.Code)
		}
	}
	// Renaming yourself is fine.
	if res := admin.do(http.MethodPatch, self, map[string]string{"name": "Boss"}); res.Code != 200 {
		t.Fatalf("self rename = %d", res.Code)
	}

	// With a second admin, demoting the other one works.
	other := s.createUser("admin2@example.com", "s3cret-pass", store.RoleAdmin, store.StatusActive)
	if res := admin.do(http.MethodPatch, "/api/v1/users/"+itoa(other.ID), map[string]string{"role": store.RoleViewer}); res.Code != 200 {
		t.Fatalf("demote other admin = %d %s", res.Code, res.Body.String())
	}
	if n, _ := s.store.CountActiveAdmins(context.Background()); n != 1 {
		t.Fatalf("active admins = %d", n)
	}

	if res := admin.do(http.MethodPatch, path, map[string]string{"role": "owner", "status": "gone"}); res.Code != http.StatusBadRequest {
		t.Fatalf("invalid = %d", res.Code)
	}
	if res := admin.do(http.MethodPatch, "/api/v1/users/999999", map[string]string{"name": "X"}); res.Code != http.StatusNotFound {
		t.Fatalf("unknown = %d", res.Code)
	}
	if res := admin.do(http.MethodPatch, "/api/v1/users/abc", map[string]string{"name": "X"}); res.Code != http.StatusNotFound {
		t.Fatalf("bad id = %d", res.Code)
	}

	s.createUser("dev@example.com", "s3cret-pass", store.RoleDeveloper, store.StatusActive)
	dc := s.client()
	dc.login("dev@example.com", "s3cret-pass")
	if res := dc.do(http.MethodPatch, path, map[string]string{"name": "X"}); res.Code != http.StatusForbidden {
		t.Fatalf("developer patch = %d", res.Code)
	}
}
