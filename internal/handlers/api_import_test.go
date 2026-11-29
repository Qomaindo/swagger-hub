package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"

	"swagger-hub/internal/importer"
	"swagger-hub/internal/model"
	"swagger-hub/internal/service"
	"swagger-hub/internal/store"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../importer/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// upload sends a multipart import request with a file and form fields.
func (c *client) upload(path string, file []byte, fields map[string]string) response {
	c.s.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	if file != nil {
		fw, err := w.CreateFormFile("file", "collection.json")
		if err != nil {
			c.s.t.Fatal(err)
		}
		_, _ = fw.Write(file)
	}
	_ = w.Close()
	return c.doRaw(http.MethodPost, path, &buf, w.FormDataContentType())
}

func devClient(t *testing.T, s *testServer) *client {
	t.Helper()
	s.createUser("dev@example.com", "s3cret-pass", store.RoleDeveloper, store.StatusActive)
	c := s.client()
	c.login("dev@example.com", "s3cret-pass")
	return c
}

func TestImportPreview(t *testing.T) {
	s := newTestServer(t)
	c := devClient(t, s)
	const path = "/api/v1/projects/import/preview"

	// Multipart upload of each format.
	cases := []struct {
		file, format string
		endpoints    int
		baseURL      string
	}{
		{"postman_basic.json", "postman", 5, "https://api.example.com/v2"},
		{"openapi_basic.json", "openapi", 6, "https://eu.petstore.example.com/v3"},
		{"swagger2_basic.json", "swagger2", 2, "http://inventory.example.com/api"},
	}
	for _, tc := range cases {
		res := c.upload(path, fixture(t, tc.file), nil)
		var p previewResponse
		res.decode(t, &p)
		if res.Code != 200 || p.Format != tc.format || p.EndpointCount != tc.endpoints || p.BaseURL != tc.baseURL {
			t.Errorf("%s preview = %d %+v", tc.file, res.Code, p)
		}
	}

	// Pasted JSON, as an object and as a string; secrets are never echoed.
	raw := fixture(t, "postman_basic.json")
	for _, body := range []string{`{"raw":` + string(raw) + `}`, `{"raw":` + quote(string(raw)) + `}`} {
		res := c.do(http.MethodPost, path, body)
		var p previewResponse
		res.decode(t, &p)
		if res.Code != 200 || p.Title != "Core Payment API" || p.MethodCounts["POST"] != 2 ||
			strings.Join(p.Tags, "|") != "Charges|Charges / Refunds|General" {
			t.Errorf("pasted preview = %d %+v", res.Code, p)
		}
		if strings.Join(p.Variables, ",") != "base_url,token,customer_id,api_key" {
			t.Errorf("variable names = %v", p.Variables)
		}
		if strings.Contains(res.Body.String(), "tok_123") || strings.Contains(res.Body.String(), "secret-literal") {
			t.Errorf("preview leaked a secret value: %s", res.Body.String())
		}
		if len(p.Warnings) == 0 {
			t.Error("expected importer warnings to be passed through")
		}
	}

	if got, _ := s.store.ListProjects(context.Background(), store.ProjectFilter{Access: store.Access{All: true}}); len(got) != 0 {
		t.Errorf("preview must not save anything, found %d projects", len(got))
	}
}

func TestImportPreviewErrors(t *testing.T) {
	s := newTestServer(t)
	c := devClient(t, s)
	const path = "/api/v1/projects/import/preview"

	res := c.do(http.MethodPost, path, `{"raw":"{\n \"a\": }"}`)
	if e := res.apiError(t); res.Code != 422 || !strings.Contains(e.Message, "line 2") {
		t.Errorf("invalid json = %d %+v", res.Code, e)
	}
	if res := c.do(http.MethodPost, path, `{"raw":{"hello":"world"}}`); res.Code != 422 {
		t.Errorf("unknown format = %d", res.Code)
	}
	if res := c.do(http.MethodPost, path, `{"name":"x"}`); res.Code != 400 || res.apiError(t).Fields["file"] == "" {
		t.Errorf("missing document = %d %s", res.Code, res.Body.String())
	}
	if res := c.upload(path, nil, map[string]string{"name": "x"}); res.Code != 400 {
		t.Errorf("multipart without file = %d", res.Code)
	}
	if res := c.do(http.MethodPost, path, `{bad`); res.Code != 400 {
		t.Errorf("malformed body = %d", res.Code)
	}

	big := append([]byte(`{"openapi":"3.0.0","x":"`), bytes.Repeat([]byte("a"), importer.MaxSize)...)
	big = append(big, []byte(`"}`)...)
	if res := c.upload(path, big, nil); res.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized upload = %d %s", res.Code, res.Body.String())
	}

	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	viewer := s.client()
	viewer.login("viewer@example.com", "s3cret-pass")
	if res := viewer.upload(path, fixture(t, "postman_basic.json"), nil); res.Code != http.StatusForbidden {
		t.Errorf("viewer preview = %d", res.Code)
	}
	if res := viewer.upload("/api/v1/projects/import", fixture(t, "postman_basic.json"), nil); res.Code != http.StatusForbidden {
		t.Errorf("viewer import = %d", res.Code)
	}
}

func TestImportCreatesProject(t *testing.T) {
	s := newTestServer(t)
	c := devClient(t, s)
	ctx := context.Background()

	res := c.upload("/api/v1/projects/import", fixture(t, "postman_basic.json"), map[string]string{"version": "v1.0"})
	var out service.ImportResult
	res.decode(t, &out)
	if res.Code != http.StatusCreated || !out.Created || out.Slug != "core-payment-api" || out.EndpointCount != 5 {
		t.Fatalf("import = %d %+v", res.Code, out)
	}

	p, _ := s.store.GetProject(ctx, out.ProjectID)
	if p.Name != "Core Payment API" || p.Version != "v1.0" || p.Description != "Payments, refunds and file uploads." ||
		p.SourceFormat != "postman" || p.EndpointCount != 5 || p.CreatedByName != "User dev@example.com" {
		t.Errorf("project = %+v", p)
	}
	raw, spec, _ := s.store.GetProjectDocuments(ctx, p.ID)
	if !bytes.Equal(raw, fixture(t, "postman_basic.json")) || !bytes.HasPrefix(spec, []byte(`{"openapi":"3.0.3"`)) {
		t.Errorf("documents not stored as imported (raw %d bytes, spec %.30s)", len(raw), spec)
	}

	envs, _ := s.store.ListEnvs(ctx, p.ID)
	if len(envs) != 3 || envs[0].Name != "Development" || !envs[0].IsActive || envs[1].IsActive || envs[2].Name != "Production" {
		t.Fatalf("environments = %+v", envs)
	}
	if envs[0].BaseURL != "https://api.example.com/v2" || len(envs[0].Variables) != 4 || envs[1].BaseURL != "" || len(envs[1].Variables) != 0 {
		t.Errorf("development seed = %+v / staging = %+v", envs[0], envs[1])
	}

	imports, _ := s.store.ListRecentImports(ctx, store.Access{All: true}, 10)
	if len(imports) != 1 || imports[0].Version != "v1.0" || imports[0].EndpointCount != 5 || imports[0].ImportedByName != "User dev@example.com" {
		t.Errorf("import history = %+v", imports)
	}

	// Same name again gets a fresh slug; explicit name overrides the document title.
	res = c.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": string(fixture(t, "openapi_basic.json")), "name": "Core Payment API"})
	res.decode(t, &out)
	if res.Code != http.StatusCreated || out.Slug != "core-payment-api-2" {
		t.Errorf("second import = %d %+v", res.Code, out)
	}

	bad := c.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": string(fixture(t, "openapi_basic.json")), "version": strings.Repeat("1", 51)})
	if bad.Code != 400 || bad.apiError(t).Fields["version"] == "" {
		t.Errorf("validation = %d %s", bad.Code, bad.Body.String())
	}
}

func TestReimportKeepsEnvironmentEdits(t *testing.T) {
	s := newTestServer(t)
	c := devClient(t, s)
	ctx := context.Background()

	var created service.ImportResult
	c.upload("/api/v1/projects/import", fixture(t, "postman_basic.json"), nil).decode(t, &created)
	envs, _ := s.store.ListEnvs(ctx, created.ProjectID)
	dev, prod := envs[0], envs[2]

	// The user edits Development (token value, base URL) and leaves Production's base URL empty.
	dev.BaseURL = "https://my-dev.example.com"
	dev.Variables[1].Value = "my-own-token"
	if _, err := s.store.UpdateEnv(ctx, dev); err != nil {
		t.Fatal(err)
	}

	// The new version of the collection adds a variable and drops two requests.
	updated := strings.Replace(string(fixture(t, "postman_basic.json")),
		`{ "key": "customer_id", "value": "cus_1" }`,
		`{ "key": "customer_id", "value": "cus_1" }, { "key": "region", "value": "eu" }`, 1)
	updated = strings.Replace(updated, `"version": "2.4.0"`, `"version": "2.5.0"`, 1)

	res := c.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": updated, "project_id": created.ProjectID})
	var out service.ImportResult
	res.decode(t, &out)
	if res.Code != http.StatusOK || out.Created || out.ProjectID != created.ProjectID || out.Slug != created.Slug {
		t.Fatalf("re-import = %d %+v", res.Code, out)
	}

	p, _ := s.store.GetProject(ctx, created.ProjectID)
	if p.Version != "2.5.0" || p.Name != "Core Payment API" {
		t.Errorf("project after re-import = %+v", p)
	}

	envs, _ = s.store.ListEnvs(ctx, created.ProjectID)
	vars := map[string]model.Variable{}
	for _, v := range envs[0].Variables {
		vars[v.Key] = v
	}
	if envs[0].BaseURL != "https://my-dev.example.com" || vars["token"].Value != "my-own-token" || vars["region"].Value != "eu" {
		t.Errorf("development after re-import = %+v", envs[0])
	}
	if len(envs) != 3 || envs[2].ID != prod.ID {
		t.Errorf("environments were recreated: %+v", envs)
	}
	imports, _ := s.store.ListRecentImports(ctx, store.Access{All: true}, 10)
	if len(imports) != 2 || imports[0].Version != "2.5.0" {
		t.Errorf("import history = %+v", imports)
	}

	if res := c.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": updated, "project_id": 999999}); res.Code != http.StatusNotFound {
		t.Errorf("re-import into missing project = %d", res.Code)
	}
	if res := c.upload("/api/v1/projects/import", fixture(t, "postman_basic.json"), map[string]string{"project_id": "abc"}); res.Code != 400 {
		t.Errorf("bad project_id = %d", res.Code)
	}
}

func TestReimportFailureLeavesProjectUntouched(t *testing.T) {
	s := newTestServer(t)
	c := devClient(t, s)
	ctx := context.Background()

	var created service.ImportResult
	c.upload("/api/v1/projects/import", fixture(t, "postman_basic.json"), nil).decode(t, &created)

	// A trigger in this test's schema makes inserting one endpoint fail, so the re-import fails
	// inside the transaction, after the project's spec row was already updated.
	if _, err := s.pool.Exec(ctx, `
		CREATE FUNCTION fail_marked_endpoint() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.summary = 'FAIL-ON-INSERT' THEN RAISE EXCEPTION 'forced failure'; END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER fail_marked_endpoint BEFORE INSERT ON project_endpoints
			FOR EACH ROW EXECUTE FUNCTION fail_marked_endpoint();`); err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(string(fixture(t, "openapi_basic.json")), `"Create a pet"`, `"FAIL-ON-INSERT"`, 1)
	if broken == string(fixture(t, "openapi_basic.json")) {
		t.Fatal("fixture no longer contains the summary to replace")
	}
	res := c.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": broken, "project_id": created.ProjectID})
	if res.Code != http.StatusInternalServerError {
		t.Fatalf("expected a failed save, got %d %s", res.Code, res.Body.String())
	}
	if p, _ := s.store.GetProject(ctx, created.ProjectID); p.SourceFormat != "postman" {
		t.Errorf("failed re-import changed the spec: format %q", p.SourceFormat)
	}
	eps, _ := s.store.ListEndpoints(ctx, created.ProjectID)
	if len(eps) != 5 || eps[0].Path != "/charges" {
		t.Errorf("failed re-import changed endpoints: %d", len(eps))
	}
	if imports, _ := s.store.ListRecentImports(ctx, store.Access{All: true}, 10); len(imports) != 1 {
		t.Errorf("failed re-import was recorded: %d imports", len(imports))
	}
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestImportRejectsNUL(t *testing.T) {
	s := newTestServer(t)
	c := devClient(t, s)
	// PostgreSQL cannot store U+0000; the importer reports it up front instead of failing on save.
	broken := strings.Replace(string(fixture(t, "openapi_basic.json")), `"Create a pet"`, `"Create\u0000pet"`, 1)
	for _, path := range []string{"/api/v1/projects/import/preview", "/api/v1/projects/import"} {
		res := c.do(http.MethodPost, path, map[string]any{"raw": broken})
		if res.Code != http.StatusUnprocessableEntity || !strings.Contains(res.Body.String(), "NUL") {
			t.Errorf("%s = %d %s", path, res.Code, res.Body.String())
		}
	}
	if projects, _ := s.store.ListProjects(context.Background(), store.ProjectFilter{Access: store.Access{All: true}}); len(projects) != 0 {
		t.Errorf("a project was created: %d", len(projects))
	}
}
