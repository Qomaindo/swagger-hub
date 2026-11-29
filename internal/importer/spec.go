package importer

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"swagger-hub/internal/model"
)

// SpecMeta is the info block of a generated spec.
type SpecMeta struct {
	Title       string
	Version     string
	Description string
}

// SpecServer is one entry of the generated spec's servers list.
type SpecServer struct {
	URL         string `json:"url"`
	Description string `json:"description,omitempty"`
}

type oasDoc struct {
	OpenAPI    string                       `json:"openapi"`
	Info       oasInfo                      `json:"info"`
	Servers    []SpecServer                 `json:"servers,omitempty"`
	Tags       []oasTag                     `json:"tags,omitempty"`
	Paths      map[string]map[string]*oasOp `json:"paths"`
	Components *oasComponents               `json:"components,omitempty"`
}

type oasInfo struct {
	Title       string `json:"title"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
}

type oasTag struct {
	Name string `json:"name"`
}

type oasOp struct {
	Tags        []string               `json:"tags,omitempty"`
	Summary     string                 `json:"summary,omitempty"`
	Description string                 `json:"description,omitempty"`
	Parameters  []oasParam             `json:"parameters,omitempty"`
	RequestBody *oasBody               `json:"requestBody,omitempty"`
	Responses   map[string]oasResponse `json:"responses"`
	Security    []map[string][]string  `json:"security,omitempty"`
}

type oasParam struct {
	Name        string         `json:"name"`
	In          string         `json:"in"`
	Required    bool           `json:"required,omitempty"`
	Description string         `json:"description,omitempty"`
	Schema      map[string]any `json:"schema"`
	Example     string         `json:"example,omitempty"`
}

type oasBody struct {
	Content map[string]oasMedia `json:"content"`
}

type oasMedia struct {
	Schema  map[string]any  `json:"schema,omitempty"`
	Example json.RawMessage `json:"example,omitempty"`
}

type oasResponse struct {
	Description string              `json:"description"`
	Content     map[string]oasMedia `json:"content,omitempty"`
}

type oasComponents struct {
	SecuritySchemes map[string]map[string]string `json:"securitySchemes,omitempty"`
}

// Header parameters OpenAPI ignores; they are described by requestBody, responses and security.
var reservedHeaders = map[string]bool{"accept": true, "content-type": true, "authorization": true}

// BuildSpec produces an OpenAPI 3.0.3 document from normalized endpoints. When two endpoints share
// a method and path, the first one wins. Environment variables are never written into the spec.
func BuildSpec(meta SpecMeta, endpoints []model.Endpoint, servers []SpecServer) (json.RawMessage, error) {
	doc := oasDoc{
		OpenAPI: "3.0.3",
		Info: oasInfo{
			Title:       firstNonEmpty(meta.Title, "Untitled API"),
			Version:     firstNonEmpty(meta.Version, "1.0.0"),
			Description: meta.Description,
		},
		Servers: servers,
		Paths:   map[string]map[string]*oasOp{},
	}
	schemes := map[string]map[string]string{}
	var tags tagList

	for _, ep := range endpoints {
		method := strings.ToLower(ep.Method)
		ops := doc.Paths[ep.Path]
		if ops == nil {
			ops = map[string]*oasOp{}
			doc.Paths[ep.Path] = ops
		}
		if ops[method] != nil {
			continue
		}

		op := &oasOp{Summary: ep.Summary, Description: ep.Description, Responses: map[string]oasResponse{}}
		if ep.FolderTag != "" {
			op.Tags = []string{ep.FolderTag}
			tags.add(ep.FolderTag)
		}

		authParam := ""
		if ep.Auth != nil {
			name, scheme := securityScheme(*ep.Auth)
			schemes[name] = scheme
			op.Security = []map[string][]string{{name: {}}}
			if ep.Auth.Type == model.AuthAPIKey {
				authParam = ep.Auth.Name
			}
		}

		for _, p := range append(append([]model.Param{}, ep.Params...), ep.Headers...) {
			if p.In == model.InHeader && reservedHeaders[strings.ToLower(p.Name)] {
				continue
			}
			if authParam != "" && strings.EqualFold(p.Name, authParam) {
				continue
			}
			if p.In == model.InPath && !strings.Contains(ep.Path, "{"+p.Name+"}") {
				continue
			}
			param := oasParam{
				Name: p.Name, In: p.In, Required: p.Required || p.In == model.InPath,
				Description: p.Description, Schema: map[string]any{"type": firstNonEmpty(p.Type, "string")},
			}
			if p.Default != "" && !strings.Contains(p.Default, "{{") {
				param.Example = p.Default
			}
			op.Parameters = append(op.Parameters, param)
		}

		if ep.Body != nil {
			media := oasMedia{Schema: ep.Body.Schema, Example: ep.Body.Example}
			op.RequestBody = &oasBody{Content: map[string]oasMedia{firstNonEmpty(ep.Body.ContentType, "application/json"): media}}
		}

		for _, r := range ep.Responses {
			resp := oasResponse{Description: firstNonEmpty(r.Description, statusText(r.Status))}
			if len(r.Example) > 0 {
				resp.Content = map[string]oasMedia{firstNonEmpty(r.ContentType, "application/json"): {Example: r.Example}}
			}
			op.Responses[r.Status] = resp
		}
		if len(op.Responses) == 0 {
			op.Responses["200"] = oasResponse{Description: "OK"}
		}
		ops[method] = op
	}

	for _, t := range tags.order {
		doc.Tags = append(doc.Tags, oasTag{Name: t})
	}
	if len(schemes) > 0 {
		doc.Components = &oasComponents{SecuritySchemes: schemes}
	}
	b, err := marshalPlain(doc)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

func securityScheme(a model.Auth) (string, map[string]string) {
	switch a.Type {
	case model.AuthAPIKey:
		in := firstNonEmpty(a.In, model.InHeader)
		return "apiKeyAuth", map[string]string{"type": "apiKey", "in": in, "name": a.Name}
	case model.AuthBasic:
		return "basicAuth", map[string]string{"type": "http", "scheme": "basic"}
	default:
		return "bearerAuth", map[string]string{"type": "http", "scheme": "bearer"}
	}
}

func statusText(status string) string {
	if code, err := strconv.Atoi(status); err == nil {
		if t := http.StatusText(code); t != "" {
			return t
		}
	}
	return "Response"
}
