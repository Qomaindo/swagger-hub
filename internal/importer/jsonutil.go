package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"swagger-hub/internal/jsonx"
)

// decodeJSON decodes with UseNumber so large integers keep their precision.
func decodeJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("unexpected data after the top-level value")
	}
	return v, nil
}

// syntaxError turns a JSON decode error into an ErrInvalidJSON with a line and column.
func syntaxError(raw []byte, err error) error {
	var se *json.SyntaxError
	if errors.As(err, &se) {
		line, col := lineCol(raw, se.Offset)
		return fmt.Errorf("%w at line %d, column %d: %s", ErrInvalidJSON, line, col, se.Error())
	}
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		line, col := lineCol(raw, te.Offset)
		return fmt.Errorf("%w at line %d, column %d: %s", ErrInvalidJSON, line, col, te.Error())
	}
	return fmt.Errorf("%w: %s", ErrInvalidJSON, err.Error())
}

func lineCol(raw []byte, offset int64) (int, int) {
	if offset > int64(len(raw)) {
		offset = int64(len(raw))
	}
	line, col := 1, 1
	for _, c := range raw[:offset] {
		if c == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}

// rawOrString returns b compacted when it is valid JSON, otherwise b encoded as a JSON string.
// Empty input returns nil.
func rawOrString(b []byte) (json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return nil, false
	}
	if json.Valid(trimmed) {
		var buf bytes.Buffer
		if err := json.Compact(&buf, trimmed); err == nil {
			return json.RawMessage(buf.Bytes()), true
		}
	}
	s, _ := marshalPlain(string(b))
	return json.RawMessage(s), false
}

// marshalPlain is json.Marshal without HTML escaping, so examples like "<file>" stay readable.
func marshalPlain(v any) ([]byte, error) { return jsonx.Marshal(v) }

// mustRaw marshals a decoded value back to JSON. Values from decodeJSON always marshal.
func mustRaw(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	b, err := marshalPlain(v)
	if err != nil {
		return nil
	}
	return json.RawMessage(b)
}

// textOf reads a field that may be a string or an object with a "content" string
// (Postman descriptions), returning "" for anything else.
func textOf(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Content string `json:"content"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.Content)
	}
	return ""
}

// stringify renders a scalar JSON value as text. Objects and arrays are rendered as compact JSON.
func stringify(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(b)
	}
}

// Small accessors for map[string]any documents.

func getMap(m map[string]any, key string) map[string]any {
	v, _ := m[key].(map[string]any)
	return v
}

func getSlice(m map[string]any, key string) []any {
	v, _ := m[key].([]any)
	return v
}

func getString(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	}
	return ""
}

func getBool(m map[string]any, key string) bool {
	v, _ := m[key].(bool)
	return v
}

// orderedKeys returns the keys of a JSON object in document order.
func orderedKeys(raw json.RawMessage) []string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return keys
		}
		key, ok := tok.(string)
		if !ok {
			return keys
		}
		keys = append(keys, key)
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return keys
		}
	}
	return keys
}

// containsNUL reports whether any key or string value in a decoded JSON value holds U+0000.
func containsNUL(v any) bool {
	switch t := v.(type) {
	case string:
		return strings.ContainsRune(t, 0)
	case map[string]any:
		for k, val := range t {
			if strings.ContainsRune(k, 0) || containsNUL(val) {
				return true
			}
		}
	case []any:
		for _, val := range t {
			if containsNUL(val) {
				return true
			}
		}
	}
	return false
}
