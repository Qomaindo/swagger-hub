package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"swagger-hub/internal/importer"
	"swagger-hub/internal/model"
	"swagger-hub/internal/store"
)

// seedProject stores a parsed importer fixture as a project with Development and Staging environments.
func (s *testServer) seedProject(name, fixture, format string) *store.Project {
	s.t.Helper()
	ctx := context.Background()
	raw, err := os.ReadFile("../importer/testdata/" + fixture)
	if err != nil {
		s.t.Fatal(err)
	}
	res, err := importer.Parse(raw)
	if err != nil {
		s.t.Fatal(err)
	}
	slug, _ := s.store.UniqueSlug(ctx, name)
	p, err := s.store.CreateProject(ctx, store.NewProject{
		Name: name, Slug: slug, Description: name + " docs", Version: res.Version, SourceFormat: format,
		RawJSON: raw, SpecJSON: res.Spec, EndpointCount: len(res.Endpoints),
	})
	if err != nil {
		s.t.Fatal(err)
	}
	if err := s.store.ReplaceEndpoints(ctx, p.ID, res.Endpoints); err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.store.CreateEnv(ctx, store.Environment{ProjectID: p.ID, Name: "Development", BaseURL: res.EnvSeed.BaseURL,
		IsActive: true, Variables: append(res.EnvSeed.Vars, model.Variable{Key: "super_secret", Value: "do-not-export", Secret: true})}); err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.store.CreateEnv(ctx, store.Environment{ProjectID: p.ID, Name: "Staging"}); err != nil {
		s.t.Fatal(err)
	}
	return p
}

func TestProjectListAndDetail(t *testing.T) {
	s := newTestServer(t)
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	pay := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	pets := s.seedProject("Pet Store", "openapi_basic.json", "openapi")
	c := s.client()
	c.login("viewer@example.com", "s3cret-pass")

	var list []store.ProjectSummary
	res := c.do(http.MethodGet, "/api/v1/projects", nil)
	res.decode(t, &list)
	if res.Code != 200 || len(list) != 2 || list[0].ID != pets.ID {
		t.Fatalf("list = %d %+v", res.Code, list)
	}
	if list[1].MethodCounts["GET"] != 2 || list[1].EnvCount != 2 || list[1].EndpointCount != 5 {
		t.Errorf("summary = %+v", list[1])
	}

	c.do(http.MethodGet, "/api/v1/projects?source=postman", nil).decode(t, &list)
	if len(list) != 1 || list[0].ID != pay.ID {
		t.Errorf("source filter = %+v", list)
	}
	c.do(http.MethodGet, "/api/v1/projects?q=pet", nil).decode(t, &list)
	if len(list) != 1 || list[0].ID != pets.ID {
		t.Errorf("q filter = %+v", list)
	}
	if res := c.do(http.MethodGet, "/api/v1/projects?source=yaml", nil); res.Code != 400 {
		t.Errorf("bad source = %d", res.Code)
	}

	var detail projectDetail
	res = c.do(http.MethodGet, "/api/v1/projects/"+itoa(pay.ID), nil)
	res.decode(t, &detail)
	if res.Code != 200 || detail.Name != "Core Payment API" || detail.MethodCounts["POST"] != 2 || len(detail.Environments) != 2 {
		t.Errorf("detail = %d %+v", res.Code, detail)
	}
	if !detail.Environments[0].IsActive || detail.Environments[0].BaseURL != "https://api.example.com/v2" {
		t.Errorf("env summary = %+v", detail.Environments)
	}
	if strings.Contains(res.Body.String(), "do-not-export") || strings.Contains(res.Body.String(), "variables") {
		t.Errorf("project detail must not include environment variables: %s", res.Body.String())
	}

	for _, path := range []string{"/api/v1/projects/999999", "/api/v1/projects/abc", "/api/v1/projects/-1", "/api/v1/projects/999999/endpoints"} {
		if res := c.do(http.MethodGet, path, nil); res.Code != http.StatusNotFound {
			t.Errorf("%s = %d", path, res.Code)
		}
	}
}

func TestProjectEndpointsGrouped(t *testing.T) {
	s := newTestServer(t)
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	pay := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	c := s.client()
	c.login("viewer@example.com", "s3cret-pass")

	var resp endpointsResponse
	res := c.do(http.MethodGet, "/api/v1/projects/"+itoa(pay.ID)+"/endpoints", nil)
	res.decode(t, &resp)
	if res.Code != 200 || resp.Total != 5 || resp.MethodCounts["PUT"] != 1 {
		t.Fatalf("endpoints = %d total=%d counts=%v", res.Code, resp.Total, resp.MethodCounts)
	}
	var names []string
	for _, g := range resp.Tags {
		names = append(names, g.Name)
	}
	if strings.Join(names, "|") != "Charges|Charges / Refunds|General" {
		t.Errorf("tag order = %v", names)
	}
	charges := resp.Tags[0].Endpoints
	if len(charges) != 2 || charges[0].Path != "/charges" || charges[1].Path != "/charges/{charge_id}" {
		t.Errorf("charges group = %+v", charges)
	}
	// The stored example keeps the author's key order end to end.
	if !strings.Contains(res.Body.String(), `"example":{"amount":4900,"currency":"usd","customer_id":"{{customer_id}}"}`) {
		t.Errorf("example key order lost: %s", res.Body.String())
	}
}

func TestProjectPatchAndDeletePermissions(t *testing.T) {
	s := newTestServer(t)
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	s.createUser("dev@example.com", "s3cret-pass", store.RoleDeveloper, store.StatusActive)
	p := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	path := "/api/v1/projects/" + itoa(p.ID)

	viewer := s.client()
	viewer.login("viewer@example.com", "s3cret-pass")
	if res := viewer.do(http.MethodPatch, path, map[string]string{"name": "Hacked"}); res.Code != http.StatusForbidden {
		t.Errorf("viewer patch = %d", res.Code)
	}
	if res := viewer.do(http.MethodDelete, path, nil); res.Code != http.StatusForbidden {
		t.Errorf("viewer delete = %d", res.Code)
	}

	dev := s.client()
	dev.login("dev@example.com", "s3cret-pass")
	res := dev.do(http.MethodPatch, path, map[string]string{"name": " Payments v3 ", "version": "3.0.0"})
	var detail projectDetail
	res.decode(t, &detail)
	if res.Code != 200 || detail.Name != "Payments v3" || detail.Version != "3.0.0" || detail.Description != "Core Payment API docs" {
		t.Errorf("dev patch = %d %+v", res.Code, detail)
	}
	if detail.Slug != p.Slug {
		t.Errorf("renaming must keep the slug stable: %q -> %q", p.Slug, detail.Slug)
	}

	bad := dev.do(http.MethodPatch, path, map[string]string{"name": "", "version": strings.Repeat("9", 51)})
	if e := bad.apiError(t); bad.Code != 400 || e.Fields["name"] == "" || e.Fields["version"] == "" {
		t.Errorf("patch validation = %d %+v", bad.Code, e)
	}

	// Like deleting a repository, deleting a project is for admins only, editors included.
	if res := dev.do(http.MethodDelete, path, nil); res.Code != http.StatusForbidden {
		t.Errorf("dev delete = %d", res.Code)
	}
	s.createUser("admin@example.com", "s3cret-pass", store.RoleAdmin, store.StatusActive)
	admin := s.client()
	admin.login("admin@example.com", "s3cret-pass")
	if res := admin.do(http.MethodDelete, path, nil); res.Code != http.StatusNoContent {
		t.Errorf("admin delete = %d", res.Code)
	}
	if res := admin.do(http.MethodDelete, path, nil); res.Code != http.StatusNotFound {
		t.Errorf("second delete = %d", res.Code)
	}
}

func TestProjectExport(t *testing.T) {
	s := newTestServer(t)
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	p := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	c := s.client()
	c.login("viewer@example.com", "s3cret-pass")

	// A plain link click: GET without the X-Requested-With header must work.
	c.noXHR = true
	res := c.do(http.MethodGet, "/api/v1/projects/"+itoa(p.ID)+"/export", nil)
	if res.Code != 200 {
		t.Fatalf("export = %d %s", res.Code, res.Body.String())
	}
	if cd := res.Header().Get("Content-Disposition"); cd != `attachment; filename="core-payment-api-2.4.0.openapi.json"` {
		t.Errorf("content disposition = %q", cd)
	}
	if !strings.HasPrefix(res.Header().Get("Content-Type"), "application/json") {
		t.Errorf("content type = %q", res.Header().Get("Content-Type"))
	}

	body := res.Body.String()
	for _, secret := range []string{"do-not-export", "tok_123", "secret-literal"} {
		if strings.Contains(body, secret) {
			t.Errorf("export leaked %q", secret)
		}
	}
	var spec struct {
		OpenAPI string `json:"openapi"`
		Info    struct{ Title, Version string }
		Servers []struct{ URL, Description string }
		Paths   map[string]any
	}
	if err := json.Unmarshal(res.Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	if spec.OpenAPI != "3.0.3" || spec.Info.Title != "Core Payment API" || len(spec.Paths) != 5 {
		t.Errorf("spec = %+v", spec)
	}
	// Only environments with a base URL become servers.
	if len(spec.Servers) != 1 || spec.Servers[0].Description != "Development" {
		t.Errorf("servers = %+v", spec.Servers)
	}

	// The exported file imports back cleanly.
	again, err := importer.Parse(res.Body.Bytes())
	if err != nil || len(again.Endpoints) != 5 {
		t.Errorf("re-import of export = %v, %d endpoints", err, len(again.Endpoints))
	}
}
