// Package importer turns Postman collections and OpenAPI/Swagger documents into
// normalized endpoints, and builds an OpenAPI 3.0.3 spec from them.
package importer

import (
	"encoding/json"
	"errors"

	"swagger-hub/internal/model"
)

// Format identifies the kind of document that was imported.
type Format string

const (
	FormatPostman  Format = "postman"
	FormatOpenAPI  Format = "openapi"
	FormatSwagger2 Format = "swagger2"
)

// MaxSize is the largest document Parse accepts (25 MB).
const MaxSize = 25 << 20

// Errors returned by Detect and Parse. Use errors.Is to test for them.
var (
	ErrTooLarge      = errors.New("file is larger than 25 MB")
	ErrInvalidJSON   = errors.New("invalid JSON")
	ErrUnknownFormat = errors.New("unrecognized format: expected a Postman Collection v2.x, OpenAPI 3.x or Swagger 2.0 document")
)

// EnvSeed is what an import suggests for the Development environment.
type EnvSeed struct {
	BaseURL string           `json:"base_url"`
	Vars    []model.Variable `json:"variables"`
}

// Result is the outcome of parsing one document.
type Result struct {
	Format      Format           `json:"format"`
	Title       string           `json:"title"`
	Version     string           `json:"version"`
	Description string           `json:"description"`
	Endpoints   []model.Endpoint `json:"endpoints"`
	Tags        []string         `json:"tags"`
	EnvSeed     EnvSeed          `json:"env_seed"`
	Warnings    []string         `json:"warnings"`
	// Spec is an OpenAPI document: the original one for OpenAPI/Swagger imports,
	// or one built by BuildSpec for Postman imports.
	Spec json.RawMessage `json:"-"`
}

// MethodCounts returns the number of endpoints per HTTP method.
func (r *Result) MethodCounts() map[string]int {
	counts := map[string]int{}
	for _, e := range r.Endpoints {
		counts[e.Method]++
	}
	return counts
}

func (r *Result) warn(msg string) {
	for _, w := range r.Warnings {
		if w == msg {
			return
		}
	}
	r.Warnings = append(r.Warnings, msg)
}

// tagList records tags in first-seen order.
type tagList struct {
	seen  map[string]bool
	order []string
}

func (t *tagList) add(tag string) {
	if t.seen == nil {
		t.seen = map[string]bool{}
	}
	if !t.seen[tag] {
		t.seen[tag] = true
		t.order = append(t.order, tag)
	}
}
