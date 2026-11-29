package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"swagger-hub/internal/model"
	"swagger-hub/internal/store"
	"swagger-hub/internal/testutil"
)

func newStore(t *testing.T) (*store.Store, context.Context) {
	t.Helper()
	return store.New(testutil.NewTestDB(t)), context.Background()
}

func mustUser(t *testing.T, s *store.Store, email, role string) *store.User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), store.User{Name: "User " + email, Email: email, PasswordHash: "hash", Role: role})
	if err != nil {
		t.Fatalf("create user %s: %v", email, err)
	}
	return u
}

func mustProject(t *testing.T, s *store.Store, name string, by *int64) *store.Project {
	t.Helper()
	ctx := context.Background()
	slug, err := s.UniqueSlug(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProject(ctx, store.NewProject{
		Name: name, Slug: slug, Description: name + " description", Version: "1.0.0", SourceFormat: "postman",
		RawJSON: []byte(`{"z":1,"a":2}`), SpecJSON: []byte(`{"openapi":"3.0.3"}`), CreatedBy: by,
	})
	if err != nil {
		t.Fatalf("create project %s: %v", name, err)
	}
	return p
}

func ptr[T any](v T) *T { return &v }

func TestUsers(t *testing.T) {
	s, ctx := newStore(t)

	admin := mustUser(t, s, "  Admin@Example.COM ", store.RoleAdmin)
	if admin.Email != "admin@example.com" || admin.Role != store.RoleAdmin || admin.Status != store.StatusActive {
		t.Errorf("created user = %+v", admin)
	}
	viewer, err := s.CreateUser(ctx, store.User{Name: "V", Email: "v@example.com", PasswordHash: "h"})
	if err != nil || viewer.Role != store.RoleViewer {
		t.Fatalf("default role: %+v %v", viewer, err)
	}

	got, err := s.GetUserByEmail(ctx, "ADMIN@example.com")
	if err != nil || got.ID != admin.ID || got.PasswordHash != "hash" {
		t.Errorf("get by email = %+v %v", got, err)
	}
	if _, err := s.GetUserByID(ctx, 999999); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing user err = %v", err)
	}

	_, err = s.CreateUser(ctx, store.User{Name: "Dup", Email: "ADMIN@example.com", PasswordHash: "h"})
	var conflict *store.ConflictError
	if !errors.Is(err, store.ErrConflict) || !errors.As(err, &conflict) || conflict.Field() != "email" {
		t.Errorf("duplicate email err = %v", err)
	}

	updated, err := s.UpdateUser(ctx, viewer.ID, store.UserUpdate{
		Name: ptr("  Vera  "), Role: ptr(store.RoleDeveloper),
		Preferences: &store.Preferences{DefaultEnv: "Staging", JSONIndent: 4},
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "Vera" || updated.Role != store.RoleDeveloper || updated.Email != "v@example.com" ||
		updated.Preferences.DefaultEnv != "Staging" || updated.Preferences.JSONIndent != 4 {
		t.Errorf("partial update = %+v", updated)
	}
	if _, err := s.UpdateUser(ctx, viewer.ID, store.UserUpdate{Role: ptr("owner")}); err == nil {
		t.Error("invalid role should fail the CHECK constraint")
	}

	if err := s.UpdatePassword(ctx, viewer.ID, "new-hash"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePassword(ctx, 999999, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("update password missing user err = %v", err)
	}
	if err := s.TouchLastLogin(ctx, viewer.ID); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.GetUserByID(ctx, viewer.ID); v.PasswordHash != "new-hash" || v.LastLoginAt == nil {
		t.Errorf("after password/login update = %+v", v)
	}

	users, err := s.ListUsers(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("list users = %d %v", len(users), err)
	}
	if n, _ := s.CountUsers(ctx); n != 2 {
		t.Errorf("count users = %d", n)
	}
	if n, _ := s.CountActiveAdmins(ctx); n != 1 {
		t.Errorf("active admins = %d", n)
	}

	b, _ := json.Marshal(admin)
	if strings.Contains(string(b), "hash") {
		t.Errorf("password hash serialized: %s", b)
	}
}

func TestProjectsAndSlugs(t *testing.T) {
	s, ctx := newStore(t)
	u := mustUser(t, s, "dev@example.com", store.RoleDeveloper)

	p1 := mustProject(t, s, "Core Payment API!", &u.ID)
	p2 := mustProject(t, s, "core payment api", &u.ID)
	p3 := mustProject(t, s, "Core-Payment API", nil)
	if p1.Slug != "core-payment-api" || p2.Slug != "core-payment-api-2" || p3.Slug != "core-payment-api-3" {
		t.Errorf("slugs = %s, %s, %s", p1.Slug, p2.Slug, p3.Slug)
	}
	if p1.CreatedByName != u.Name || p3.CreatedBy != nil {
		t.Errorf("created by = %q / %v", p1.CreatedByName, p3.CreatedBy)
	}
	if store.Slugify("  ") != "project" || store.Slugify("Ünïcode — API v2") != "n-code-api-v2" {
		t.Errorf("slugify edge cases = %q %q", store.Slugify("  "), store.Slugify("Ünïcode — API v2"))
	}

	_, err := s.CreateProject(ctx, store.NewProject{Name: "X", Slug: p1.Slug, SourceFormat: "postman"})
	var conflict *store.ConflictError
	if !errors.As(err, &conflict) || conflict.Field() != "slug" {
		t.Errorf("duplicate slug err = %v", err)
	}

	raw, spec, err := s.GetProjectDocuments(ctx, p1.ID)
	if err != nil || string(raw) != `{"z":1,"a":2}` || string(spec) != `{"openapi":"3.0.3"}` {
		t.Errorf("documents = %s / %s / %v", raw, spec, err)
	}

	bySlug, err := s.GetProjectBySlug(ctx, "core-payment-api-2")
	if err != nil || bySlug.ID != p2.ID {
		t.Errorf("by slug = %+v %v", bySlug, err)
	}

	meta, err := s.UpdateProjectMeta(ctx, p1.ID, store.ProjectMetaUpdate{Description: ptr(" New desc ")})
	if err != nil || meta.Description != "New desc" || meta.Name != "Core Payment API!" || !meta.UpdatedAt.After(p1.UpdatedAt) {
		t.Errorf("meta update = %+v %v", meta, err)
	}
	if _, err := s.UpdateProjectMeta(ctx, 999999, store.ProjectMetaUpdate{}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("meta update missing = %v", err)
	}

	err = s.ReplaceProjectSpec(ctx, p2.ID, store.SpecUpdate{Version: "2.0", SourceFormat: "openapi",
		RawJSON: []byte(`{"openapi":"3.0.0"}`), SpecJSON: []byte(`{"openapi":"3.0.0"}`), EndpointCount: 7})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetProject(ctx, p2.ID); got.Version != "2.0" || got.SourceFormat != "openapi" || got.EndpointCount != 7 {
		t.Errorf("after spec replace = %+v", got)
	}

	// Listing: newest first, filters, wildcard escaping.
	all, err := s.ListProjects(ctx, store.ProjectFilter{Access: store.Access{All: true}})
	if err != nil || len(all) != 3 || all[0].ID != p2.ID {
		t.Fatalf("list all = %d, first %v, err %v", len(all), all, err)
	}
	if got, _ := s.ListProjects(ctx, store.ProjectFilter{Access: store.Access{All: true}, Source: "openapi"}); len(got) != 1 || got[0].ID != p2.ID {
		t.Errorf("openapi filter = %v", got)
	}
	if got, _ := s.ListProjects(ctx, store.ProjectFilter{Access: store.Access{All: true}, Source: "postman", Q: "new desc"}); len(got) != 1 || got[0].ID != p1.ID {
		t.Errorf("query filter = %v", got)
	}
	if got, _ := s.ListProjects(ctx, store.ProjectFilter{Access: store.Access{All: true}, Q: "%"}); len(got) != 0 {
		t.Errorf("%% must be literal, got %d results", len(got))
	}
	if got, _ := s.ListProjects(ctx, store.ProjectFilter{Access: store.Access{All: true}, Limit: 2}); len(got) != 2 {
		t.Errorf("limit = %d", len(got))
	}

	if err := s.DeleteProject(ctx, p3.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProject(ctx, p3.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("second delete = %v", err)
	}
}

func TestEndpointsRoundTripAndCounts(t *testing.T) {
	s, ctx := newStore(t)
	p := mustProject(t, s, "Endpoints", nil)

	eps := []model.Endpoint{
		{
			FolderTag: "Charges", Method: "POST", Path: "/charges", Summary: "Create", SortOrder: 0,
			Headers: []model.Param{{Name: "Authorization", In: "header", Required: true, Default: "Bearer {{token}}"}},
			Params:  nil,
			Body: &model.Body{ContentType: "application/json",
				Example: json.RawMessage(`{"zeta":1,"alpha":"<file>","mid":{"b":2,"a":1}}`),
				Schema:  map[string]any{"type": "object"}},
			Responses: []model.Response{{Status: "201", Description: "Created", ContentType: "application/json",
				Example: json.RawMessage(`{"id":"ch_1","amount":4900}`)}},
			Auth: &model.Auth{Type: model.AuthBearer, Name: "bearerAuth"},
		},
		{FolderTag: "Charges", Method: "GET", Path: "/charges/{id}", Summary: "Get", SortOrder: 1,
			Params: []model.Param{{Name: "id", In: "path", Required: true}}},
		{FolderTag: "General", Method: "GET", Path: "/health", Summary: "Health", SortOrder: 2},
	}
	if err := s.WithTx(ctx, func(tx *store.Store) error { return tx.ReplaceEndpoints(ctx, p.ID, eps) }); err != nil {
		t.Fatal(err)
	}

	got, err := s.ListEndpoints(ctx, p.ID)
	if err != nil || len(got) != 3 {
		t.Fatalf("list endpoints = %d %v", len(got), err)
	}
	first := got[0]
	// Example key order and unescaped "<file>" survive the round trip through the json column.
	if string(first.Body.Example) != `{"zeta":1,"alpha":"<file>","mid":{"b":2,"a":1}}` {
		t.Errorf("body example = %s", first.Body.Example)
	}
	if string(first.Responses[0].Example) != `{"id":"ch_1","amount":4900}` {
		t.Errorf("response example = %s", first.Responses[0].Example)
	}
	if first.Auth == nil || first.Auth.Type != model.AuthBearer || first.Headers[0].Default != "Bearer {{token}}" {
		t.Errorf("auth/headers = %+v %+v", first.Auth, first.Headers)
	}
	if first.Params == nil || len(first.Params) != 0 {
		t.Errorf("nil params should come back as empty slice: %#v", first.Params)
	}
	if got[2].Body != nil || got[2].Auth != nil || got[2].Responses == nil {
		t.Errorf("NULL body/auth handling = %+v", got[2])
	}
	if got[1].ID == 0 || got[1].ProjectID != p.ID || got[1].Params[0].Name != "id" {
		t.Errorf("second endpoint = %+v", got[1])
	}

	counts, err := s.MethodCounts(ctx, p.ID)
	if err != nil || counts["GET"] != 2 || counts["POST"] != 1 {
		t.Errorf("method counts = %v %v", counts, err)
	}
	list, _ := s.ListProjects(ctx, store.ProjectFilter{Access: store.Access{All: true}})
	if list[0].MethodCounts["GET"] != 2 {
		t.Errorf("list method counts = %v", list[0].MethodCounts)
	}

	// Replace swaps the whole set.
	if err := s.ReplaceEndpoints(ctx, p.ID, eps[2:]); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListEndpoints(ctx, p.ID); len(got) != 1 || got[0].Path != "/health" {
		t.Errorf("after replace = %+v", got)
	}
	if err := s.ReplaceEndpoints(ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListEndpoints(ctx, p.ID); len(got) != 0 {
		t.Errorf("after replace with none = %d", len(got))
	}
}

func TestWithTxRollsBack(t *testing.T) {
	s, ctx := newStore(t)
	p := mustProject(t, s, "Tx", nil)
	if err := s.ReplaceEndpoints(ctx, p.ID, []model.Endpoint{{Method: "GET", Path: "/keep"}}); err != nil {
		t.Fatal(err)
	}

	boom := errors.New("boom")
	err := s.WithTx(ctx, func(tx *store.Store) error {
		if err := tx.ReplaceEndpoints(ctx, p.ID, []model.Endpoint{{Method: "GET", Path: "/new"}}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if got, _ := s.ListEndpoints(ctx, p.ID); len(got) != 1 || got[0].Path != "/keep" {
		t.Errorf("transaction not rolled back: %+v", got)
	}
}

func TestEnvironments(t *testing.T) {
	s, ctx := newStore(t)
	p := mustProject(t, s, "Envs", nil)

	dev, err := s.CreateEnv(ctx, store.Environment{ProjectID: p.ID, Name: " Development ", BaseURL: "https://dev.example.com",
		IsActive: true, Variables: []model.Variable{{Key: "token", Value: "t1", Secret: true}}})
	if err != nil {
		t.Fatal(err)
	}
	staging, err := s.CreateEnv(ctx, store.Environment{ProjectID: p.ID, Name: "Staging"})
	if err != nil {
		t.Fatal(err)
	}
	prod, err := s.CreateEnv(ctx, store.Environment{ProjectID: p.ID, Name: "Production"})
	if err != nil {
		t.Fatal(err)
	}
	if dev.Name != "Development" || dev.SortOrder != 0 || staging.SortOrder != 1 || prod.SortOrder != 2 {
		t.Errorf("names/order = %q %d %d %d", dev.Name, dev.SortOrder, staging.SortOrder, prod.SortOrder)
	}
	if staging.Variables == nil || staging.DefaultHeaders == nil {
		t.Error("empty variables/headers should be empty slices")
	}

	_, err = s.CreateEnv(ctx, store.Environment{ProjectID: p.ID, Name: "Staging"})
	var conflict *store.ConflictError
	if !errors.As(err, &conflict) || conflict.Field() != "env_name" {
		t.Errorf("duplicate env name err = %v", err)
	}

	// Creating an active environment deactivates the previous one.
	qa, err := s.CreateEnv(ctx, store.Environment{ProjectID: p.ID, Name: "QA", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	if active, _ := s.GetActiveEnv(ctx, p.ID); active.ID != qa.ID {
		t.Errorf("active after create = %v", active.Name)
	}

	if err := s.ActivateEnv(ctx, p.ID, staging.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ActivateEnv(ctx, p.ID, staging.ID); err != nil {
		t.Errorf("re-activating the active env should be a no-op: %v", err)
	}
	envs, _ := s.ListEnvs(ctx, p.ID)
	activeCount := 0
	for _, e := range envs {
		if e.IsActive {
			activeCount++
			if e.ID != staging.ID {
				t.Errorf("wrong active env %s", e.Name)
			}
		}
	}
	if activeCount != 1 {
		t.Errorf("active count = %d", activeCount)
	}
	other := mustProject(t, s, "Other", nil)
	if err := s.ActivateEnv(ctx, other.ID, staging.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("activate env of another project = %v", err)
	}

	// Update replaces fields; headers round-trip.
	staging.BaseURL = "https://staging.example.com"
	staging.DefaultHeaders = []model.HeaderKV{{Key: "Accept", Value: "application/json", Enabled: true}}
	up, err := s.UpdateEnv(ctx, *staging)
	if err != nil || up.BaseURL != "https://staging.example.com" || len(up.DefaultHeaders) != 1 || !up.DefaultHeaders[0].Enabled {
		t.Errorf("update env = %+v %v", up, err)
	}

	// Merge only adds new keys.
	added, err := s.MergeVariables(ctx, p.ID, dev.ID, []model.Variable{{Key: "token", Value: "OVERWRITE"}, {Key: "user_id", Value: "u1"}, {Key: ""}})
	if err != nil || added != 1 {
		t.Fatalf("merge added = %d %v", added, err)
	}
	devNow, _ := s.GetEnv(ctx, p.ID, dev.ID)
	if len(devNow.Variables) != 2 || devNow.Variables[0].Value != "t1" || !devNow.Variables[0].Secret || devNow.Variables[1].Key != "user_id" {
		t.Errorf("merged vars = %+v", devNow.Variables)
	}

	if err := s.SetBaseURLIfEmpty(ctx, p.ID, prod.ID, "https://api.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBaseURLIfEmpty(ctx, p.ID, dev.ID, "https://ignored.example.com"); err != nil {
		t.Fatal(err)
	}
	prodNow, _ := s.GetEnv(ctx, p.ID, prod.ID)
	devNow, _ = s.GetEnv(ctx, p.ID, dev.ID)
	if prodNow.BaseURL != "https://api.example.com" || devNow.BaseURL != "https://dev.example.com" {
		t.Errorf("base url fill = %q / %q", prodNow.BaseURL, devNow.BaseURL)
	}

	// Deleting the active env activates the first remaining one; the last env cannot be deleted.
	if err := s.DeleteEnv(ctx, p.ID, staging.ID); err != nil {
		t.Fatal(err)
	}
	if active, _ := s.GetActiveEnv(ctx, p.ID); active.ID != dev.ID {
		t.Errorf("active after deleting active = %s", active.Name)
	}
	for _, id := range []int64{prod.ID, qa.ID} {
		if err := s.DeleteEnv(ctx, p.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteEnv(ctx, p.ID, dev.ID); !errors.Is(err, store.ErrLastEnvironment) {
		t.Errorf("delete last env = %v", err)
	}
	if err := s.DeleteEnv(ctx, p.ID, 999999); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("delete missing env = %v", err)
	}
}

func TestImportsDashboardAndSearch(t *testing.T) {
	s, ctx := newStore(t)
	u := mustUser(t, s, "dev@example.com", store.RoleDeveloper)
	pay := mustProject(t, s, "Core Payment API", &u.ID)
	auth := mustProject(t, s, "User Auth Service", nil)

	if err := s.ReplaceEndpoints(ctx, pay.ID, []model.Endpoint{
		{Method: "POST", Path: "/charges", Summary: "Create charge", SortOrder: 0},
		{Method: "GET", Path: "/charges/{id}", Summary: "Get charge", SortOrder: 1},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceEndpoints(ctx, auth.ID, []model.Endpoint{
		{Method: "POST", Path: "/login", Summary: "Log in (payment users too)", SortOrder: 0},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateEnv(ctx, store.Environment{ProjectID: pay.ID, Name: "Development", IsActive: true}); err != nil {
		t.Fatal(err)
	}

	for _, p := range []*store.Project{pay, auth} {
		if _, err := s.CreateImport(ctx, store.Import{ProjectID: p.ID, Version: "1.0.0", SourceFormat: "postman", EndpointCount: 2, ImportedBy: &u.ID}); err != nil {
			t.Fatal(err)
		}
	}
	imports, err := s.ListRecentImports(ctx, store.Access{All: true}, 10)
	if err != nil || len(imports) != 2 || imports[0].ProjectName != "User Auth Service" || imports[0].ImportedByName != u.Name {
		t.Errorf("recent imports = %+v %v", imports, err)
	}

	counts, err := s.DashboardCounts(ctx, store.Access{All: true})
	want := store.DashboardCounts{Projects: 2, Endpoints: 3, RecentImports: 2, ActiveEnvironments: 1}
	if err != nil || counts != want {
		t.Errorf("dashboard counts = %+v, want %+v (%v)", counts, want, err)
	}
	if top, _ := s.TopProjects(ctx, store.Access{All: true}, 1); len(top) != 1 {
		t.Errorf("top projects = %d", len(top))
	}

	hits, err := s.Search(ctx, store.Access{All: true}, "payment", 20)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, h := range hits {
		kinds = append(kinds, h.Kind+":"+h.ProjectName+":"+h.Path)
	}
	if got := strings.Join(kinds, "|"); got != "project:Core Payment API:|endpoint:User Auth Service:/login" {
		t.Errorf("search payment = %s", got)
	}
	if hits, _ := s.Search(ctx, store.Access{All: true}, "/charges", 1); len(hits) != 1 || hits[0].Kind != "endpoint" || hits[0].Method != "POST" {
		t.Errorf("search limit/order = %+v", hits)
	}
}
