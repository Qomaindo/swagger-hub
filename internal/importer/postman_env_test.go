package importer

import (
	"errors"
	"strings"
	"testing"

	"swagger-hub/internal/model"
)

const sampleEnv = `{
  "id": "5f1c",
  "name": "Shop local",
  "values": [
    {"key": "baseUrl", "value": "http://localhost:8090/", "type": "default", "enabled": true},
    {"key": "email", "value": "qa@example.com", "type": "default", "enabled": true},
    {"key": "password", "value": "", "type": "secret", "enabled": true},
    {"key": "api_token", "value": "abc", "type": "default", "enabled": true},
    {"key": "retries", "value": 3, "enabled": true},
    {"key": "old", "value": "x", "enabled": false},
    {"key": "email", "value": "dupe@example.com", "enabled": true},
    {"key": "", "value": "nameless"}
  ],
  "_postman_variable_scope": "environment",
  "_postman_exported_using": "Postman/11.0"
}`

func TestParseEnvironment(t *testing.T) {
	f, err := ParseEnvironment([]byte("\xef\xbb\xbf" + sampleEnv))
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "Shop local" || f.Scope != "environment" {
		t.Errorf("name/scope = %q/%q", f.Name, f.Scope)
	}
	if f.BaseURL != "http://localhost:8090" {
		t.Errorf("base url = %q", f.BaseURL)
	}
	want := []model.Variable{
		{Key: "baseUrl", Value: "http://localhost:8090/"},
		{Key: "email", Value: "qa@example.com"},
		{Key: "password", Value: "", Secret: true},
		{Key: "api_token", Value: "abc", Secret: true}, // secret by name
		{Key: "retries", Value: "3"},
	}
	if len(f.Variables) != len(want) {
		t.Fatalf("variables = %+v", f.Variables)
	}
	for i, v := range want {
		if f.Variables[i] != v {
			t.Errorf("variable %d = %+v, want %+v", i, f.Variables[i], v)
		}
	}
	joined := strings.Join(f.Warnings, " | ")
	for _, w := range []string{"1 disabled variable", "1 entry without a name", "1 duplicate variable"} {
		if !strings.Contains(joined, w) {
			t.Errorf("warnings %q missing %q", joined, w)
		}
	}
}

func TestParseEnvironmentVariants(t *testing.T) {
	// Globals exports share the format; a missing scope is treated as an environment.
	for _, doc := range []string{
		`{"name":"G","values":[{"key":"a","value":"1"}],"_postman_variable_scope":"globals"}`,
		`{"name":"E","values":[]}`,
	} {
		if _, err := ParseEnvironment([]byte(doc)); err != nil {
			t.Errorf("%s: %v", doc, err)
		}
	}

	f, err := ParseEnvironment([]byte(`{"values":[{"key":"base_url","value":"{{host}}/v1"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if f.BaseURL != "" || !strings.Contains(strings.Join(f.Warnings, " "), "not an http") {
		t.Errorf("non-URL base: base=%q warnings=%v", f.BaseURL, f.Warnings)
	}

	cases := []struct {
		name, doc string
		want      error
		text      string
	}{
		{"collection", `{"info":{"name":"x","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},"item":[]}`, ErrNotEnvironment, "collection"},
		{"no values", `{"name":"x"}`, ErrNotEnvironment, `"values"`},
		{"array", `[]`, ErrNotEnvironment, "object"},
		{"other scope", `{"values":[],"_postman_variable_scope":"collection"}`, ErrNotEnvironment, "scope"},
		{"invalid json", `{"values": [}`, ErrInvalidJSON, ""},
		{"nul", `{"values":[{"key":"a","value":"x\u0000"}]}`, ErrInvalidJSON, "NUL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseEnvironment([]byte(tc.doc))
			if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.text) {
				t.Errorf("err = %v, want %v containing %q", err, tc.want, tc.text)
			}
		})
	}
}
