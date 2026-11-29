package importer

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

const maxExampleDepth = 8

// InferSchema derives a simple JSON Schema from an example value decoded with decodeJSON.
// Every object key in the example is treated as required.
func InferSchema(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		props := make(map[string]any, len(t))
		required := make([]string, 0, len(t))
		for k, val := range t {
			props[k] = InferSchema(val)
			required = append(required, k)
		}
		sort.Strings(required)
		s := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			s["required"] = required
		}
		return s
	case []any:
		items := map[string]any{}
		if len(t) > 0 {
			items = InferSchema(t[0])
		}
		return map[string]any{"type": "array", "items": items}
	case string:
		s := map[string]any{"type": "string"}
		if _, err := time.Parse(time.RFC3339, t); err == nil {
			s["format"] = "date-time"
		}
		return s
	case json.Number:
		if strings.ContainsAny(t.String(), ".eE") {
			return map[string]any{"type": "number"}
		}
		return map[string]any{"type": "integer"}
	case float64:
		if t == float64(int64(t)) {
			return map[string]any{"type": "integer"}
		}
		return map[string]any{"type": "number"}
	case bool:
		return map[string]any{"type": "boolean"}
	case nil:
		return map[string]any{"nullable": true}
	default:
		return map[string]any{}
	}
}

// ExampleFromSchema builds an example value from a schema whose $refs are already resolved.
func ExampleFromSchema(s map[string]any) any {
	return exampleFromSchema(s, 0)
}

func exampleFromSchema(s map[string]any, depth int) any {
	if s == nil || depth > maxExampleDepth {
		return nil
	}
	for _, key := range []string{"example", "default", "const"} {
		if v, ok := s[key]; ok {
			return v
		}
	}
	if examples := getSlice(s, "examples"); len(examples) > 0 { // JSON Schema / OAS 3.1 style
		return examples[0]
	}
	if enum := getSlice(s, "enum"); len(enum) > 0 {
		return enum[0]
	}
	if all := getSlice(s, "allOf"); len(all) > 0 {
		merged := map[string]any{}
		for _, part := range all {
			if pm, ok := part.(map[string]any); ok {
				if obj, ok := exampleFromSchema(pm, depth+1).(map[string]any); ok {
					for k, v := range obj {
						merged[k] = v
					}
				}
			}
		}
		return merged
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		if alts := getSlice(s, key); len(alts) > 0 {
			if pm, ok := alts[0].(map[string]any); ok {
				return exampleFromSchema(pm, depth+1)
			}
		}
	}

	typ := schemaType(s)
	if typ == "" {
		switch {
		case s["properties"] != nil:
			typ = "object"
		case s["items"] != nil:
			typ = "array"
		}
	}

	switch typ {
	case "object":
		out := map[string]any{}
		for name, prop := range getMap(s, "properties") {
			if pm, ok := prop.(map[string]any); ok {
				out[name] = exampleFromSchema(pm, depth+1)
			}
		}
		return out
	case "array":
		item := exampleFromSchema(getMap(s, "items"), depth+1)
		if item == nil {
			return []any{}
		}
		return []any{item}
	case "string":
		return stringExample(getString(s, "format"))
	case "integer":
		return json.Number("0")
	case "number":
		return json.Number("0.0")
	case "boolean":
		return true
	case "null":
		return nil
	}
	return nil
}

// schemaType reads "type", which OAS 3.1 allows to be an array such as ["string","null"].
func schemaType(s map[string]any) string {
	switch t := s["type"].(type) {
	case string:
		return t
	case []any:
		for _, v := range t {
			if str, ok := v.(string); ok && str != "null" {
				return str
			}
		}
	}
	return ""
}

func stringExample(format string) string {
	switch format {
	case "date-time":
		return "2026-01-01T00:00:00Z"
	case "date":
		return "2026-01-01"
	case "time":
		return "12:00:00"
	case "email":
		return "user@example.com"
	case "uuid":
		return "3fa85f64-5717-4562-b3fc-2c963f66afa6"
	case "uri", "url":
		return "https://example.com"
	case "hostname":
		return "example.com"
	case "ipv4":
		return "192.0.2.1"
	case "byte":
		return "U3dhZ2dlciBIdWI="
	case "password":
		return "********"
	}
	return "string"
}
