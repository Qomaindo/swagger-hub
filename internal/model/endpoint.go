// Package model holds the normalized API description types shared by the importer,
// the store (as JSONB column values) and the HTTP handlers.
package model

import "encoding/json"

// Param locations.
const (
	InPath   = "path"
	InQuery  = "query"
	InHeader = "header"
	InCookie = "cookie"
)

// Auth types.
const (
	AuthBearer = "bearer"
	AuthAPIKey = "apikey"
	AuthBasic  = "basic"
)

// Param is a path, query, header or cookie parameter.
type Param struct {
	Name        string `json:"name"`
	In          string `json:"in"`
	Type        string `json:"type,omitempty"`
	Required    bool   `json:"required"`
	Default     string `json:"default,omitempty"`
	Description string `json:"description,omitempty"`
}

// Body is a request body. Example holds the original JSON bytes so key order is preserved;
// non-JSON bodies are stored as a JSON string.
type Body struct {
	ContentType string          `json:"content_type"`
	Example     json.RawMessage `json:"example,omitempty"`
	Schema      map[string]any  `json:"schema,omitempty"`
}

// Response is one documented response. Status is a code such as "200" or "default".
type Response struct {
	Status      string          `json:"status"`
	Description string          `json:"description,omitempty"`
	ContentType string          `json:"content_type,omitempty"`
	Example     json.RawMessage `json:"example,omitempty"`
}

// Auth describes how an endpoint authenticates. Name is the scheme name (e.g. "bearerAuth")
// or, for API keys, the header/query parameter name.
type Auth struct {
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
	In   string `json:"in,omitempty"`
}

// Endpoint is one normalized operation.
type Endpoint struct {
	ID          int64      `json:"id,omitempty"`
	ProjectID   int64      `json:"project_id,omitempty"`
	FolderTag   string     `json:"folder_tag"`
	Method      string     `json:"method"`
	Path        string     `json:"path"`
	Summary     string     `json:"summary"`
	Description string     `json:"description,omitempty"`
	SortOrder   int        `json:"sort_order"`
	Headers     []Param    `json:"headers"`
	Params      []Param    `json:"params"`
	Body        *Body      `json:"body,omitempty"`
	Responses   []Response `json:"responses"`
	Auth        *Auth      `json:"auth,omitempty"`
	// Edited is set once the endpoint was changed or added in Swagger Hub; a re-import can keep it.
	Edited bool `json:"edited"`
	// SourceKey is "METHOD path" as last imported (empty for endpoints added by hand). It lets a
	// re-import match an edited endpoint even after its method or path changed.
	SourceKey string `json:"-"`
}

// EndpointKey is the key a re-import matches endpoints by.
func EndpointKey(method, path string) string { return method + " " + path }

// Variable is an environment variable. Secret values are masked in the UI and exports.
type Variable struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

// HeaderKV is a default header injected into Try It Out requests.
type HeaderKV struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Enabled bool   `json:"enabled"`
}
