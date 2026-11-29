package importer

import (
	"strings"
	"testing"

	"swagger-hub/internal/model"
)

func endpointKeys(res *Result) []string {
	keys := make([]string, len(res.Endpoints))
	for i, ep := range res.Endpoints {
		keys[i] = ep.Method + " " + ep.Path
	}
	return keys
}

func TestOpenAPIMetaOrderAndTags(t *testing.T) {
	res := parseFixture(t, "openapi_basic.json")
	if res.Format != FormatOpenAPI || res.Title != "Pet Store" || res.Version != "3.1.0" || res.Description != "Pets and orders." {
		t.Errorf("meta = %q %q %q %q", res.Format, res.Title, res.Version, res.Description)
	}
	// Paths keep document order; methods follow get, put, post, delete, ...
	want := "GET /pets/{petId}|DELETE /pets/{petId}|GET /pets|POST /pets|POST /orders|GET /external"
	if got := strings.Join(endpointKeys(res), "|"); got != want {
		t.Errorf("endpoints\n got: %s\nwant: %s", got, want)
	}
	// Top-level tag order first, then tags in order of first use.
	if got := strings.Join(res.Tags, "|"); got != "store|pets|default" {
		t.Errorf("tags = %s", got)
	}
	if res.EnvSeed.BaseURL != "https://eu.petstore.example.com/v3" {
		t.Errorf("base url = %q", res.EnvSeed.BaseURL)
	}
	if !strings.HasPrefix(string(res.Spec), `{"openapi":"3.0.3"`) {
		t.Errorf("original spec should be kept: %.40s", res.Spec)
	}
}

func TestOpenAPIParamsMergeAndRefs(t *testing.T) {
	ep := parseFixture(t, "openapi_basic.json").Endpoints[0]
	if ep.Summary != "getPet" || ep.FolderTag != "pets" {
		t.Errorf("summary=%q tag=%q", ep.Summary, ep.FolderTag)
	}
	ids := 0
	for _, p := range ep.Params {
		if p.Name == "petId" {
			ids++
		}
	}
	id := findParam(ep.Params, model.InPath, "petId")
	if ids != 1 || id == nil || id.Description != "Pet ID (operation-level)" || id.Type != "integer" || id.Default != "42" || !id.Required {
		t.Errorf("petId merged = %+v (count %d)", id, ids)
	}
	if trace := findParam(ep.Headers, model.InHeader, "X-Trace-Id"); trace == nil || trace.Type != "string" {
		t.Errorf("$ref path-level header param = %+v", trace)
	}

	// Responses: sorted, $ref response resolved, example generated from the $ref schema.
	if len(ep.Responses) != 2 || ep.Responses[0].Status != "200" || ep.Responses[1].Status != "404" {
		t.Fatalf("responses = %+v", ep.Responses)
	}
	if got := string(ep.Responses[0].Example); got != `{"category":{"id":0,"name":"string"},"id":0,"name":"Rex","tags":["string"]}` {
		t.Errorf("generated example = %s", got)
	}
	if nf := ep.Responses[1]; nf.Description != "Not found" || string(nf.Example) != `{"error":"not_found"}` {
		t.Errorf("$ref response = %+v", nf)
	}
}

func TestOpenAPISecurity(t *testing.T) {
	res := parseFixture(t, "openapi_basic.json")
	get, del, orders := res.Endpoints[0], res.Endpoints[1], res.Endpoints[4]

	if get.Auth == nil || get.Auth.Type != model.AuthBearer || get.Auth.Name != "bearerAuth" {
		t.Errorf("global bearer = %+v", get.Auth)
	}
	if h := findParam(get.Headers, model.InHeader, "Authorization"); h == nil || h.Default != "Bearer {{token}}" {
		t.Errorf("Authorization header = %+v", h)
	}
	if del.Auth != nil || findParam(del.Headers, model.InHeader, "Authorization") != nil {
		t.Errorf("security: [] should disable auth, got %+v", del.Auth)
	}
	if orders.Auth == nil || orders.Auth.Type != model.AuthAPIKey || orders.Auth.Name != "X-API-Key" {
		t.Errorf("operation apiKey = %+v", orders.Auth)
	}
	if h := findParam(orders.Headers, model.InHeader, "X-API-Key"); h == nil || h.Default != "{{api_key}}" {
		t.Errorf("api key header = %+v", h)
	}
}

func TestOpenAPIBodiesAndExamples(t *testing.T) {
	res := parseFixture(t, "openapi_basic.json")
	list, create, orders, external := res.Endpoints[2], res.Endpoints[3], res.Endpoints[4], res.Endpoints[5]

	if p := findParam(list.Params, model.InQuery, "limit"); p == nil || p.Default != "20" || p.Required {
		t.Errorf("limit = %+v", p)
	}
	if p := findParam(list.Params, model.InQuery, "status"); p == nil || !p.Required {
		t.Errorf("status = %+v", p)
	}
	if r := list.Responses[0]; r.ContentType != "application/json" || string(r.Example) != `[{"id":1,"name":"Rex"}]` {
		t.Errorf("application/json should be preferred: %+v", r)
	}

	if create.Body == nil || create.Body.ContentType != "application/json" || create.Body.Schema["type"] != "object" {
		t.Fatalf("$ref requestBody = %+v", create.Body)
	}
	if r := create.Responses[0]; r.Status != "201" || string(r.Example) != `{"id":1,"name":"Rex"}` {
		t.Errorf("first named example (sorted) = %+v", r)
	}
	if last := create.Responses[len(create.Responses)-1]; last.Status != "default" {
		t.Errorf("default response should sort last: %+v", create.Responses)
	}

	// Circular schema is cut off instead of recursing forever; +json media type is preferred.
	if orders.Body == nil || orders.Body.ContentType != "application/vnd.api+json" {
		t.Fatalf("orders body = %+v", orders.Body)
	}
	if !strings.Contains(string(mustRaw(orders.Body.Schema)), "Circular reference to Node") {
		t.Errorf("circular schema = %s", mustRaw(orders.Body.Schema))
	}

	if !hasWarning(res, "other.json#/Thing") {
		t.Errorf("external ref should warn: %v", res.Warnings)
	}
	if len(external.Responses) != 1 {
		t.Errorf("external endpoint still parsed: %+v", external.Responses)
	}
}

func TestSwagger2(t *testing.T) {
	res := parseFixture(t, "swagger2_basic.json")
	if res.Format != FormatSwagger2 || res.EnvSeed.BaseURL != "http://inventory.example.com/api" {
		t.Errorf("format=%q base=%q", res.Format, res.EnvSeed.BaseURL)
	}
	if got := strings.Join(endpointKeys(res), "|"); got != "POST /items|PUT /items/{sku}/image" {
		t.Errorf("endpoints = %s", got)
	}

	create := res.Endpoints[0]
	if create.Body == nil || create.Body.ContentType != "application/json" || string(create.Body.Example) != `{"qty":0,"sku":"SKU-1"}` {
		t.Errorf("body param = %+v", create.Body)
	}
	if h := findParam(create.Headers, model.InHeader, "X-Request-Id"); h == nil || h.Default != "req-1" {
		t.Errorf("header = %+v", h)
	}
	if q := findParam(create.Params, model.InQuery, "api_key"); create.Auth == nil || q == nil || q.Default != "{{api_key}}" {
		t.Errorf("apiKey in query: auth=%+v param=%+v", create.Auth, q)
	}
	if r := create.Responses; len(r) != 2 || string(r[0].Example) != `{"qty":0,"sku":"SKU-1"}` || string(r[1].Example) != `{"error":"bad_sku"}` {
		t.Errorf("responses = %+v", r)
	}

	upload := res.Endpoints[1]
	if upload.Body == nil || upload.Body.ContentType != "multipart/form-data" || string(upload.Body.Example) != `{"caption":"front","file":"<file>"}` {
		t.Errorf("formData body = %+v", upload.Body)
	}
	if p := findParam(upload.Params, model.InPath, "sku"); p == nil || !p.Required {
		t.Errorf("sku = %+v", p)
	}
}

func TestSwagger2WithoutHost(t *testing.T) {
	res, err := Parse([]byte(`{"swagger":"2.0","info":{"title":"x","version":"1"},"basePath":"/v1","paths":{"/a":{"get":{"responses":{}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.EnvSeed.BaseURL != "/v1" || !hasWarning(res, "no host") {
		t.Errorf("base=%q warnings=%v", res.EnvSeed.BaseURL, res.Warnings)
	}
	if ep := res.Endpoints[0]; ep.FolderTag != "default" || ep.Summary != "GET /a" || ep.Responses[0].Status != "200" {
		t.Errorf("defaults = %+v", ep)
	}
}
