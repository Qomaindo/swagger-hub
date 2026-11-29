package importer

import (
	"strconv"
	"testing"
	"time"
)

// countNodes counts every map and slice element produced, to measure expansion.
func countNodes(v any) int {
	switch node := v.(type) {
	case map[string]any:
		n := 1
		for _, child := range node {
			n += countNodes(child)
		}
		return n
	case []any:
		n := 1
		for _, child := range node {
			n += countNodes(child)
		}
		return n
	default:
		return 1
	}
}

func hasTruncationMarker(v any) bool {
	switch node := v.(type) {
	case map[string]any:
		if d, _ := node["description"].(string); d == "Schema too large to expand" {
			return true
		}
		for _, child := range node {
			if hasTruncationMarker(child) {
				return true
			}
		}
	case []any:
		for _, child := range node {
			if hasTruncationMarker(child) {
				return true
			}
		}
	}
	return false
}

// Without the node budget this diamond-shaped $ref graph expands to billions of nodes.
func TestInlineFanOutIsBounded(t *testing.T) {
	const levels = 40
	const width = 8

	schemas := map[string]any{}
	for i := 0; i < levels; i++ {
		props := map[string]any{}
		if i < levels-1 {
			for w := 0; w < width; w++ {
				props["p"+strconv.Itoa(w)] = map[string]any{
					"$ref": "#/components/schemas/s" + strconv.Itoa(i+1),
				}
			}
		} else {
			props["leaf"] = map[string]any{"type": "string"}
		}
		schemas["s"+strconv.Itoa(i)] = map[string]any{
			"type":       "object",
			"properties": props,
		}
	}
	doc := map[string]any{"components": map[string]any{"schemas": schemas}}
	r := &refResolver{doc: doc, warn: func(string) {}}

	done := make(chan any, 1)
	go func() {
		done <- r.inline(map[string]any{"$ref": "#/components/schemas/s0"})
	}()

	select {
	case out := <-done:
		if n := countNodes(out); n > maxInlineNodes*4 {
			t.Fatalf("fan-out not bounded: produced %d nodes (budget %d)", n, maxInlineNodes)
		}
		if !hasTruncationMarker(out) {
			t.Error("expected a truncation placeholder when the budget is exhausted")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("inline did not terminate within 10s: fan-out budget not enforced")
	}
}

func TestInlineSmallSchemaUntouched(t *testing.T) {
	doc := map[string]any{"components": map[string]any{"schemas": map[string]any{
		"Pet": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":   map[string]any{"type": "integer"},
				"name": map[string]any{"type": "string"},
				"tag":  map[string]any{"$ref": "#/components/schemas/Tag"},
			},
		},
		"Tag": map[string]any{"type": "object", "properties": map[string]any{
			"label": map[string]any{"type": "string"},
		}},
	}}}
	r := &refResolver{doc: doc, warn: func(s string) { t.Errorf("unexpected warning: %s", s) }}

	out := r.inline(map[string]any{"$ref": "#/components/schemas/Pet"})
	if hasTruncationMarker(out) {
		t.Fatal("small schema should not be truncated")
	}
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("expected object, got %T", out)
	}
	props, _ := m["properties"].(map[string]any)
	tag, _ := props["tag"].(map[string]any)
	tagProps, _ := tag["properties"].(map[string]any)
	if _, ok := tagProps["label"]; !ok {
		t.Errorf("nested $ref should be inlined, got %v", out)
	}
}
