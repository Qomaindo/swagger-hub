package importer

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"swagger-hub/internal/model"
)

func decodeSpec(t *testing.T, spec json.RawMessage) map[string]any {
	t.Helper()
	v, err := decodeJSON(spec)
	if err != nil {
		t.Fatalf("spec is not valid JSON: %v", err)
	}
	return v.(map[string]any)
}

func TestBuildSpecFromPostman(t *testing.T) {
	res := parseFixture(t, "postman_basic.json")
	spec := string(res.Spec)
	doc := decodeSpec(t, res.Spec)

	if doc["openapi"] != "3.0.3" {
		t.Errorf("openapi = %v", doc["openapi"])
	}
	info := getMap(doc, "info")
	if info["title"] != "Core Payment API" || info["version"] != "2.4.0" {
		t.Errorf("info = %v", info)
	}
	if servers := getSlice(doc, "servers"); len(servers) != 1 || getString(servers[0].(map[string]any), "url") != "https://api.example.com/v2" {
		t.Errorf("servers = %v", servers)
	}

	schemes := getMap(getMap(doc, "components"), "securitySchemes")
	if getString(getMap(schemes, "bearerAuth"), "scheme") != "bearer" || getString(getMap(schemes, "apiKeyAuth"), "name") != "X-Refund-Key" {
		t.Errorf("security schemes = %v", schemes)
	}

	create := getMap(getMap(getMap(doc, "paths"), "/charges"), "post")
	for _, p := range getSlice(create, "parameters") {
		name := strings.ToLower(getString(p.(map[string]any), "name"))
		if name == "authorization" || name == "content-type" {
			t.Errorf("reserved header %q must not be a parameter", name)
		}
	}
	media := getMap(getMap(getMap(create, "requestBody"), "content"), "application/json")
	if getMap(media, "schema")["type"] != "object" || getMap(media, "example")["currency"] != "usd" {
		t.Errorf("request body media = %v", media)
	}
	if getString(getMap(getMap(create, "responses"), "201"), "description") != "Created" {
		t.Errorf("responses = %v", getMap(create, "responses"))
	}

	refund := getMap(getMap(getMap(doc, "paths"), "/charges/{charge_id}/refunds"), "post")
	for _, p := range getSlice(refund, "parameters") {
		pm := p.(map[string]any)
		if getString(pm, "name") == "X-Refund-Key" {
			t.Error("API key parameter should be described by the security scheme, not a parameter")
		}
		if getString(pm, "name") == "charge_id" && pm["example"] != nil {
			t.Errorf("{{var}} defaults must not become examples: %v", pm)
		}
	}

	// Secrets never leak into the spec; HTML-ish examples are not escaped.
	for _, secret := range []string{"tok_123", "secret-literal", "dTpw"} {
		if strings.Contains(spec, secret) {
			t.Errorf("spec contains secret %q", secret)
		}
	}
	if !strings.Contains(spec, `"<file>"`) {
		t.Error(`expected unescaped "<file>" example in spec`)
	}
}

func TestBuildSpecDefaultsAndDuplicates(t *testing.T) {
	eps := []model.Endpoint{
		{Method: "GET", Path: "/a", Summary: "first", Responses: []model.Response{{Status: "418"}}},
		{Method: "GET", Path: "/a", Summary: "second"},
		{Method: "POST", Path: "/a", Summary: "no responses"},
	}
	raw, err := BuildSpec(SpecMeta{}, eps, nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeSpec(t, raw)
	if info := getMap(doc, "info"); info["title"] != "Untitled API" || info["version"] != "1.0.0" {
		t.Errorf("info defaults = %v", info)
	}
	a := getMap(getMap(doc, "paths"), "/a")
	if getString(getMap(a, "get"), "summary") != "first" {
		t.Errorf("first endpoint should win: %v", a["get"])
	}
	if d := getString(getMap(getMap(getMap(a, "get"), "responses"), "418"), "description"); d != "I'm a teapot" {
		t.Errorf("status text description = %q", d)
	}
	if getMap(getMap(getMap(a, "post"), "responses"), "200") == nil {
		t.Error("operation without responses should get a 200")
	}
	if doc["servers"] != nil || doc["components"] != nil {
		t.Errorf("empty servers/components should be omitted: %v", doc)
	}
}

// Postman -> BuildSpec -> Parse as OpenAPI keeps the operations, tags and auth.
func TestPostmanSpecRoundTrip(t *testing.T) {
	original := parseFixture(t, "postman_basic.json")
	again, err := Parse(original.Spec)
	if err != nil {
		t.Fatalf("re-parse generated spec: %v", err)
	}
	if again.Format != FormatOpenAPI || again.Title != original.Title || again.Version != original.Version {
		t.Errorf("meta = %q %q %q", again.Format, again.Title, again.Version)
	}

	set := func(r *Result) string {
		keys := endpointKeys(r)
		sort.Strings(keys)
		return strings.Join(keys, "|")
	}
	if set(again) != set(original) {
		t.Errorf("operations differ\n got: %s\nwant: %s", set(again), set(original))
	}
	if strings.Join(again.Tags, "|") != strings.Join(original.Tags, "|") {
		t.Errorf("tags = %v, want %v", again.Tags, original.Tags)
	}
	if again.EnvSeed.BaseURL != original.EnvSeed.BaseURL {
		t.Errorf("base url = %q, want %q", again.EnvSeed.BaseURL, original.EnvSeed.BaseURL)
	}

	byKey := map[string]model.Endpoint{}
	for _, ep := range again.Endpoints {
		byKey[ep.Method+" "+ep.Path] = ep
	}
	for _, ep := range original.Endpoints {
		got := byKey[ep.Method+" "+ep.Path]
		if (ep.Auth == nil) != (got.Auth == nil) || (ep.Auth != nil && ep.Auth.Type != got.Auth.Type) {
			t.Errorf("%s %s auth = %+v, want %+v", ep.Method, ep.Path, got.Auth, ep.Auth)
		}
		if ep.FolderTag != got.FolderTag {
			t.Errorf("%s %s tag = %q, want %q", ep.Method, ep.Path, got.FolderTag, ep.FolderTag)
		}
		if (ep.Body == nil) != (got.Body == nil) {
			t.Errorf("%s %s body presence differs", ep.Method, ep.Path)
		}
	}
}
