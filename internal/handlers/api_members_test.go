package handlers

import (
	"net/http"
	"strings"
	"testing"

	"swagger-hub/internal/service"
	"swagger-hub/internal/store"
)

// accessServer is a test server where only real memberships grant access.
func accessServer(t *testing.T) (*testServer, map[string]*client) {
	t.Helper()
	s := newTestServer(t)
	s.legacyAccess = false
	clients := map[string]*client{}
	for name, role := range map[string]string{
		"admin": store.RoleAdmin, "creator": store.RoleDeveloper, "outsider": store.RoleDeveloper, "viewer": store.RoleViewer,
	} {
		s.createUser(name+"@example.com", "s3cret-pass", role, store.StatusActive)
		c := s.client()
		c.login(name+"@example.com", "s3cret-pass")
		clients[name] = c
	}
	return s, clients
}

func userID(t *testing.T, s *testServer, email string) int64 {
	t.Helper()
	u, err := s.store.GetUserByEmail(t.Context(), email)
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func TestProjectAccessFollowsMembership(t *testing.T) {
	s, c := accessServer(t)

	// A developer creates a project and becomes its editor.
	res := c["creator"].do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": string(fixture(t, "openapi_basic.json")), "name": "Pet Store"})
	var created service.ImportResult
	res.decode(t, &created)
	if res.Code != http.StatusCreated {
		t.Fatalf("import = %d %s", res.Code, res.Body.String())
	}
	base := "/api/v1/projects/" + itoa(created.ProjectID)

	var detail projectDetail
	c["creator"].do(http.MethodGet, base, nil).decode(t, &detail)
	if detail.MyRole != store.ProjectRoleEditor || detail.CanManage {
		t.Errorf("creator detail role = %q manage=%v", detail.MyRole, detail.CanManage)
	}

	// Someone who is not a member cannot tell the project exists.
	out := c["outsider"]
	var list []store.ProjectSummary
	out.do(http.MethodGet, "/api/v1/projects", nil).decode(t, &list)
	if len(list) != 0 {
		t.Errorf("outsider list = %+v", list)
	}
	for _, path := range []string{base, base + "/endpoints", base + "/environments", base + "/export", base + "/members"} {
		if res := out.do(http.MethodGet, path, nil); res.Code != http.StatusNotFound {
			t.Errorf("outsider GET %s = %d", path, res.Code)
		}
	}
	if res := out.do(http.MethodPatch, base, map[string]string{"name": "x"}); res.Code != http.StatusNotFound {
		t.Errorf("outsider patch = %d", res.Code)
	}
	if res := out.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": string(fixture(t, "openapi_basic.json")), "project_id": created.ProjectID}); res.Code != http.StatusNotFound {
		t.Errorf("outsider re-import = %d", res.Code)
	}
	var hits []store.SearchHit
	out.do(http.MethodGet, "/api/v1/search?q=pet", nil).decode(t, &hits)
	if len(hits) != 0 {
		t.Errorf("outsider search = %+v", hits)
	}
	var dash dashboardResponse
	out.do(http.MethodGet, "/api/v1/dashboard/summary", nil).decode(t, &dash)
	if dash.Counts.Projects != 0 || dash.Counts.Endpoints != 0 || len(dash.RecentImports) != 0 || len(dash.TopProjects) != 0 {
		t.Errorf("outsider dashboard = %+v", dash)
	}
	out.noXHR = true
	if res := out.do(http.MethodGet, "/projects/"+itoa(created.ProjectID), nil); res.Code != http.StatusNotFound {
		t.Errorf("outsider page = %d", res.Code)
	}
	out.noXHR = false

	// Only admins manage members, even the project's own editor cannot.
	viewerID := userID(t, s, "viewer@example.com")
	if res := c["creator"].do(http.MethodPost, base+"/members", map[string]any{"user_id": viewerID, "role": "viewer"}); res.Code != http.StatusForbidden {
		t.Errorf("editor add member = %d", res.Code)
	}

	admin := c["admin"]
	c["admin"].do(http.MethodGet, base, nil).decode(t, &detail)
	if detail.MyRole != store.ProjectRoleEditor || !detail.CanManage {
		t.Errorf("admin detail role = %q manage=%v", detail.MyRole, detail.CanManage)
	}
	res = admin.do(http.MethodPost, base+"/members", map[string]any{"user_id": viewerID, "role": "viewer"})
	var m store.Member
	res.decode(t, &m)
	if res.Code != http.StatusCreated || m.Role != "viewer" || m.Email != "viewer@example.com" {
		t.Fatalf("add member = %d %+v", res.Code, m)
	}
	if res := admin.do(http.MethodPost, base+"/members", map[string]any{"user_id": viewerID, "role": "viewer"}); res.Code != http.StatusBadRequest || res.apiError(t).Fields["user_id"] == "" {
		t.Errorf("duplicate member = %d", res.Code)
	}
	if res := admin.do(http.MethodPost, base+"/members", map[string]any{"user_id": userID(t, s, "admin@example.com"), "role": "viewer"}); res.Code != http.StatusBadRequest {
		t.Errorf("admin as member = %d", res.Code)
	}
	if res := admin.do(http.MethodPost, base+"/members", map[string]any{"user_id": viewerID, "role": "owner"}); res.Code != http.StatusBadRequest || res.apiError(t).Fields["role"] == "" {
		t.Errorf("bad role = %d", res.Code)
	}

	// A project viewer reads but cannot change anything.
	v := c["viewer"]
	v.do(http.MethodGet, base, nil).decode(t, &detail)
	if detail.MyRole != store.ProjectRoleViewer {
		t.Errorf("viewer role = %q", detail.MyRole)
	}
	for _, path := range []string{base + "/endpoints", base + "/environments", base + "/export", base + "/members"} {
		if res := v.do(http.MethodGet, path, nil); res.Code != http.StatusOK {
			t.Errorf("viewer GET %s = %d", path, res.Code)
		}
	}
	if res := v.do(http.MethodGet, base+"/environments?reveal=1", nil); res.Code != http.StatusForbidden {
		t.Errorf("viewer reveal = %d", res.Code)
	}
	if res := v.do(http.MethodPatch, base, map[string]string{"name": "x"}); res.Code != http.StatusForbidden {
		t.Errorf("viewer patch = %d", res.Code)
	}
	if res := v.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": string(fixture(t, "openapi_basic.json")), "project_id": created.ProjectID}); res.Code != http.StatusForbidden {
		t.Errorf("viewer re-import = %d", res.Code)
	}
	if res := v.do(http.MethodPost, "/api/v1/projects/import/preview", map[string]any{"raw": string(fixture(t, "openapi_basic.json"))}); res.Code != http.StatusForbidden {
		t.Errorf("viewer preview = %d", res.Code)
	}

	// Promoted to editor, the same person (still a global viewer) may edit and re-import,
	// but still not create projects.
	if res := admin.do(http.MethodPatch, base+"/members/"+itoa(viewerID), map[string]string{"role": "editor"}); res.Code != http.StatusOK {
		t.Fatalf("promote = %d %s", res.Code, res.Body.String())
	}
	if res := v.do(http.MethodPatch, base, map[string]string{"name": "Pet Store v2"}); res.Code != http.StatusOK {
		t.Errorf("editor patch = %d %s", res.Code, res.Body.String())
	}
	if res := v.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": string(fixture(t, "openapi_basic.json")), "project_id": created.ProjectID}); res.Code != http.StatusOK {
		t.Errorf("editor re-import = %d %s", res.Code, res.Body.String())
	}
	if res := v.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": string(fixture(t, "openapi_basic.json"))}); res.Code != http.StatusForbidden {
		t.Errorf("global viewer create = %d", res.Code)
	}
	if res := v.do(http.MethodDelete, base, nil); res.Code != http.StatusForbidden {
		t.Errorf("editor delete project = %d", res.Code)
	}

	var members []store.Member
	v.do(http.MethodGet, base+"/members", nil).decode(t, &members)
	var emails []string
	for _, m := range members {
		emails = append(emails, m.Email+":"+m.Role)
	}
	if got := strings.Join(emails, ","); got != "creator@example.com:editor,viewer@example.com:editor" {
		t.Errorf("members = %s", got)
	}

	// Removed, the project disappears again.
	if res := admin.do(http.MethodDelete, base+"/members/"+itoa(viewerID), nil); res.Code != http.StatusNoContent {
		t.Fatalf("remove = %d", res.Code)
	}
	if res := v.do(http.MethodGet, base, nil); res.Code != http.StatusNotFound {
		t.Errorf("removed member GET = %d", res.Code)
	}
	if res := admin.do(http.MethodDelete, base+"/members/"+itoa(viewerID), nil); res.Code != http.StatusNotFound {
		t.Errorf("remove twice = %d", res.Code)
	}
}

func TestProjectPageRoleInBoot(t *testing.T) {
	s, c := accessServer(t)
	res := c["creator"].do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": string(fixture(t, "openapi_basic.json"))})
	var created service.ImportResult
	res.decode(t, &created)
	path := "/projects/" + itoa(created.ProjectID)

	if err := s.store.AddMember(t.Context(), created.ProjectID, userID(t, s, "viewer@example.com"), store.ProjectRoleViewer, 0); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]string{
		"creator": {`"project_role":"editor"`, `"can_manage":false`, `data-action="import" data-project-id`, `id="import-modal"`},
		"viewer":  {`"project_role":"viewer"`, `id="tab-members"`},
		"admin":   {`"project_role":"editor"`, `"can_manage":true`},
	} {
		body := c[name].do(http.MethodGet, path, nil).Body.String()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s page missing %s", name, w)
			}
		}
	}
	// A global viewer with only a viewer membership gets no Re-import button or import dialog.
	if body := c["viewer"].do(http.MethodGet, path, nil).Body.String(); strings.Contains(body, `id="import-modal"`) || strings.Contains(body, `data-project-id`) {
		t.Error("viewer page should not offer re-import")
	}
}
