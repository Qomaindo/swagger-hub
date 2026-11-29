package changelog

import (
	"encoding/json"
	"strings"
	"testing"

	"swagger-hub/internal/model"
)

func ep(method, path string) model.Endpoint {
	return model.Endpoint{Method: method, Path: path, Summary: method + " " + path}
}

func texts(c Change) string {
	var out []string
	for _, d := range c.Details {
		mark := ""
		if d.Breaking {
			mark = "!"
		}
		out = append(out, mark+d.Text)
	}
	return strings.Join(out, "|")
}

func TestDiffAddedRemovedChanged(t *testing.T) {
	before := []model.Endpoint{ep("GET", "/pets"), ep("DELETE", "/pets/{id}"), ep("GET", "/pets/{id}")}
	same := ep("GET", "/pets/{id}")
	changed := ep("GET", "/pets")
	changed.Summary = "List all pets"
	after := []model.Endpoint{changed, same, ep("POST", "/pets")}

	cl := Diff(before, after)
	if cl.Summary != (Summary{Added: 1, Removed: 1, Changed: 1, Breaking: 1}) {
		t.Fatalf("summary = %+v", cl.Summary)
	}
	got := []string{}
	for _, c := range cl.Changes {
		got = append(got, c.Kind+" "+c.Method+" "+c.Path)
	}
	if strings.Join(got, ",") != "removed DELETE /pets/{id},changed GET /pets,added POST /pets" {
		t.Errorf("order = %v", got)
	}
	if !cl.Changes[0].Breaking || cl.Changes[1].Breaking || texts(cl.Changes[1]) != "Summary changed" {
		t.Errorf("changes = %+v", cl.Changes)
	}
}

func TestDiffParamsBodyResponsesAuth(t *testing.T) {
	a := ep("POST", "/orders")
	a.Params = []model.Param{
		{Name: "page", In: "query", Type: "integer"},
		{Name: "limit", In: "query", Type: "integer", Required: true},
		{Name: "legacy", In: "query"},
	}
	a.Headers = []model.Param{{Name: "X-Trace", In: "header"}}
	a.Body = &model.Body{ContentType: "application/json", Schema: map[string]any{
		"properties": map[string]any{"qty": map[string]any{"type": "integer"}, "note": map[string]any{"type": "string"}},
		"required":   []any{"qty"},
	}}
	a.Responses = []model.Response{
		{Status: "200", Example: json.RawMessage(`{"id":1,"total":10,"old":true}`)},
		{Status: "404"},
	}

	b := a
	b.Params = []model.Param{
		{Name: "page", In: "query", Type: "string", Required: true}, // now required + retyped
		{Name: "limit", In: "query", Type: "integer"},               // now optional
		{Name: "sort", In: "query", Required: true},                 // new required
	}
	b.Headers = []model.Param{{Name: "x-trace", In: "header"}} // same header, other case
	b.Body = &model.Body{ContentType: "application/json", Schema: map[string]any{
		"properties": map[string]any{"qty": map[string]any{"type": "string"}, "sku": map[string]any{"type": "string"}},
		"required":   []any{"qty", "sku"},
	}}
	b.Responses = []model.Response{
		{Status: "201", Example: json.RawMessage(`{}`)},
		{Status: "404"},
	}
	b.Auth = &model.Auth{Type: "bearer"}

	cl := Diff([]model.Endpoint{a}, []model.Endpoint{b})
	if len(cl.Changes) != 1 || !cl.Changes[0].Breaking || cl.Summary.Breaking != 1 {
		t.Fatalf("changelog = %+v", cl)
	}
	got := texts(cl.Changes[0])
	for _, want := range []string{
		"!Query parameter `page` is now required",
		"!Type of query parameter `page` changed from integer to string",
		"Query parameter `limit` is now optional",
		"!New required query parameter `sort`",
		"Query parameter `legacy` removed",
		"!New required body field `sku`",
		"!Type of body field `qty` changed from integer to string",
		"Body field `note` removed",
		"New response 201",
		"!Response 200 removed",
		"!Now requires authentication (bearer)",
	} {
		if !strings.Contains("|"+got+"|", "|"+want+"|") {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "X-Trace") || strings.Contains(got, "404") {
		t.Errorf("unchanged items reported: %s", got)
	}
}

func TestDiffResponseExampleFields(t *testing.T) {
	a := ep("GET", "/me")
	a.Responses = []model.Response{{Status: "200", Example: json.RawMessage(`{"id":1,"name":"a","age":3}`)}}
	b := a
	b.Responses = []model.Response{{Status: "200", Example: json.RawMessage(`{"id":"1","name":"b","email":"x"}`)}}
	got := texts(Diff([]model.Endpoint{a}, []model.Endpoint{b}).Changes[0])
	want := "Response 200: new field `email`|!Response 200: type of `id` changed from number to string|!Response 200: field `age` removed"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	// Same JSON written differently is not a change.
	c := a
	c.Responses = []model.Response{{Status: "200", Example: json.RawMessage(`{ "id": 1, "name": "a", "age": 3 }`)}}
	if cl := Diff([]model.Endpoint{a}, []model.Endpoint{c}); len(cl.Changes) != 0 {
		t.Errorf("reformatted example reported: %+v", cl.Changes)
	}
}

func TestInitial(t *testing.T) {
	cl := Initial(7)
	if !cl.Initial || cl.Summary.Added != 7 || cl.Changes == nil {
		t.Errorf("initial = %+v", cl)
	}
}
