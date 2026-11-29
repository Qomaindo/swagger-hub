package importer

import (
	"encoding/json"
	"reflect"
	"testing"
)

func mustDecode(t *testing.T, s string) any {
	t.Helper()
	v, err := decodeJSON([]byte(s))
	if err != nil {
		t.Fatalf("decode %s: %v", s, err)
	}
	return v
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInferSchema(t *testing.T) {
	v := mustDecode(t, `{"amount":4900,"rate":1.5,"currency":"usd","capture":true,"note":null,
		"created_at":"2026-01-02T03:04:05Z","tags":["a"],"empty":[],"meta":{"order_id":"o1"}}`)
	got := asJSON(t, InferSchema(v))
	want := `{"properties":{` +
		`"amount":{"type":"integer"},` +
		`"capture":{"type":"boolean"},` +
		`"created_at":{"format":"date-time","type":"string"},` +
		`"currency":{"type":"string"},` +
		`"empty":{"items":{},"type":"array"},` +
		`"meta":{"properties":{"order_id":{"type":"string"}},"required":["order_id"],"type":"object"},` +
		`"note":{"nullable":true},` +
		`"rate":{"type":"number"},` +
		`"tags":{"items":{"type":"string"},"type":"array"}},` +
		`"required":["amount","capture","created_at","currency","empty","meta","note","rate","tags"],` +
		`"type":"object"}`
	if got != want {
		t.Errorf("schema mismatch\n got: %s\nwant: %s", got, want)
	}
}

func TestInferSchemaFloat64(t *testing.T) {
	if got := InferSchema(float64(3)); got["type"] != "integer" {
		t.Errorf("3.0 -> %v", got)
	}
	if got := InferSchema(3.25); got["type"] != "number" {
		t.Errorf("3.25 -> %v", got)
	}
}

func TestExampleFromSchema(t *testing.T) {
	cases := []struct {
		name   string
		schema string
		want   string
	}{
		{"explicit example wins", `{"type":"string","example":"hello"}`, `"hello"`},
		{"default", `{"type":"integer","default":5}`, `5`},
		{"enum", `{"type":"string","enum":["active","inactive"]}`, `"active"`},
		{"examples array", `{"type":"string","examples":["first"]}`, `"first"`},
		{"formats", `{"type":"object","properties":{"at":{"type":"string","format":"date-time"},"id":{"type":"string","format":"uuid"},"mail":{"type":"string","format":"email"}}}`,
			`{"at":"2026-01-01T00:00:00Z","id":"3fa85f64-5717-4562-b3fc-2c963f66afa6","mail":"user@example.com"}`},
		{"primitives", `{"properties":{"n":{"type":"integer"},"f":{"type":"number"},"b":{"type":"boolean"},"s":{"type":"string"}}}`,
			`{"b":true,"f":0.0,"n":0,"s":"string"}`},
		{"array", `{"type":"array","items":{"type":"integer"}}`, `[0]`},
		{"array without items", `{"type":"array"}`, `[]`},
		{"oas31 nullable type", `{"type":["null","string"]}`, `"string"`},
		{"allOf merges", `{"allOf":[{"properties":{"a":{"type":"integer"}}},{"properties":{"b":{"type":"boolean"}}}]}`, `{"a":0,"b":true}`},
		{"oneOf first", `{"oneOf":[{"type":"boolean"},{"type":"string"}]}`, `true`},
		{"unknown", `{}`, `null`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := mustDecode(t, tc.schema).(map[string]any)
			if got := asJSON(t, ExampleFromSchema(s)); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestExampleFromSchemaDepthLimit(t *testing.T) {
	// Build a schema nested deeper than the limit; generation must stop, not recurse forever.
	s := map[string]any{"type": "string"}
	for i := 0; i < 20; i++ {
		s = map[string]any{"type": "object", "properties": map[string]any{"child": s}}
	}
	ex := ExampleFromSchema(s)
	depth := 0
	for {
		m, ok := ex.(map[string]any)
		if !ok {
			break
		}
		ex = m["child"]
		depth++
	}
	if depth > maxExampleDepth+1 {
		t.Errorf("depth %d exceeds limit", depth)
	}
	if reflect.DeepEqual(ex, "string") {
		t.Error("expected generation to stop before the leaf")
	}
}
