package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"swagger-hub/internal/model"
	"swagger-hub/internal/store"
)

func findEnv(envs []store.Environment, name string) *store.Environment {
	for i := range envs {
		if envs[i].Name == name {
			return &envs[i]
		}
	}
	return nil
}

func findVar(vars []model.Variable, key string) *model.Variable {
	for i := range vars {
		if vars[i].Key == key {
			return &vars[i]
		}
	}
	return nil
}

func TestEnvironmentsMasking(t *testing.T) {
	s := newTestServer(t)
	p := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	dev := devClient(t, s)
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	viewer := s.client()
	viewer.login("viewer@example.com", "s3cret-pass")
	path := "/api/v1/projects/" + itoa(p.ID) + "/environments"

	var envs []store.Environment
	res := viewer.do(http.MethodGet, path, nil)
	res.decode(t, &envs)
	if res.Code != 200 || len(envs) != 2 {
		t.Fatalf("list = %d %s", res.Code, res.Body.String())
	}
	if strings.Contains(res.Body.String(), "do-not-export") {
		t.Fatal("secret value leaked to viewer")
	}
	if v := findVar(findEnv(envs, "Development").Variables, "super_secret"); v == nil || v.Value != SecretMask {
		t.Fatalf("secret not masked: %+v", v)
	}
	if res.Header().Get("Cache-Control") != "no-store" {
		t.Error("missing Cache-Control: no-store")
	}

	if res := viewer.do(http.MethodGet, path+"?reveal=1", nil); res.Code != http.StatusForbidden {
		t.Fatalf("viewer reveal = %d", res.Code)
	}
	res = dev.do(http.MethodGet, path+"?reveal=1", nil)
	res.decode(t, &envs)
	if v := findVar(findEnv(envs, "Development").Variables, "super_secret"); v == nil || v.Value != "do-not-export" {
		t.Fatalf("reveal = %+v", v)
	}

	if res := dev.do(http.MethodGet, "/api/v1/projects/999999/environments", nil); res.Code != http.StatusNotFound {
		t.Fatalf("unknown project = %d", res.Code)
	}
}

func TestUpdateEnvironment(t *testing.T) {
	s := newTestServer(t)
	p := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	other := s.seedProject("Pet Store", "openapi_basic.json", "openapi")
	dev := devClient(t, s)
	ctx := context.Background()
	envs, _ := s.store.ListEnvs(ctx, p.ID)
	devEnv := findEnv(envs, "Development")
	path := "/api/v1/projects/" + itoa(p.ID) + "/environments/" + itoa(devEnv.ID)

	body := map[string]any{
		"env_name": "Dev",
		"base_url": "https://{{host}}/v2",
		"variables": []model.Variable{
			{Key: "super_secret", Value: SecretMask, Secret: true}, // unchanged secret
			{Key: "new_secret", Value: SecretMask, Secret: true},   // mask for an unknown key: cleared
			{Key: "host", Value: "api.example.com"},
		},
		"default_headers": []model.HeaderKV{{Key: "Accept", Value: "application/json", Enabled: true}},
	}
	var got store.Environment
	res := dev.do(http.MethodPut, path, body)
	res.decode(t, &got)
	if res.Code != 200 || got.Name != "Dev" || got.BaseURL != "https://{{host}}/v2" || len(got.DefaultHeaders) != 1 {
		t.Fatalf("update = %d %s", res.Code, res.Body.String())
	}
	if strings.Contains(res.Body.String(), "do-not-export") {
		t.Fatal("update response revealed a secret")
	}
	stored, _ := s.store.GetEnv(ctx, p.ID, devEnv.ID)
	if v := findVar(stored.Variables, "super_secret"); v == nil || v.Value != "do-not-export" {
		t.Fatalf("masked secret not kept: %+v", v)
	}
	if v := findVar(stored.Variables, "new_secret"); v == nil || v.Value != "" {
		t.Fatalf("unknown masked secret = %+v", v)
	}

	// Validation errors.
	bad := map[string]any{
		"env_name":        "",
		"base_url":        "ftp://nope",
		"variables":       []model.Variable{{Key: "a b"}, {Key: "x"}, {Key: "x"}},
		"default_headers": []model.HeaderKV{{Key: "X-Bad", Value: "a\r\nInjected: 1"}, {Key: "bad header"}},
	}
	res = dev.do(http.MethodPut, path, bad)
	e := res.apiError(t)
	for _, f := range []string{"env_name", "base_url", "variables.0.key", "variables.2.key", "default_headers.0.value", "default_headers.1.key"} {
		if _, ok := e.Fields[f]; !ok {
			t.Errorf("missing field error %q in %v", f, e.Fields)
		}
	}
	if res.Code != http.StatusBadRequest {
		t.Fatalf("invalid update = %d", res.Code)
	}

	// Renaming onto another environment's name is a conflict.
	res = dev.do(http.MethodPut, path, map[string]any{"env_name": "Staging"})
	if res.Code != http.StatusConflict {
		t.Fatalf("duplicate name = %d %s", res.Code, res.Body.String())
	}

	// An environment of another project is not found through this project.
	otherEnvs, _ := s.store.ListEnvs(ctx, other.ID)
	res = dev.do(http.MethodPut, "/api/v1/projects/"+itoa(p.ID)+"/environments/"+itoa(otherEnvs[0].ID), body)
	if res.Code != http.StatusNotFound {
		t.Fatalf("cross-project update = %d", res.Code)
	}

	// Viewers cannot edit.
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	viewer := s.client()
	viewer.login("viewer@example.com", "s3cret-pass")
	if res := viewer.do(http.MethodPut, path, body); res.Code != http.StatusForbidden {
		t.Fatalf("viewer update = %d", res.Code)
	}
}

func TestCreateDeleteActivateEnvironment(t *testing.T) {
	s := newTestServer(t)
	p := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	other := s.seedProject("Pet Store", "openapi_basic.json", "openapi")
	dev := devClient(t, s)
	ctx := context.Background()
	base := "/api/v1/projects/" + itoa(p.ID) + "/environments"
	envs, _ := s.store.ListEnvs(ctx, p.ID)
	devEnv := findEnv(envs, "Development")

	// Clone copies variables (secrets included, revealed to the editor) and the base URL.
	var created store.Environment
	res := dev.do(http.MethodPost, base, map[string]any{"env_name": "QA", "clone_from": devEnv.ID})
	res.decode(t, &created)
	if res.Code != http.StatusCreated || created.BaseURL != devEnv.BaseURL || created.IsActive {
		t.Fatalf("clone = %d %s", res.Code, res.Body.String())
	}
	if v := findVar(created.Variables, "super_secret"); v == nil || v.Value != "do-not-export" {
		t.Fatalf("clone variables = %+v", created.Variables)
	}

	if res := dev.do(http.MethodPost, base, map[string]any{"env_name": "qa2", "clone_from": 999999}); res.Code != http.StatusBadRequest {
		t.Fatalf("clone unknown = %d", res.Code)
	}
	otherEnvs, _ := s.store.ListEnvs(ctx, other.ID)
	if res := dev.do(http.MethodPost, base, map[string]any{"env_name": "qa2", "clone_from": otherEnvs[0].ID}); res.Code != http.StatusBadRequest {
		t.Fatalf("clone from other project = %d", res.Code)
	}
	if res := dev.do(http.MethodPost, base, map[string]any{"env_name": "QA"}); res.Code != http.StatusConflict {
		t.Fatalf("duplicate create = %d", res.Code)
	}

	// The active environment is shared by the whole project: only editors switch it.
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	viewer := s.client()
	viewer.login("viewer@example.com", "s3cret-pass")
	if res := viewer.do(http.MethodPost, base+"/"+itoa(created.ID)+"/activate", nil); res.Code != http.StatusForbidden {
		t.Fatalf("viewer activate = %d %s", res.Code, res.Body.String())
	}
	if res := dev.do(http.MethodPost, base+"/"+itoa(created.ID)+"/activate", nil); res.Code != http.StatusNoContent {
		t.Fatalf("activate = %d %s", res.Code, res.Body.String())
	}
	active, _ := s.store.GetActiveEnv(ctx, p.ID)
	if active == nil || active.ID != created.ID {
		t.Fatalf("active = %+v", active)
	}
	if res := viewer.do(http.MethodDelete, base+"/"+itoa(created.ID), nil); res.Code != http.StatusForbidden {
		t.Fatalf("viewer delete = %d", res.Code)
	}

	// Delete down to one; the last one cannot be deleted.
	envs, _ = s.store.ListEnvs(ctx, p.ID)
	for i, e := range envs {
		res := dev.do(http.MethodDelete, base+"/"+itoa(e.ID), nil)
		if i < len(envs)-1 && res.Code != http.StatusNoContent {
			t.Fatalf("delete %s = %d", e.Name, res.Code)
		}
		if i == len(envs)-1 && res.Code != http.StatusBadRequest {
			t.Fatalf("delete last = %d %s", res.Code, res.Body.String())
		}
	}
	if active, _ := s.store.GetActiveEnv(ctx, p.ID); active == nil {
		t.Fatal("no active environment after deletes")
	}
	if res := dev.do(http.MethodDelete, base+"/999999", nil); res.Code != http.StatusNotFound {
		t.Fatalf("delete unknown = %d", res.Code)
	}
}
