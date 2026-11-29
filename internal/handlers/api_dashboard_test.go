package handlers

import (
	"context"
	"net/http"
	"testing"

	"swagger-hub/internal/store"
)

func TestDashboardSummary(t *testing.T) {
	s := newTestServer(t)
	pay := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	pets := s.seedProject("Pet Store", "openapi_basic.json", "openapi")
	viewer := s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	ctx := context.Background()
	if _, err := s.store.CreateImport(ctx, store.Import{ProjectID: pay.ID, Version: "1.0.0", SourceFormat: "postman", EndpointCount: 5, ImportedBy: &viewer.ID}); err != nil {
		t.Fatal(err)
	}
	c := s.client()
	c.login("viewer@example.com", "s3cret-pass")

	var d dashboardResponse
	res := c.do(http.MethodGet, "/api/v1/dashboard/summary", nil)
	res.decode(t, &d)
	if res.Code != 200 {
		t.Fatalf("summary = %d %s", res.Code, res.Body.String())
	}
	want := store.DashboardCounts{Projects: 2, Endpoints: pay.EndpointCount + pets.EndpointCount, RecentImports: 1, ActiveEnvironments: 2}
	if d.Counts != want {
		t.Fatalf("counts = %+v, want %+v", d.Counts, want)
	}
	if len(d.RecentImports) != 1 || d.RecentImports[0].ProjectName != "Core Payment API" {
		t.Fatalf("recent imports = %+v", d.RecentImports)
	}
	if len(d.TopProjects) != 2 {
		t.Fatalf("top projects = %+v", d.TopProjects)
	}

	if res := s.client().do(http.MethodGet, "/api/v1/dashboard/summary", nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d", res.Code)
	}
}

func TestSearch(t *testing.T) {
	s := newTestServer(t)
	pay := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	s.seedProject("Pet Store", "openapi_basic.json", "openapi")
	c := devClient(t, s)

	var hits []store.SearchHit
	res := c.do(http.MethodGet, "/api/v1/search?q=c", nil)
	if res.Code != 200 || res.Body.String() != "[]" {
		t.Fatalf("short query = %d %s", res.Code, res.Body.String())
	}

	res = c.do(http.MethodGet, "/api/v1/search?q=payment", nil)
	res.decode(t, &hits)
	if len(hits) == 0 || hits[0].Kind != "project" || hits[0].ProjectID != pay.ID {
		t.Fatalf("project search = %+v", hits)
	}

	res = c.do(http.MethodGet, "/api/v1/search?q=%2Fcharges", nil)
	res.decode(t, &hits)
	if len(hits) == 0 {
		t.Fatal("no endpoint hits")
	}
	for _, h := range hits {
		if h.Kind != "endpoint" || h.ProjectID != pay.ID || h.Method == "" {
			t.Fatalf("endpoint hit = %+v", h)
		}
	}

	// LIKE wildcards are matched literally.
	res = c.do(http.MethodGet, "/api/v1/search?q=%25%25", nil)
	res.decode(t, &hits)
	if len(hits) != 0 {
		t.Fatalf("wildcard search = %+v", hits)
	}
}
