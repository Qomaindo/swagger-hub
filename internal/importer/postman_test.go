package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"swagger-hub/internal/model"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func parseFixture(t *testing.T, name string) *Result {
	t.Helper()
	res, err := Parse(loadFixture(t, name))
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return res
}

func findParam(list []model.Param, in, name string) *model.Param {
	for i := range list {
		if list[i].In == in && strings.EqualFold(list[i].Name, name) {
			return &list[i]
		}
	}
	return nil
}

func hasWarning(res *Result, substr string) bool {
	for _, w := range res.Warnings {
		if strings.Contains(w, substr) {
			return true
		}
	}
	return false
}

func TestPostmanCollectionMeta(t *testing.T) {
	res := parseFixture(t, "postman_basic.json")
	if res.Format != FormatPostman || res.Title != "Core Payment API" || res.Version != "2.4.0" ||
		res.Description != "Payments, refunds and file uploads." {
		t.Errorf("meta = %q %q %q %q", res.Format, res.Title, res.Version, res.Description)
	}
	if got := strings.Join(res.Tags, "|"); got != "Charges|Charges / Refunds|General" {
		t.Errorf("tags = %s", got)
	}
	if len(res.Endpoints) != 5 {
		t.Fatalf("endpoints = %d, want 5", len(res.Endpoints))
	}
	counts := res.MethodCounts()
	if counts["GET"] != 2 || counts["POST"] != 2 || counts["PUT"] != 1 {
		t.Errorf("method counts = %v", counts)
	}
	for i, ep := range res.Endpoints {
		if ep.SortOrder != i {
			t.Errorf("endpoint %d sort order = %d", i, ep.SortOrder)
		}
	}
}

func TestPostmanJSONBodyAndResponses(t *testing.T) {
	ep := parseFixture(t, "postman_basic.json").Endpoints[0]
	if ep.Method != "POST" || ep.Path != "/charges" || ep.FolderTag != "Charges" || ep.Summary != "Create charge" {
		t.Fatalf("endpoint = %s %s tag=%q summary=%q", ep.Method, ep.Path, ep.FolderTag, ep.Summary)
	}

	if ep.Body == nil || ep.Body.ContentType != "application/json" {
		t.Fatalf("body = %+v", ep.Body)
	}
	// Unquoted {{customer_id}} is quoted so the body stays valid JSON, and key order is preserved.
	if got := string(ep.Body.Example); got != `{"amount":4900,"currency":"usd","customer_id":"{{customer_id}}"}` {
		t.Errorf("body example = %s", got)
	}
	props, _ := ep.Body.Schema["properties"].(map[string]any)
	if amount, _ := props["amount"].(map[string]any); amount["type"] != "integer" {
		t.Errorf("schema = %v", ep.Body.Schema)
	}

	idem := findParam(ep.Headers, model.InHeader, "Idempotency-Key")
	if idem == nil || idem.Description != "Prevents duplicate charges" || idem.Default != "{{$guid}}" {
		t.Errorf("Idempotency-Key header = %+v", idem)
	}

	if len(ep.Responses) != 2 {
		t.Fatalf("responses = %+v (duplicate status should be dropped)", ep.Responses)
	}
	r0, r1 := ep.Responses[0], ep.Responses[1]
	if r0.Status != "201" || r0.Description != "Created" || r0.ContentType != "application/json" ||
		string(r0.Example) != `{"id":"ch_1","status":"succeeded"}` {
		t.Errorf("first response = %+v", r0)
	}
	if r1.Status != "400" || r1.ContentType != "application/json" {
		t.Errorf("second response = %+v", r1)
	}
}

func TestPostmanInheritedBearerAuth(t *testing.T) {
	res := parseFixture(t, "postman_basic.json")
	for _, i := range []int{0, 1, 4} {
		ep := res.Endpoints[i]
		if ep.Auth == nil || ep.Auth.Type != model.AuthBearer {
			t.Errorf("%s %s: auth = %+v, want bearer from collection", ep.Method, ep.Path, ep.Auth)
			continue
		}
		h := findParam(ep.Headers, model.InHeader, "Authorization")
		if h == nil || h.Default != "Bearer {{token}}" {
			t.Errorf("%s %s: Authorization = %+v", ep.Method, ep.Path, h)
		}
	}
}

func TestPostmanPathAndQueryParams(t *testing.T) {
	ep := parseFixture(t, "postman_basic.json").Endpoints[1]
	if ep.Path != "/charges/{charge_id}" {
		t.Fatalf("path = %s", ep.Path)
	}
	id := findParam(ep.Params, model.InPath, "charge_id")
	if id == nil || !id.Required || id.Default != "ch_1" || id.Description != "Charge ID" {
		t.Errorf("charge_id = %+v", id)
	}
	expand := findParam(ep.Params, model.InQuery, "expand")
	if expand == nil || !expand.Required || expand.Default != "customer" {
		t.Errorf("expand = %+v", expand)
	}
	limit := findParam(ep.Params, model.InQuery, "limit")
	if limit == nil || limit.Required || limit.Description != "Page size" {
		t.Errorf("limit = %+v (disabled params are optional)", limit)
	}
	if len(ep.Responses) != 1 || ep.Responses[0].Status != "200" {
		t.Errorf("missing responses should default to 200: %+v", ep.Responses)
	}
	if ep.Body != nil {
		t.Errorf("GET without body has body %+v", ep.Body)
	}
}

func TestPostmanFolderAuthVarPathAndForm(t *testing.T) {
	res := parseFixture(t, "postman_basic.json")
	ep := res.Endpoints[2]
	if ep.Method != "POST" || ep.Path != "/charges/{charge_id}/refunds" || ep.FolderTag != "Charges / Refunds" {
		t.Fatalf("endpoint = %s %s tag=%q", ep.Method, ep.Path, ep.FolderTag)
	}
	if p := findParam(ep.Params, model.InPath, "charge_id"); p == nil || p.Default != "{{charge_id}}" {
		t.Errorf("{{var}} path segment param = %+v", p)
	}
	if ep.Auth == nil || ep.Auth.Type != model.AuthAPIKey || ep.Auth.Name != "X-Refund-Key" || ep.Auth.In != model.InHeader {
		t.Errorf("folder auth = %+v", ep.Auth)
	}
	key := findParam(ep.Headers, model.InHeader, "X-Refund-Key")
	if key == nil || key.Default != "{{api_key}}" {
		t.Errorf("api key header = %+v (literal should be replaced by a variable)", key)
	}
	if findParam(ep.Headers, model.InHeader, "Authorization") != nil {
		t.Error("folder apikey auth should replace collection bearer auth")
	}
	if ep.Body == nil || ep.Body.ContentType != "application/x-www-form-urlencoded" ||
		string(ep.Body.Example) != `{"amount":"100","note":"n"}` {
		t.Errorf("urlencoded body = %+v", ep.Body)
	}
}

func TestPostmanNoAuthLiteralHostAndFormData(t *testing.T) {
	res := parseFixture(t, "postman_basic.json")
	health := res.Endpoints[3]
	if health.Path != "/health" || health.FolderTag != rootTag || health.Auth != nil {
		t.Errorf("health = %s tag=%q auth=%+v", health.Path, health.FolderTag, health.Auth)
	}
	if findParam(health.Headers, model.InHeader, "Authorization") != nil {
		t.Error("noauth request must not get an Authorization header")
	}

	upload := res.Endpoints[4]
	if upload.Body == nil || upload.Body.ContentType != "multipart/form-data" ||
		string(upload.Body.Example) != `{"file":"<file>","name":"a.txt"}` {
		t.Errorf("formdata body = %+v", upload.Body)
	}
}

func TestPostmanEnvSeedAndWarnings(t *testing.T) {
	res := parseFixture(t, "postman_basic.json")
	if res.EnvSeed.BaseURL != "https://api.example.com/v2" {
		t.Errorf("base url = %q", res.EnvSeed.BaseURL)
	}
	vars := map[string]model.Variable{}
	for _, v := range res.EnvSeed.Vars {
		vars[v.Key] = v
	}
	if v := vars["token"]; v.Value != "tok_123" || !v.Secret {
		t.Errorf("token var = %+v", v)
	}
	if v := vars["customer_id"]; v.Value != "cus_1" || v.Secret {
		t.Errorf("customer_id var = %+v", v)
	}
	if v := vars["api_key"]; v.Value != "secret-literal" || !v.Secret {
		t.Errorf("seeded api_key var = %+v", v)
	}
	if !hasWarning(res, "Literal credentials") || !hasWarning(res, "more than one host") {
		t.Errorf("warnings = %v", res.Warnings)
	}
	if len(res.Spec) == 0 {
		t.Error("Postman import should build an OpenAPI spec")
	}
}

func TestPostmanSmallCases(t *testing.T) {
	t.Run("v2.0 object auth, version object, literal host without scheme", func(t *testing.T) {
		doc := `{"info":{"name":"Legacy","schema":"https://schema.getpostman.com/json/collection/v2.0.0/collection.json",
			"version":{"major":1,"minor":2,"patch":3}},
			"item":[{"name":"User","request":{"method":"GET","url":"api.example.com/users/:id?verbose=1",
				"auth":{"type":"basic","basic":{"username":"u","password":"p"}}}}]}`
		res, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		ep := res.Endpoints[0]
		if res.Version != "1.2.3" || ep.Path != "/users/{id}" || res.EnvSeed.BaseURL != "https://api.example.com" {
			t.Errorf("version=%q path=%q base=%q", res.Version, ep.Path, res.EnvSeed.BaseURL)
		}
		if q := findParam(ep.Params, model.InQuery, "verbose"); q == nil || q.Default != "1" {
			t.Errorf("query from raw URL = %+v", q)
		}
		h := findParam(ep.Headers, model.InHeader, "Authorization")
		if ep.Auth == nil || ep.Auth.Type != model.AuthBasic || h == nil || h.Default != "Basic {{basic_auth}}" {
			t.Errorf("basic auth = %+v header = %+v", ep.Auth, h)
		}
		if res.EnvSeed.Vars[0].Value != "dTpw" || !res.EnvSeed.Vars[0].Secret {
			t.Errorf("basic credentials seed = %+v", res.EnvSeed.Vars)
		}
	})

	t.Run("undefined host variable warns", func(t *testing.T) {
		doc := `{"info":{"name":"X","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
			"item":[{"name":"Ping","request":{"method":"GET","url":"{{host}}/ping"}}]}`
		res, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		if res.EnvSeed.BaseURL != "" || !hasWarning(res, "{{host}}") {
			t.Errorf("base=%q warnings=%v", res.EnvSeed.BaseURL, res.Warnings)
		}
	})

	t.Run("host variable resolves base url, request as string, graphql body", func(t *testing.T) {
		doc := `{"info":{"name":"X","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
			"variable":[{"key":"api","value":"https://gql.example.com"}],
			"item":[{"name":"Raw","request":"{{api}}/status"},
			        {"name":"Query","request":{"method":"POST","url":"{{api}}/graphql",
			          "body":{"mode":"graphql","graphql":{"query":"{ me { id } }","variables":"{\"a\":1}"}}}}]}`
		res, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		if res.EnvSeed.BaseURL != "https://gql.example.com" || res.Endpoints[0].Method != "GET" || res.Endpoints[0].Path != "/status" {
			t.Errorf("base=%q first=%s %s", res.EnvSeed.BaseURL, res.Endpoints[0].Method, res.Endpoints[0].Path)
		}
		if b := res.Endpoints[1].Body; b == nil || string(b.Example) != `{"query":"{ me { id } }","variables":{"a":1}}` {
			t.Errorf("graphql body = %+v", b)
		}
	})

	t.Run("literal bearer token reuses matching collection variable", func(t *testing.T) {
		doc := `{"info":{"name":"X","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
			"variable":[{"key":"token","value":"abc"}],
			"auth":{"type":"bearer","bearer":[{"key":"token","value":"abc"}]},
			"item":[{"name":"A","request":{"method":"GET","url":"https://x.io/a","auth":{"type":"bearer","bearer":[{"key":"token","value":"other"}]}}},
			        {"name":"B","request":{"method":"GET","url":"https://x.io/b"}}]}`
		res, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		a := findParam(res.Endpoints[0].Headers, model.InHeader, "Authorization")
		b := findParam(res.Endpoints[1].Headers, model.InHeader, "Authorization")
		if a.Default != "Bearer {{token_2}}" || b.Default != "Bearer {{token}}" {
			t.Errorf("a=%q b=%q", a.Default, b.Default)
		}
	})

	t.Run("duplicate method and path warns", func(t *testing.T) {
		doc := `{"info":{"name":"X","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
			"item":[{"name":"A","request":{"method":"GET","url":"https://x.io/a"}},{"name":"A2","request":{"method":"GET","url":"https://x.io/a"}}]}`
		res, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		if !hasWarning(res, "share a method and path") {
			t.Errorf("warnings = %v", res.Warnings)
		}
	})

	t.Run("malformed collection shape", func(t *testing.T) {
		_, err := Parse([]byte(`{"info":{"name":"X","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},"item":"nope"}`))
		if err == nil {
			t.Fatal("expected error")
		}
	})
}
