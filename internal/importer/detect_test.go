package importer

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestDetect(t *testing.T) {
	cases := []struct {
		name    string
		doc     string
		want    Format
		wantErr error
		errText string
	}{
		{"postman v2.1", `{"info":{"name":"x","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},"item":[]}`, FormatPostman, nil, ""},
		{"postman v2.0", `{"info":{"name":"x","schema":"https://schema.getpostman.com/json/collection/v2.0.0/collection.json"},"item":[]}`, FormatPostman, nil, ""},
		{"postman new schema host", `{"info":{"name":"x","schema":"https://schema.postman.com/json/collection/v2.1.0/collection.json"},"item":[]}`, FormatPostman, nil, ""},
		{"postman without schema", `{"info":{"name":"x"},"item":[]}`, FormatPostman, nil, ""},
		{"openapi 3.0", `{"openapi":"3.0.3","info":{"title":"x","version":"1"},"paths":{}}`, FormatOpenAPI, nil, ""},
		{"openapi 3.1", `{"openapi":"3.1.0","info":{"title":"x","version":"1"},"paths":{}}`, FormatOpenAPI, nil, ""},
		{"swagger 2", `{"swagger":"2.0","info":{"title":"x","version":"1"},"paths":{}}`, FormatSwagger2, nil, ""},
		{"bom prefix", "\xef\xbb\xbf" + `{"openapi":"3.0.0","paths":{}}`, FormatOpenAPI, nil, ""},
		{"openapi 4", `{"openapi":"4.0.0"}`, "", ErrUnknownFormat, "not supported"},
		{"swagger 1.2", `{"swagger":"1.2"}`, "", ErrUnknownFormat, "not supported"},
		{"postman v1", `{"name":"x","requests":[]}`, "", ErrUnknownFormat, "v1"},
		{"unknown object", `{"hello":"world"}`, "", ErrUnknownFormat, ""},
		{"array", `[1,2,3]`, "", ErrUnknownFormat, "JSON object"},
		{"invalid json", "{\n  \"a\": 1,\n  \"b\": }", "", ErrInvalidJSON, "line 3"},
		{"trailing data", `{"openapi":"3.0.0"} {}`, "", ErrInvalidJSON, ""},
		{"empty", ``, "", ErrInvalidJSON, ""},
		{"nul in value", `{"openapi":"3.0.0","info":{"title":"a\u0000b"},"paths":{}}`, "", ErrInvalidJSON, "NUL"},
		{"nul in key", `{"openapi":"3.0.0","paths":{"/x\u0000":{}}}`, "", ErrInvalidJSON, "NUL"},
		{"escaped backslash is fine", `{"openapi":"3.0.0","info":{"title":"a\\u0000b"},"paths":{}}`, FormatOpenAPI, nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Detect([]byte(tc.doc))
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if tc.errText != "" && !strings.Contains(err.Error(), tc.errText) {
					t.Errorf("err %q does not mention %q", err, tc.errText)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("format = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDetectTooLarge(t *testing.T) {
	big := bytes.Repeat([]byte(" "), MaxSize+1)
	if _, err := Detect(big); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if _, err := Parse(big); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Parse err = %v, want ErrTooLarge", err)
	}
}

func TestParseEmptyDocumentWarns(t *testing.T) {
	res, err := Parse([]byte(`{"openapi":"3.0.0","info":{"title":"Empty","version":"1"},"paths":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Endpoints) != 0 || len(res.Warnings) == 0 {
		t.Fatalf("want no endpoints and a warning, got %d endpoints, warnings %v", len(res.Endpoints), res.Warnings)
	}
	if res.Tags == nil || res.EnvSeed.Vars == nil {
		t.Error("nil slices should be normalized to empty")
	}
}

func TestOrderedKeys(t *testing.T) {
	got := orderedKeys([]byte(`{"/b":{"x":[1,{"y":2}]},"/a":1,"/c":"s"}`))
	want := []string{"/b", "/a", "/c"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	if orderedKeys([]byte(`[1]`)) != nil {
		t.Error("non-object should return nil")
	}
}
