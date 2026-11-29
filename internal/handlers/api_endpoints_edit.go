package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/httpx"
	"swagger-hub/internal/importer"
	"swagger-hub/internal/jsonx"
	"swagger-hub/internal/model"
)

const (
	maxPathLen         = 2000
	maxTagLen          = 100
	maxSummaryLen      = 300
	maxEndpointDescLen = 20000
	maxParamText       = 2000
	maxEndpointParams  = 100
	maxResponses       = 50
	maxExampleLen      = 512 << 10
	defaultTag         = "General"
)

var (
	editableMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true, "OPTIONS": true}
	statusRe        = regexp.MustCompile(`^([1-5][0-9]{2}|[1-5]XX|default)$`)
	// pathParamRe finds {name} placeholders; {{variables}} are skipped by the caller.
	pathParamRe = regexp.MustCompile(`\{([^{}/]+)\}`)
	paramTypes  = map[string]bool{"": true, "string": true, "integer": true, "number": true, "boolean": true, "array": true, "object": true}
	paramNameRe = regexp.MustCompile(`^[^\s{}]+$`)
)

// endpointInput is what the endpoint editor sends. Examples arrive as text; JSON examples must be
// valid JSON. Auth is not editable and is kept from the stored endpoint.
type endpointInput struct {
	FolderTag   string          `json:"folder_tag"`
	Method      string          `json:"method"`
	Path        string          `json:"path"`
	Summary     string          `json:"summary"`
	Description string          `json:"description"`
	Headers     []model.Param   `json:"headers"`
	Params      []model.Param   `json:"params"`
	Body        *bodyInput      `json:"body"`
	Responses   []responseInput `json:"responses"`
}

type bodyInput struct {
	ContentType string `json:"content_type"`
	Example     string `json:"example"`
}

type responseInput struct {
	Status      string `json:"status"`
	Description string `json:"description"`
	ContentType string `json:"content_type"`
	Example     string `json:"example"`
}

func endpointID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("epId"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Not found.", nil)
		return 0, false
	}
	return id, true
}

// POST /projects/:id/endpoints adds an endpoint by hand.
func (a *API) createEndpoint(c *gin.Context) {
	pid, ok := projectID(c)
	if !ok {
		return
	}
	var in endpointInput
	if !httpx.BindJSON(c, &in) {
		return
	}
	ctx := c.Request.Context()
	if _, err := a.store.GetProject(ctx, pid); err != nil {
		httpx.FromErr(c, err)
		return
	}
	ep, ok := a.buildEndpoint(c, pid, 0, in, nil)
	if !ok {
		return
	}
	created, err := a.store.CreateEndpoint(ctx, ep)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	_ = a.store.RecountEndpoints(ctx, pid)
	a.record(c, pid, actEndpointCreated, created.Method+" "+created.Path, map[string]any{"endpoint_id": created.ID})
	c.JSON(http.StatusCreated, created)
}

// PUT /projects/:id/endpoints/:epId replaces an endpoint's editable fields.
func (a *API) updateEndpoint(c *gin.Context) {
	pid, ok := projectID(c)
	if !ok {
		return
	}
	eid, ok := endpointID(c)
	if !ok {
		return
	}
	var in endpointInput
	if !httpx.BindJSON(c, &in) {
		return
	}
	ctx := c.Request.Context()
	current, err := a.store.GetEndpoint(ctx, pid, eid)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	ep, ok := a.buildEndpoint(c, pid, eid, in, current)
	if !ok {
		return
	}
	ep.ID = eid
	ep.Auth = current.Auth
	updated, err := a.store.UpdateEndpoint(ctx, ep)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	_ = a.store.TouchProject(ctx, pid)
	details := map[string]any{"endpoint_id": eid}
	if was := current.Method + " " + current.Path; was != updated.Method+" "+updated.Path {
		details["was"] = was
	}
	a.record(c, pid, actEndpointUpdated, updated.Method+" "+updated.Path, details)
	c.JSON(http.StatusOK, updated)
}

// DELETE /projects/:id/endpoints/:epId
func (a *API) deleteEndpoint(c *gin.Context) {
	pid, ok := projectID(c)
	if !ok {
		return
	}
	eid, ok := endpointID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	current, err := a.store.GetEndpoint(ctx, pid, eid)
	if err == nil {
		err = a.store.DeleteEndpoint(ctx, pid, eid)
	}
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	_ = a.store.RecountEndpoints(ctx, pid)
	a.record(c, pid, actEndpointDeleted, current.Method+" "+current.Path, nil)
	c.Status(http.StatusNoContent)
}

// buildEndpoint validates the input and turns it into an endpoint. On failure it writes a 400 with
// field errors and returns false. current is the stored endpoint when updating.
func (a *API) buildEndpoint(c *gin.Context, projectID, selfID int64, in endpointInput, current *model.Endpoint) (model.Endpoint, bool) {
	f := httpx.FieldErrors{}
	ep := model.Endpoint{ProjectID: projectID}

	ep.Method = strings.ToUpper(strings.TrimSpace(in.Method))
	if !editableMethods[ep.Method] {
		f.Add("method", "Choose GET, POST, PUT, PATCH, DELETE, HEAD or OPTIONS.")
	}
	ep.Path = strings.TrimSpace(in.Path)
	switch {
	case ep.Path == "":
		f.Add("path", "Path is required.")
	case !strings.HasPrefix(ep.Path, "/"):
		f.Add("path", "Path must start with /.")
	case strings.ContainsAny(ep.Path, " \t\r\n"):
		f.Add("path", "Path cannot contain spaces.")
	case strings.Contains(ep.Path, "?"):
		f.Add("path", "Put query parameters under Parameters, not in the path.")
	case len(ep.Path) > maxPathLen:
		f.Add("path", "Path is too long.")
	}
	ep.FolderTag = strings.TrimSpace(in.FolderTag)
	if ep.FolderTag == "" {
		ep.FolderTag = defaultTag
	}
	if utf8.RuneCountInString(ep.FolderTag) > maxTagLen {
		f.Add("folder_tag", "Tag must be at most 100 characters.")
	}
	ep.Summary = strings.TrimSpace(in.Summary)
	if utf8.RuneCountInString(ep.Summary) > maxSummaryLen {
		f.Add("summary", "Summary must be at most 300 characters.")
	}
	ep.Description = strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(ep.Description) > maxEndpointDescLen {
		f.Add("description", "Description is too long.")
	}

	ep.Headers = checkParams(f, "headers", in.Headers, true)
	ep.Params = syncPathParams(ep.Path, checkParams(f, "params", in.Params, false))

	var currentBody *model.Body
	if current != nil {
		currentBody = current.Body
	}
	ep.Body = checkBody(f, in.Body, currentBody)
	ep.Responses = checkResponses(f, in.Responses)

	if len(f) == 0 {
		// Two endpoints with the same method and path would be ambiguous in Try It Out and exports.
		eps, err := a.store.ListEndpoints(c.Request.Context(), projectID)
		if err != nil {
			httpx.FromErr(c, err)
			return ep, false
		}
		for _, other := range eps {
			if other.ID != selfID && other.Method == ep.Method && other.Path == ep.Path {
				f.Add("path", fmt.Sprintf("Another endpoint already uses %s %s.", ep.Method, ep.Path))
				break
			}
		}
	}
	if len(f) > 0 {
		httpx.Validation(c, f)
		return ep, false
	}
	return ep, true
}

// checkParams validates headers (isHeader) or path/query parameters.
func checkParams(f httpx.FieldErrors, field string, in []model.Param, isHeader bool) []model.Param {
	if len(in) > maxEndpointParams {
		f.Add(field, fmt.Sprintf("At most %d entries.", maxEndpointParams))
		return []model.Param{}
	}
	out := make([]model.Param, 0, len(in))
	seen := map[string]bool{}
	for i, p := range in {
		key := fmt.Sprintf("%s.%d", field, i)
		p.Name = strings.TrimSpace(p.Name)
		p.Type = strings.TrimSpace(p.Type)
		if isHeader {
			p.In = model.InHeader
		} else if p.In != model.InPath && p.In != model.InQuery {
			f.Add(key+".in", "Choose path or query.")
		}
		switch {
		case p.Name == "":
			f.Add(key+".name", "Name is required.")
		case len(p.Name) > maxKeyLen:
			f.Add(key+".name", "Name is too long.")
		case isHeader && !headerKeyRe.MatchString(p.Name):
			f.Add(key+".name", "Not a valid header name.")
		case !isHeader && !paramNameRe.MatchString(p.Name):
			f.Add(key+".name", "Name cannot contain spaces or braces.")
		case seen[strings.ToLower(p.In+":"+p.Name)]:
			f.Add(key+".name", "Duplicate name.")
		}
		seen[strings.ToLower(p.In+":"+p.Name)] = true
		if !paramTypes[p.Type] {
			f.Add(key+".type", "Choose string, integer, number, boolean, array or object.")
		}
		if len(p.Default) > maxParamText || strings.ContainsAny(p.Default, "\r\n") {
			f.Add(key+".default", "Default must be a single line of at most 2,000 characters.")
		}
		if len(p.Description) > maxParamText {
			f.Add(key+".description", "Description is too long.")
		}
		if p.In == model.InPath {
			p.Required = true // path parameters are always required
		}
		out = append(out, p)
	}
	return out
}

// syncPathParams makes the path parameters match the {placeholders} in the path: missing ones are
// added (required strings) and ones the path no longer has are dropped. {{variables}} are ignored.
func syncPathParams(path string, params []model.Param) []model.Param {
	inPath := []string{}
	seen := map[string]bool{}
	for _, m := range pathParamRe.FindAllStringSubmatchIndex(path, -1) {
		start, end := m[0], m[1]
		if (start > 0 && path[start-1] == '{') || (end < len(path) && path[end] == '}') {
			continue // part of {{variable}}
		}
		name := path[m[2]:m[3]]
		if !seen[name] {
			seen[name] = true
			inPath = append(inPath, name)
		}
	}
	have := map[string]bool{}
	out := make([]model.Param, 0, len(params)+len(inPath))
	for _, p := range params {
		if p.In == model.InPath && !seen[p.Name] {
			continue
		}
		if p.In == model.InPath {
			have[p.Name] = true
		}
		out = append(out, p)
	}
	for _, name := range inPath {
		if !have[name] {
			out = append(out, model.Param{Name: name, In: model.InPath, Type: "string", Required: true})
		}
	}
	return out
}

// checkBody validates the request body. An unchanged example and content type keep the stored
// schema, so editing other fields doesn't lose an imported one. Otherwise the schema is inferred.
func checkBody(f httpx.FieldErrors, in *bodyInput, current *model.Body) *model.Body {
	if in == nil {
		return nil
	}
	ct := strings.TrimSpace(in.ContentType)
	text := strings.TrimSpace(in.Example)
	if ct == "" && text == "" {
		return nil
	}
	if ct == "" {
		ct = "application/json"
	}
	if len(ct) > maxKeyLen || strings.ContainsAny(ct, "\r\n") {
		f.Add("body.content_type", "Not a valid content type.")
	}
	example, decoded, ok := exampleRaw(f, "body.example", ct, text)
	if !ok {
		return nil
	}
	body := &model.Body{ContentType: ct, Example: example}
	switch {
	case current != nil && current.ContentType == ct && sameJSON(current.Example, example):
		body.Schema = current.Schema
	case decoded != nil:
		body.Schema = importer.InferSchema(decoded)
	}
	return body
}

func checkResponses(f httpx.FieldErrors, in []responseInput) []model.Response {
	if len(in) > maxResponses {
		f.Add("responses", fmt.Sprintf("At most %d responses.", maxResponses))
		return []model.Response{}
	}
	out := make([]model.Response, 0, len(in))
	seen := map[string]bool{}
	for i, r := range in {
		key := fmt.Sprintf("responses.%d", i)
		status := strings.TrimSpace(r.Status)
		if strings.EqualFold(status, "default") {
			status = "default"
		} else {
			status = strings.ToUpper(status)
		}
		switch {
		case !statusRe.MatchString(status):
			f.Add(key+".status", "Use a status code such as 200, 4XX or default.")
		case seen[status]:
			f.Add(key+".status", "Duplicate status code.")
		}
		seen[status] = true
		resp := model.Response{Status: status, Description: strings.TrimSpace(r.Description), ContentType: strings.TrimSpace(r.ContentType)}
		if len(resp.Description) > maxParamText {
			f.Add(key+".description", "Description is too long.")
		}
		text := strings.TrimSpace(r.Example)
		if text != "" && resp.ContentType == "" {
			resp.ContentType = "application/json"
		}
		if example, _, ok := exampleRaw(f, key+".example", resp.ContentType, text); ok {
			resp.Example = example
		}
		out = append(out, resp)
	}
	return out
}

// exampleRaw turns example text into stored JSON. JSON content types need valid JSON, stored
// compacted with key order kept. Anything else is stored as a JSON string. decoded is set for
// JSON examples, to infer a schema from.
func exampleRaw(f httpx.FieldErrors, field, contentType, text string) (json.RawMessage, any, bool) {
	if text == "" {
		return nil, nil, true
	}
	if len(text) > maxExampleLen {
		f.Add(field, "The example is larger than 512 KB.")
		return nil, nil, false
	}
	if strings.Contains(strings.ToLower(contentType), "json") {
		dec := json.NewDecoder(strings.NewReader(text))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil || dec.More() {
			f.Add(field, "Not valid JSON. Fix it or use another content type.")
			return nil, nil, false
		}
		var buf bytes.Buffer
		if err := json.Compact(&buf, []byte(text)); err != nil {
			f.Add(field, "Not valid JSON.")
			return nil, nil, false
		}
		if strings.ContainsRune(text, 0) || strings.Contains(text, `\u0000`) {
			f.Add(field, "The example cannot contain NUL characters.")
			return nil, nil, false
		}
		return json.RawMessage(buf.Bytes()), v, true
	}
	if strings.ContainsRune(text, 0) {
		f.Add(field, "The example cannot contain NUL characters.")
		return nil, nil, false
	}
	s, err := jsonx.Marshal(text)
	if err != nil {
		f.Add(field, "Could not store this example.")
		return nil, nil, false
	}
	return json.RawMessage(s), nil, true
}

func sameJSON(a, b json.RawMessage) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	var x, y bytes.Buffer
	if json.Compact(&x, a) != nil || json.Compact(&y, b) != nil {
		return bytes.Equal(a, b)
	}
	return bytes.Equal(x.Bytes(), y.Bytes())
}
