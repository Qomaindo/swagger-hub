package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"swagger-hub/internal/model"
)

// Detect identifies the document format without fully parsing it.
func Detect(raw []byte) (Format, error) {
	if len(raw) > MaxSize {
		return "", ErrTooLarge
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")) // UTF-8 BOM

	v, err := decodeJSON(raw)
	if err != nil {
		return "", syntaxError(raw, err)
	}
	// PostgreSQL cannot store U+0000 in text or jsonb, so such a document would fail on save.
	if containsNUL(v) {
		return "", fmt.Errorf(`%w: the document contains NUL (\u0000) characters, which cannot be stored; remove them and try again`, ErrInvalidJSON)
	}
	doc, ok := v.(map[string]any)
	if !ok {
		return "", fmt.Errorf("%w: the top level must be a JSON object", ErrUnknownFormat)
	}

	if openapi := getString(doc, "openapi"); openapi != "" {
		if strings.HasPrefix(openapi, "3.") {
			return FormatOpenAPI, nil
		}
		return "", fmt.Errorf("%w: OpenAPI version %q is not supported", ErrUnknownFormat, openapi)
	}
	if swagger := getString(doc, "swagger"); swagger != "" {
		if swagger == "2.0" {
			return FormatSwagger2, nil
		}
		return "", fmt.Errorf("%w: Swagger version %q is not supported", ErrUnknownFormat, swagger)
	}

	info := getMap(doc, "info")
	schema := getString(info, "schema")
	if strings.Contains(schema, "collection/v2") {
		return FormatPostman, nil
	}
	if strings.Contains(schema, "collection/v1") || doc["requests"] != nil {
		return "", fmt.Errorf("%w: Postman Collection v1 is not supported; export the collection as v2.1", ErrUnknownFormat)
	}
	if _, hasItems := doc["item"].([]any); hasItems && info != nil {
		// Some tools export v2 collections without info.schema.
		return FormatPostman, nil
	}
	return "", ErrUnknownFormat
}

// Parse detects the format and parses the document.
func Parse(raw []byte) (*Result, error) {
	format, err := Detect(raw)
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))

	var res *Result
	switch format {
	case FormatPostman:
		res, err = parsePostman(raw)
	case FormatOpenAPI, FormatSwagger2:
		res, err = parseOpenAPI(raw, format)
	}
	if err != nil {
		return nil, err
	}
	if len(res.Endpoints) == 0 {
		res.warn("No endpoints were found in this document.")
	}
	if res.Warnings == nil {
		res.Warnings = []string{}
	}
	if res.Tags == nil {
		res.Tags = []string{}
	}
	if res.EnvSeed.Vars == nil {
		res.EnvSeed.Vars = []model.Variable{}
	}
	return res, nil
}

// compactSpec returns raw compacted, for storing original OpenAPI documents.
func compactSpec(raw []byte) json.RawMessage {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return json.RawMessage(raw)
	}
	return json.RawMessage(buf.Bytes())
}
