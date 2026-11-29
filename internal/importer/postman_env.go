package importer

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"swagger-hub/internal/model"
)

// ErrNotEnvironment means the JSON is valid but is not a Postman environment or globals export.
var ErrNotEnvironment = errors.New("not a Postman environment")

// EnvFile is a parsed Postman environment (or globals) export.
type EnvFile struct {
	Name      string           `json:"name"`
	Scope     string           `json:"scope"`    // "environment" or "globals"
	BaseURL   string           `json:"base_url"` // from a base_url / baseUrl variable, if it holds an http(s) URL
	Variables []model.Variable `json:"variables"`
	Warnings  []string         `json:"warnings"`
}

// ParseEnvironment reads a Postman environment export:
//
//	{"name": "...", "values": [{"key": "...", "value": "...", "type": "secret", "enabled": true}],
//	 "_postman_variable_scope": "environment"}
//
// Disabled and nameless variables are skipped with a warning. A variable is secret when Postman
// marks it so or its name looks like one (token, password, ...), the same rule as collections.
func ParseEnvironment(raw []byte) (*EnvFile, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	v, err := decodeJSON(raw)
	if err != nil {
		return nil, syntaxError(raw, err)
	}
	if containsNUL(v) {
		return nil, fmt.Errorf(`%w: the file contains NUL (\u0000) characters, which cannot be stored`, ErrInvalidJSON)
	}
	doc, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: the top level must be a JSON object", ErrNotEnvironment)
	}
	if _, hasItems := doc["item"]; hasItems && doc["info"] != nil {
		return nil, fmt.Errorf("%w: this is a Postman collection; import it with Import JSON instead", ErrNotEnvironment)
	}
	scope := strings.ToLower(getString(doc, "_postman_variable_scope"))
	if scope != "" && scope != "environment" && scope != "globals" {
		return nil, fmt.Errorf("%w: unsupported variable scope %q", ErrNotEnvironment, scope)
	}
	values, ok := doc["values"].([]any)
	if !ok {
		return nil, fmt.Errorf(`%w: expected a Postman environment export with a "values" list`, ErrNotEnvironment)
	}
	if scope == "" {
		scope = "environment"
	}

	out := &EnvFile{Name: strings.TrimSpace(getString(doc, "name")), Scope: scope, Variables: []model.Variable{}, Warnings: []string{}}
	seen := map[string]bool{}
	var disabled, unnamed, dupes int
	for _, item := range values {
		m, ok := item.(map[string]any)
		if !ok {
			unnamed++
			continue
		}
		key := strings.TrimSpace(getString(m, "key"))
		switch {
		case key == "":
			unnamed++
			continue
		case m["enabled"] == false:
			disabled++
			continue
		case seen[key]:
			dupes++
			continue
		}
		seen[key] = true
		out.Variables = append(out.Variables, model.Variable{
			Key:    key,
			Value:  stringify(m["value"]),
			Secret: getString(m, "type") == "secret" || looksSecret(key),
		})
	}
	if disabled > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("Skipped %d disabled %s.", disabled, plural(disabled, "variable", "variables")))
	}
	if unnamed > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("Skipped %d %s without a name.", unnamed, plural(unnamed, "entry", "entries")))
	}
	if dupes > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("Skipped %d duplicate %s; the first one was kept.", dupes, plural(dupes, "variable", "variables")))
	}

	for _, k := range baseURLKeys {
		for _, v := range out.Variables {
			if v.Key != k || strings.TrimSpace(v.Value) == "" {
				continue
			}
			val := strings.TrimRight(strings.TrimSpace(v.Value), "/")
			lower := strings.ToLower(val)
			if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
				out.BaseURL = val
			} else {
				out.Warnings = append(out.Warnings, fmt.Sprintf("{{%s}} is not an http:// or https:// URL, so it was not used as the Base URL.", k))
			}
			break
		}
		if out.BaseURL != "" {
			break
		}
	}
	return out, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
