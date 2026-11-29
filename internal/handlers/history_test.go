package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"swagger-hub/internal/changelog"
	"swagger-hub/internal/proxy"
	"swagger-hub/internal/service"
	"swagger-hub/internal/store"
)

// petsDoc is a small OpenAPI document; extra endpoints and parameters vary between versions.
func petsDoc(version string, paths string) string {
	return `{"openapi":"3.0.0","info":{"title":"Pets","version":"` + version + `"},"paths":{` + paths + `}}`
}

const (
	pathsV1 = `"/pets":{"get":{"summary":"List pets","parameters":[{"name":"limit","in":"query","schema":{"type":"integer"}}],
		"responses":{"200":{"description":"ok","content":{"application/json":{"example":{"items":[],"total":0}}}}}}},
		"/pets/{id}":{"delete":{"summary":"Delete pet","parameters":[{"name":"id","in":"path","required":true,"schema":{"type":"string"}}],"responses":{"204":{"description":"gone"}}}}`
	pathsV2 = `"/pets":{"get":{"summary":"List pets","parameters":[{"name":"limit","in":"query","schema":{"type":"integer"}},
		{"name":"owner","in":"query","required":true,"schema":{"type":"string"}}],
		"responses":{"200":{"description":"ok","content":{"application/json":{"example":{"items":[]}}}}}}},
		"/pets/search":{"get":{"summary":"Search pets","responses":{"200":{"description":"ok"}}}}`
)

func TestChangelogAndActivity(t *testing.T) {
	s, c := accessServer(t)
	creator := c["creator"]

	res := creator.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": petsDoc("1.0", pathsV1)})
	var created service.ImportResult
	res.decode(t, &created)
	if res.Code != http.StatusCreated || created.Changes == nil || created.Changes.Added != 2 {
		t.Fatalf("import = %d %s", res.Code, res.Body.String())
	}
	base := "/api/v1/projects/" + itoa(created.ProjectID)

	res = creator.do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": petsDoc("2.0", pathsV2), "project_id": created.ProjectID})
	var again service.ImportResult
	res.decode(t, &again)
	want := changelog.Summary{Added: 1, Removed: 1, Changed: 1, Breaking: 2}
	if res.Code != http.StatusOK || again.Changes == nil || *again.Changes != want {
		t.Fatalf("re-import = %d %s", res.Code, res.Body.String())
	}

	// The Changes tab: newest import first, with details; the first import is "initial".
	var imports []store.Import
	creator.do(http.MethodGet, base+"/changes", nil).decode(t, &imports)
	if len(imports) != 2 || imports[0].Version != "2.0" || imports[0].Changes == nil || !imports[1].Changes.Initial {
		t.Fatalf("changes = %+v", imports)
	}
	var detail []string
	for _, ch := range imports[0].Changes.Changes {
		detail = append(detail, ch.Kind+" "+ch.Method+" "+ch.Path)
		for _, d := range ch.Details {
			detail = append(detail, "  "+d.Text)
		}
	}
	got := strings.Join(detail, "\n")
	for _, w := range []string{"removed DELETE /pets/{id}", "changed GET /pets", "New required query parameter `owner`",
		"Response 200: field `total` removed", "added GET /pets/search"} {
		if !strings.Contains(got, w) {
			t.Errorf("changes missing %q:\n%s", w, got)
		}
	}

	// Edits show in the activity log, newest first, with who did them.
	eps, _ := s.store.ListEndpoints(context.Background(), created.ProjectID)
	creator.do(http.MethodPatch, base, map[string]string{"description": "Pet store"})
	creator.do(http.MethodDelete, base+"/endpoints/"+itoa(eps[0].ID), nil)
	envs, _ := s.store.ListEnvs(context.Background(), created.ProjectID)
	creator.do(http.MethodPost, base+"/environments/"+itoa(envs[1].ID)+"/activate", nil)
	c["admin"].do(http.MethodPost, base+"/members", map[string]any{"user_id": userID(t, s, "viewer@example.com"), "role": "viewer"})

	var page struct {
		Items []store.Activity `json:"items"`
		More  bool             `json:"more"`
	}
	c["viewer"].do(http.MethodGet, base+"/activity", nil).decode(t, &page)
	var actions []string
	for _, a := range page.Items {
		actions = append(actions, a.Action+":"+a.Target)
	}
	if strings.Join(actions, ",") != "member.added:User viewer@example.com,environment.activated:Staging,endpoint.deleted:GET /pets,"+
		"project.updated:Pets,project.reimported:,project.created:" || page.More {
		t.Fatalf("activity = %v", actions)
	}
	if page.Items[0].UserName != "User admin@example.com" || page.Items[4].Details["version"] != "2.0" {
		t.Errorf("activity details = %+v / %+v", page.Items[0], page.Items[4].Details)
	}
	var older struct {
		Items []store.Activity `json:"items"`
	}
	c["viewer"].do(http.MethodGet, base+"/activity?before="+itoa(page.Items[3].ID), nil).decode(t, &older)
	if len(older.Items) != 2 || older.Items[0].Action != "project.reimported" {
		t.Errorf("older page = %+v", older.Items)
	}
	if res := c["outsider"].do(http.MethodGet, base+"/activity", nil); res.Code != http.StatusNotFound {
		t.Errorf("outsider activity = %d", res.Code)
	}
	if res := c["outsider"].do(http.MethodGet, base+"/changes", nil); res.Code != http.StatusNotFound {
		t.Errorf("outsider changes = %d", res.Code)
	}
}

func TestTryItHistory(t *testing.T) {
	s, c, _, _ := shareServer(t, "https://hub.example.com")
	projectID, endpointID := sharedProject(t, s, c)
	upstream := leakyUpstream(t)
	viewer := c["viewer"]

	inputs := map[string]any{
		"path":    map[string]string{},
		"query":   []map[string]any{{"key": "api_key", "value": querySecret, "enabled": true}, {"key": "page", "value": "2", "enabled": true}},
		"headers": []map[string]any{{"key": "Authorization", "value": "Bearer {{token}}", "enabled": true}, {"key": "X-Api-Key", "value": "literal-key-123", "enabled": true}},
		"body":    `{"secret":"` + envSecret + `"}`,
	}
	send := func(cl *client) proxyResponse {
		var out proxyResponse
		cl.do(http.MethodPost, "/api/v1/proxy", map[string]any{
			"method": "GET", "url": upstream.URL + "/v1/pets?api_key=" + querySecret,
			"headers":    []proxy.Header{{Key: "Authorization", Value: "Bearer " + headerSecret}},
			"project_id": projectID, "endpoint_id": endpointID, "env_name": "Development", "inputs": inputs,
		}).decode(t, &out)
		return out
	}
	out := send(viewer)
	if out.HistoryID == 0 {
		t.Fatal("no history id")
	}
	base := "/api/v1/projects/" + itoa(projectID) + "/endpoints/" + itoa(endpointID) + "/history"

	var list []store.TryItEntry
	viewer.do(http.MethodGet, base, nil).decode(t, &list)
	if len(list) != 1 || list[0].Status != 200 || list[0].Body != "" || list[0].EnvName != "Development" || list[0].Target != upstream.URL+"/v1/pets" {
		t.Fatalf("list = %+v", list)
	}
	res := viewer.do(http.MethodGet, "/api/v1/history/"+itoa(out.HistoryID), nil)
	var entry store.TryItEntry
	res.decode(t, &entry)
	raw := res.Body.String()
	if !strings.Contains(entry.Body, "[hidden]") || !strings.Contains(string(entry.Inputs), "{{token}}") || !strings.Contains(raw, `"hidden":true`) {
		t.Fatalf("entry = %s", raw)
	}
	for _, secret := range []string{headerSecret, querySecret, envSecret, "literal-key-123", "cookie-value-abc", "session-token-xyz"} {
		if strings.Contains(raw, secret) {
			t.Errorf("history keeps %q", secret)
		}
	}

	// Other people never see it, a project outsider cannot save history there.
	if res := c["creator"].do(http.MethodGet, "/api/v1/history/"+itoa(out.HistoryID), nil); res.Code != http.StatusNotFound {
		t.Errorf("other user = %d", res.Code)
	}
	c["creator"].do(http.MethodGet, base, nil).decode(t, &list)
	if len(list) != 0 {
		t.Errorf("creator sees viewer's history: %d", len(list))
	}
	if out := send(c["outsider"]); out.HistoryID != 0 || out.Result == nil {
		t.Errorf("outsider saved history: %+v", out)
	}

	// An entry can be shared later.
	var shared shareCreated
	res = viewer.do(http.MethodPost, "/api/v1/projects/"+itoa(projectID)+"/shares", map[string]any{"history_id": out.HistoryID, "expires_in": "1h"})
	res.decode(t, &shared)
	if res.Code != http.StatusCreated || shared.EndpointID == nil || *shared.EndpointID != endpointID || shared.Redactions == 0 {
		t.Fatalf("share from history = %d %s", res.Code, res.Body.String())
	}
	if res := c["creator"].do(http.MethodPost, "/api/v1/projects/"+itoa(projectID)+"/shares", map[string]any{"history_id": out.HistoryID, "expires_in": "1h"}); res.Code != http.StatusBadRequest {
		t.Errorf("sharing someone else's history = %d", res.Code)
	}

	// Only the newest entries are kept, and the user can clear them.
	for i := 0; i < store.TryItHistoryKeep+2; i++ {
		send(viewer)
	}
	viewer.do(http.MethodGet, base, nil).decode(t, &list)
	if len(list) != store.TryItHistoryKeep {
		t.Errorf("kept %d entries", len(list))
	}
	if res := viewer.do(http.MethodDelete, base, nil); res.Code != http.StatusNoContent {
		t.Fatalf("clear = %d", res.Code)
	}
	viewer.do(http.MethodGet, base, nil).decode(t, &list)
	if len(list) != 0 {
		t.Errorf("after clear = %d", len(list))
	}

	// Removed from the project, a user can no longer read what they saved there.
	again := send(viewer)
	if _, err := s.pool.Exec(context.Background(), `DELETE FROM project_members WHERE user_id = $1`, userID(t, s, "viewer@example.com")); err != nil {
		t.Fatal(err)
	}
	if res := viewer.do(http.MethodGet, "/api/v1/history/"+itoa(again.HistoryID), nil); res.Code != http.StatusNotFound {
		t.Errorf("removed member reads history = %d", res.Code)
	}
}

func TestEnvironmentLoginHelper(t *testing.T) {
	s, c := accessServer(t)
	res := c["creator"].do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": petsDoc("1.0", pathsV1)})
	var created service.ImportResult
	res.decode(t, &created)
	ctx := context.Background()
	envs, _ := s.store.ListEnvs(ctx, created.ProjectID)
	eps, _ := s.store.ListEndpoints(ctx, created.ProjectID)
	url := "/api/v1/projects/" + itoa(created.ProjectID) + "/environments/" + itoa(envs[0].ID)
	put := func(auth any) response {
		return c["creator"].do(http.MethodPut, url, map[string]any{
			"env_name": envs[0].Name, "base_url": "https://api.example.com", "variables": []any{}, "default_headers": []any{}, "auth": auth,
		})
	}

	res = put(map[string]any{"endpoint_id": 999999, "token_path": "data..token", "variable": "a b"})
	f := res.apiError(t).Fields
	if res.Code != http.StatusBadRequest || f["auth.endpoint_id"] == "" || f["auth.token_path"] == "" || f["auth.variable"] == "" {
		t.Fatalf("invalid helper = %d %v", res.Code, f)
	}
	res = put(map[string]any{"endpoint_id": eps[0].ID, "token_path": "data.items[0].access_token", "variable": "token"})
	var env store.Environment
	res.decode(t, &env)
	if res.Code != http.StatusOK || env.Auth == nil || env.Auth.TokenPath != "data.items[0].access_token" || env.Auth.Variable != "token" {
		t.Fatalf("save helper = %d %s", res.Code, res.Body.String())
	}

	// Kept by an environment import merge, copied by a clone, removed by sending null.
	merge := c["creator"].do(http.MethodPost, url[:strings.LastIndex(url, "/")]+"/import", map[string]any{
		"raw": `{"name":"x","values":[{"key":"region","value":"eu","enabled":true}]}`, "mode": "merge", "env_id": envs[0].ID,
	})
	if merge.Code != http.StatusOK {
		t.Fatalf("merge = %d %s", merge.Code, merge.Body.String())
	}
	if e, _ := s.store.GetEnv(ctx, created.ProjectID, envs[0].ID); e.Auth == nil {
		t.Error("merge removed the login helper")
	}
	var clone store.Environment
	c["creator"].do(http.MethodPost, url[:strings.LastIndex(url, "/")], map[string]any{"env_name": "QA", "clone_from": envs[0].ID}).decode(t, &clone)
	if clone.Auth == nil || clone.Auth.EndpointID != eps[0].ID {
		t.Errorf("clone auth = %+v", clone.Auth)
	}
	put(nil).decode(t, &env)
	if env.Auth != nil {
		t.Errorf("helper not removed: %+v", env.Auth)
	}
	b, _ := json.Marshal(env)
	if !strings.Contains(string(b), `"auth":null`) {
		t.Errorf("env json = %s", b)
	}
}
