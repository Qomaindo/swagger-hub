package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"swagger-hub/internal/model"
	"swagger-hub/internal/store"
)

// A Postman environment export shaped like a real one; secrets are left empty, as Postman does.
const envExport = `{
  "name": "Shop local",
  "values": [
    {"key": "baseUrl", "value": "http://localhost:8090", "type": "default", "enabled": true},
    {"key": "email", "value": "qa@example.com", "type": "default", "enabled": true},
    {"key": "password", "value": "", "type": "secret", "enabled": true},
    {"key": "token", "value": "file-token", "type": "secret", "enabled": true},
    {"key": "bad key", "value": "x", "enabled": true}
  ],
  "_postman_variable_scope": "environment"
}`

type envImportResult struct {
	File struct {
		Name      string           `json:"name"`
		BaseURL   string           `json:"base_url"`
		Variables []model.Variable `json:"variables"`
		Warnings  []string         `json:"warnings"`
	} `json:"file"`
	Environment *store.Environment `json:"environment"`
	Added       int                `json:"added"`
	Updated     int                `json:"updated"`
	Kept        int                `json:"kept"`
}

func TestImportEnvironmentPreviewAndCreate(t *testing.T) {
	s := newTestServer(t)
	p := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	dev := devClient(t, s)
	ctx := context.Background()
	path := "/api/v1/projects/" + itoa(p.ID) + "/environments/import"
	before, _ := s.store.ListEnvs(ctx, p.ID)

	// Preview parses and masks secrets but saves nothing.
	var prev envImportResult
	res := dev.do(http.MethodPost, path, map[string]any{"raw": envExport, "preview": true})
	res.decode(t, &prev)
	if res.Code != 200 || prev.File.Name != "Shop local" || prev.File.BaseURL != "http://localhost:8090" || len(prev.File.Variables) != 4 {
		t.Fatalf("preview = %d %s", res.Code, res.Body.String())
	}
	if strings.Contains(res.Body.String(), "file-token") {
		t.Error("preview leaked a secret value")
	}
	if !strings.Contains(strings.Join(prev.File.Warnings, " "), "bad key") {
		t.Errorf("invalid key not reported: %v", prev.File.Warnings)
	}
	if after, _ := s.store.ListEnvs(ctx, p.ID); len(after) != len(before) {
		t.Fatal("preview created an environment")
	}

	// Create uses the file's name unless one is given.
	var created envImportResult
	res = dev.do(http.MethodPost, path, map[string]any{"raw": envExport})
	res.decode(t, &created)
	if res.Code != http.StatusCreated || created.Environment == nil || created.Environment.Name != "Shop local" || created.Added != 4 {
		t.Fatalf("create = %d %s", res.Code, res.Body.String())
	}
	env, _ := s.store.GetEnv(ctx, p.ID, created.Environment.ID)
	if env.BaseURL != "http://localhost:8090" || env.IsActive {
		t.Errorf("created env = %+v", env)
	}
	if v := findVar(env.Variables, "token"); v == nil || v.Value != "file-token" || !v.Secret {
		t.Errorf("token = %+v", v)
	}

	// The same name again is a conflict; a different name works.
	if res := dev.do(http.MethodPost, path, map[string]any{"raw": envExport}); res.Code != http.StatusConflict {
		t.Errorf("duplicate name = %d %s", res.Code, res.Body.String())
	}
	if res := dev.do(http.MethodPost, path, map[string]any{"raw": envExport, "env_name": "QA copy"}); res.Code != http.StatusCreated {
		t.Errorf("named create = %d %s", res.Code, res.Body.String())
	}
}

func TestImportEnvironmentMerge(t *testing.T) {
	s := newTestServer(t)
	p := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	other := s.seedProject("Pet Store", "openapi_basic.json", "openapi")
	dev := devClient(t, s)
	ctx := context.Background()
	path := "/api/v1/projects/" + itoa(p.ID) + "/environments/import"

	envs, _ := s.store.ListEnvs(ctx, p.ID)
	target := envs[0]
	target.Variables = []model.Variable{
		{Key: "password", Value: "stored-pass", Secret: true},
		{Key: "email", Value: "old@example.com"},
		{Key: "only_here", Value: "stays"},
	}
	target.DefaultHeaders = []model.HeaderKV{{Key: "X-Keep", Value: "1", Enabled: true}}
	if _, err := s.store.UpdateEnv(ctx, target); err != nil {
		t.Fatal(err)
	}

	var got envImportResult
	res := dev.do(http.MethodPost, path, map[string]any{"raw": envExport, "mode": "merge", "env_id": target.ID})
	res.decode(t, &got)
	if res.Code != 200 {
		t.Fatalf("merge = %d %s", res.Code, res.Body.String())
	}
	// baseUrl and token are new; email changes; the empty password keeps the stored one.
	if got.Added != 2 || got.Updated != 1 || got.Kept != 1 {
		t.Errorf("counts = +%d ~%d =%d", got.Added, got.Updated, got.Kept)
	}
	env, _ := s.store.GetEnv(ctx, p.ID, target.ID)
	checks := map[string]string{"password": "stored-pass", "email": "qa@example.com", "only_here": "stays", "token": "file-token", "baseUrl": "http://localhost:8090"}
	for k, want := range checks {
		if v := findVar(env.Variables, k); v == nil || v.Value != want {
			t.Errorf("%s = %+v, want %q", k, v, want)
		}
	}
	if env.Variables[0].Key != "password" {
		t.Errorf("existing order changed: %+v", env.Variables)
	}
	if env.Name != target.Name || env.BaseURL != "http://localhost:8090" || len(env.DefaultHeaders) != 1 {
		t.Errorf("merged env = %+v", env)
	}

	// Merging into another project's environment is refused.
	otherEnvs, _ := s.store.ListEnvs(ctx, other.ID)
	if res := dev.do(http.MethodPost, path, map[string]any{"raw": envExport, "mode": "merge", "env_id": otherEnvs[0].ID}); res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "env_id") {
		t.Errorf("foreign env = %d %s", res.Code, res.Body.String())
	}
	if res := dev.do(http.MethodPost, path, map[string]any{"raw": envExport, "mode": "merge"}); res.Code != http.StatusBadRequest {
		t.Errorf("merge without target = %d", res.Code)
	}
}

func TestImportEnvironmentRejects(t *testing.T) {
	s := newTestServer(t)
	p := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	dev := devClient(t, s)
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	viewer := s.client()
	viewer.login("viewer@example.com", "s3cret-pass")
	path := "/api/v1/projects/" + itoa(p.ID) + "/environments/import"

	if res := viewer.do(http.MethodPost, path, map[string]any{"raw": envExport}); res.Code != http.StatusForbidden {
		t.Errorf("viewer = %d", res.Code)
	}
	collection := string(fixture(t, "postman_basic.json"))
	cases := []struct {
		name string
		body map[string]any
		code int
		text string
	}{
		{"empty", map[string]any{"raw": "  "}, 400, "raw"},
		{"collection", map[string]any{"raw": collection}, 422, "collection"},
		{"invalid json", map[string]any{"raw": "{"}, 422, ""},
		{"bad mode", map[string]any{"raw": envExport, "mode": "replace"}, 400, "mode"},
	}
	for _, tc := range cases {
		res := dev.do(http.MethodPost, path, tc.body)
		if res.Code != tc.code || !strings.Contains(res.Body.String(), tc.text) {
			t.Errorf("%s = %d %s", tc.name, res.Code, res.Body.String())
		}
	}
	if res := dev.do(http.MethodPost, "/api/v1/projects/999999/environments/import", map[string]any{"raw": envExport}); res.Code != http.StatusNotFound {
		t.Errorf("unknown project = %d", res.Code)
	}
}
