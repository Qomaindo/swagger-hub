package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"swagger-hub/internal/model"
	"swagger-hub/internal/service"
	"swagger-hub/internal/store"
)

func findParam(ps []model.Param, name, in string) *model.Param {
	for i := range ps {
		if ps[i].Name == name && ps[i].In == in {
			return &ps[i]
		}
	}
	return nil
}

func TestEndpointCreateUpdateDelete(t *testing.T) {
	s := newTestServer(t)
	p := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	dev := devClient(t, s)
	ctx := context.Background()
	base := "/api/v1/projects/" + itoa(p.ID) + "/endpoints"
	before, _ := s.store.ListEndpoints(ctx, p.ID)

	input := map[string]any{
		"method": "post", "path": "/orders/{order_id}/items", "summary": "Add item",
		"params":    []map[string]any{{"name": "limit", "in": "query", "type": "integer"}},
		"headers":   []map[string]any{{"name": "X-Trace", "default": "abc"}},
		"body":      map[string]any{"content_type": "application/json", "example": "{\n  \"sku\": \"A1\",\n  \"qty\": 2\n}"},
		"responses": []map[string]any{{"status": "201", "description": "Created", "example": `{"id": 1}`}},
	}
	var created model.Endpoint
	res := dev.do(http.MethodPost, base, input)
	res.decode(t, &created)
	if res.Code != http.StatusCreated || created.Method != "POST" || created.FolderTag != "General" || !created.Edited {
		t.Fatalf("create = %d %s", res.Code, res.Body.String())
	}
	if pp := findParam(created.Params, "order_id", model.InPath); pp == nil || !pp.Required {
		t.Errorf("path param not added: %+v", created.Params)
	}
	if findParam(created.Params, "limit", model.InQuery) == nil || findParam(created.Headers, "X-Trace", model.InHeader) == nil {
		t.Errorf("params/headers = %+v / %+v", created.Params, created.Headers)
	}
	if created.Body == nil || string(created.Body.Example) != `{"sku":"A1","qty":2}` || created.Body.Schema["type"] != "object" {
		t.Errorf("body = %+v", created.Body)
	}
	if len(created.Responses) != 1 || created.Responses[0].ContentType != "application/json" {
		t.Errorf("responses = %+v", created.Responses)
	}
	if pr, _ := s.store.GetProject(ctx, p.ID); pr.EndpointCount != len(before)+1 {
		t.Errorf("endpoint count = %d", pr.EndpointCount)
	}

	// Validation.
	bad := []struct {
		name  string
		patch map[string]any
		field string
	}{
		{"duplicate", map[string]any{}, `"path"`},
		{"relative path", map[string]any{"path": "orders"}, `"path"`},
		{"query in path", map[string]any{"path": "/orders?x=1"}, `"path"`},
		{"method", map[string]any{"method": "FETCH"}, `"method"`},
		{"bad json", map[string]any{"path": "/x", "body": map[string]any{"content_type": "application/json", "example": "{nope"}}, `"body.example"`},
		{"status", map[string]any{"path": "/x", "responses": []map[string]any{{"status": "abc"}}}, `"responses.0.status"`},
		{"param in", map[string]any{"path": "/x", "params": []map[string]any{{"name": "a", "in": "cookie"}}}, `"params.0.in"`},
		{"header name", map[string]any{"path": "/x", "headers": []map[string]any{{"name": "bad header"}}}, `"headers.0.name"`},
	}
	for _, tc := range bad {
		body := map[string]any{}
		for k, v := range input {
			body[k] = v
		}
		for k, v := range tc.patch {
			body[k] = v
		}
		res := dev.do(http.MethodPost, base, body)
		if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), tc.field) {
			t.Errorf("%s = %d %s", tc.name, res.Code, res.Body.String())
		}
	}

	// Only the summary changes and the example is re-formatted, so the imported schema, auth and
	// source key must stay.
	orig := before[0]
	var exampleText string
	if orig.Body != nil {
		var v any
		_ = json.Unmarshal(orig.Body.Example, &v)
		pretty, _ := json.MarshalIndent(v, "", "    ")
		exampleText = string(pretty)
	}
	update := map[string]any{
		"method": orig.Method, "path": orig.Path, "folder_tag": orig.FolderTag, "summary": "Renamed",
		"description": orig.Description, "headers": orig.Headers, "params": orig.Params,
		"responses": []map[string]any{},
	}
	if orig.Body != nil {
		update["body"] = map[string]any{"content_type": orig.Body.ContentType, "example": exampleText}
	}
	var updated model.Endpoint
	res = dev.do(http.MethodPut, base+"/"+itoa(orig.ID), update)
	res.decode(t, &updated)
	if res.Code != 200 || updated.Summary != "Renamed" || !updated.Edited {
		t.Fatalf("update = %d %s", res.Code, res.Body.String())
	}
	stored, _ := s.store.GetEndpoint(ctx, p.ID, orig.ID)
	if stored.SourceKey != model.EndpointKey(orig.Method, orig.Path) {
		t.Errorf("source key = %q", stored.SourceKey)
	}
	if orig.Body != nil {
		a, _ := json.Marshal(orig.Body.Schema)
		b, _ := json.Marshal(stored.Body.Schema)
		if string(a) != string(b) {
			t.Errorf("schema changed:\n%s\n%s", a, b)
		}
	}
	if (orig.Auth == nil) != (stored.Auth == nil) {
		t.Errorf("auth changed: %+v -> %+v", orig.Auth, stored.Auth)
	}
	if res := s.client().do(http.MethodGet, "/api/v1/projects/"+itoa(p.ID)+"/export", nil); res.Code == 200 {
		t.Error("anonymous export allowed")
	}
	if res := dev.do(http.MethodGet, "/api/v1/projects/"+itoa(p.ID)+"/export", nil); !strings.Contains(res.Body.String(), `"Renamed"`) {
		t.Error("export does not include the edit")
	}

	// Viewers cannot edit; unknown endpoints are 404.
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	viewer := s.client()
	viewer.login("viewer@example.com", "s3cret-pass")
	if res := viewer.do(http.MethodPut, base+"/"+itoa(orig.ID), update); res.Code != http.StatusForbidden {
		t.Errorf("viewer update = %d", res.Code)
	}
	if res := dev.do(http.MethodPut, base+"/999999", update); res.Code != http.StatusNotFound {
		t.Errorf("unknown endpoint = %d", res.Code)
	}

	// Delete.
	if res := dev.do(http.MethodDelete, base+"/"+itoa(created.ID), nil); res.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", res.Code)
	}
	if res := dev.do(http.MethodDelete, base+"/"+itoa(created.ID), nil); res.Code != http.StatusNotFound {
		t.Errorf("delete again = %d", res.Code)
	}
	if pr, _ := s.store.GetProject(ctx, p.ID); pr.EndpointCount != len(before) {
		t.Errorf("endpoint count after delete = %d", pr.EndpointCount)
	}
}

func TestReimportKeepsOrOverwritesEdits(t *testing.T) {
	s := newTestServer(t)
	dev := devClient(t, s)
	ctx := context.Background()
	raw := json.RawMessage(fixture(t, "postman_basic.json"))

	var created service.ImportResult
	dev.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": raw}).decode(t, &created)
	eps, _ := s.store.ListEndpoints(ctx, created.ProjectID)
	first := eps[0]
	base := "/api/v1/projects/" + itoa(created.ProjectID) + "/endpoints"

	update := map[string]any{"method": first.Method, "path": first.Path, "folder_tag": first.FolderTag, "summary": "Edited by hand",
		"headers": first.Headers, "params": first.Params}
	if res := dev.do(http.MethodPut, base+"/"+itoa(first.ID), update); res.Code != 200 {
		t.Fatalf("edit = %d %s", res.Code, res.Body.String())
	}
	if res := dev.do(http.MethodPost, base, map[string]any{"method": "GET", "path": "/manual"}); res.Code != http.StatusCreated {
		t.Fatalf("add = %d %s", res.Code, res.Body.String())
	}

	summaries := func() map[string]string {
		out := map[string]string{}
		list, _ := s.store.ListEndpoints(ctx, created.ProjectID)
		for _, ep := range list {
			out[ep.Method+" "+ep.Path] = ep.Summary
		}
		return out
	}
	key := first.Method + " " + first.Path

	// Default: edits are kept.
	var kept service.ImportResult
	res := dev.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": raw, "project_id": created.ProjectID})
	res.decode(t, &kept)
	if res.Code != 200 || kept.KeptEdits != 2 || kept.EndpointCount != len(eps)+1 {
		t.Fatalf("keep = %d %s", res.Code, res.Body.String())
	}
	got := summaries()
	if got[key] != "Edited by hand" {
		t.Errorf("edit lost: %q", got[key])
	}
	if _, ok := got["GET /manual"]; !ok {
		t.Error("hand-added endpoint lost")
	}

	// keep_edits=false: the file wins.
	var over service.ImportResult
	res = dev.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": raw, "project_id": created.ProjectID, "keep_edits": false})
	res.decode(t, &over)
	if res.Code != 200 || over.KeptEdits != 0 || over.EndpointCount != len(eps) {
		t.Fatalf("overwrite = %d %s", res.Code, res.Body.String())
	}
	got = summaries()
	if got[key] != first.Summary {
		t.Errorf("summary = %q, want %q", got[key], first.Summary)
	}
	if _, ok := got["GET /manual"]; ok {
		t.Error("hand-added endpoint survived an overwrite")
	}
	if pr, _ := s.store.GetProject(ctx, created.ProjectID); pr.EndpointCount != len(eps) {
		t.Errorf("endpoint count = %d", pr.EndpointCount)
	}
}
