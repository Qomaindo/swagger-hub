package importer

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"swagger-hub/internal/model"
)

var oasMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

type oaParser struct {
	refRes *refResolver
	doc    map[string]any
	format Format
	res    *Result
	tags   tagList
	order  int
}

func parseOpenAPI(raw []byte, format Format) (*Result, error) {
	v, err := decodeJSON(raw)
	if err != nil {
		return nil, syntaxError(raw, err)
	}
	doc, _ := v.(map[string]any)

	p := &oaParser{doc: doc, format: format, res: &Result{Format: format, Spec: compactSpec(raw)}}
	p.refRes = &refResolver{doc: doc, warn: p.res.warn}

	info := getMap(doc, "info")
	p.res.Title = strings.TrimSpace(getString(info, "title"))
	p.res.Version = strings.TrimSpace(getString(info, "version"))
	p.res.Description = strings.TrimSpace(getString(info, "description"))

	var top map[string]json.RawMessage
	_ = json.Unmarshal(raw, &top)
	paths := getMap(doc, "paths")
	for _, path := range orderedKeys(top["paths"]) {
		item, _ := paths[path].(map[string]any)
		item = p.refRes.resolve(item)
		pathParams := getSlice(item, "parameters")
		for _, method := range oasMethods {
			if op, ok := item[method].(map[string]any); ok {
				p.operation(path, method, op, pathParams)
			}
		}
	}

	p.res.Tags = p.orderTags()
	p.res.EnvSeed = EnvSeed{BaseURL: p.baseURL()}
	return p.res, nil
}

func (p *oaParser) operation(path, method string, op map[string]any, pathParams []any) {
	tag := "default"
	if tags := getSlice(op, "tags"); len(tags) > 0 {
		if t, ok := tags[0].(string); ok && strings.TrimSpace(t) != "" {
			tag = strings.TrimSpace(t)
		}
	}
	p.tags.add(tag)

	ep := model.Endpoint{
		FolderTag:   tag,
		Method:      strings.ToUpper(method),
		Path:        path,
		Summary:     firstNonEmpty(getString(op, "summary"), getString(op, "operationId"), strings.ToUpper(method)+" "+path),
		Description: strings.TrimSpace(getString(op, "description")),
		SortOrder:   p.order,
		Headers:     []model.Param{},
		Params:      []model.Param{},
	}
	p.order++

	var bodyParam map[string]any
	var formFields []map[string]any
	for _, param := range p.mergedParams(pathParams, getSlice(op, "parameters")) {
		switch getString(param, "in") {
		case "body":
			bodyParam = param
		case "formData":
			formFields = append(formFields, param)
		case model.InHeader:
			ep.Headers = append(ep.Headers, p.param(param))
		case model.InPath, model.InQuery, model.InCookie:
			ep.Params = append(ep.Params, p.param(param))
		}
	}

	if p.format == FormatSwagger2 {
		ep.Body = p.swagger2Body(op, bodyParam, formFields)
	} else if rb, ok := op["requestBody"].(map[string]any); ok {
		ep.Body = p.oas3Body(p.refRes.resolve(rb))
	}
	ep.Responses = p.responses(op)
	p.applySecurity(&ep, op)
	p.res.Endpoints = append(p.res.Endpoints, ep)
}

// mergedParams combines path-level and operation-level parameters; the operation wins on (in, name).
func (p *oaParser) mergedParams(pathLevel, opLevel []any) []map[string]any {
	var out []map[string]any
	index := map[string]int{}
	for _, list := range [][]any{pathLevel, opLevel} {
		for _, raw := range list {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			m = p.refRes.resolve(m)
			key := getString(m, "in") + "\x00" + getString(m, "name")
			if i, seen := index[key]; seen {
				out[i] = m
				continue
			}
			index[key] = len(out)
			out = append(out, m)
		}
	}
	return out
}

func (p *oaParser) param(m map[string]any) model.Param {
	schema := p.refRes.inlineSchema(m["schema"])
	typ := getString(m, "type") // Swagger 2
	if schema != nil {
		typ = firstNonEmpty(schemaType(schema), typ)
	}
	def := ""
	for _, src := range []map[string]any{m, schema} {
		if src == nil {
			continue
		}
		for _, key := range []string{"example", "default", "x-example"} {
			if v, ok := src[key]; ok && def == "" {
				def = stringify(v)
			}
		}
	}
	in := getString(m, "in")
	return model.Param{
		Name:        getString(m, "name"),
		In:          in,
		Type:        firstNonEmpty(typ, "string"),
		Required:    getBool(m, "required") || in == model.InPath,
		Default:     def,
		Description: strings.TrimSpace(getString(m, "description")),
	}
}

func (p *oaParser) oas3Body(rb map[string]any) *model.Body {
	content := getMap(rb, "content")
	ct := pickMediaType(content)
	if ct == "" {
		return nil
	}
	schema, example := p.mediaExample(getMap(content, ct))
	return &model.Body{ContentType: ct, Example: example, Schema: schema}
}

func (p *oaParser) swagger2Body(op, bodyParam map[string]any, formFields []map[string]any) *model.Body {
	consumes := firstString(getSlice(op, "consumes"), getSlice(p.doc, "consumes"))
	if bodyParam != nil {
		schema := p.refRes.inlineSchema(bodyParam["schema"])
		var ex any
		if v, ok := bodyParam["x-example"]; ok {
			ex = v
		} else {
			ex = ExampleFromSchema(schema)
		}
		return &model.Body{ContentType: firstNonEmpty(consumes, "application/json"), Example: mustRaw(ex), Schema: schema}
	}
	if len(formFields) == 0 {
		return nil
	}
	ct := "application/x-www-form-urlencoded"
	props := map[string]any{}
	example := map[string]any{}
	for _, f := range formFields {
		name, typ := getString(f, "name"), firstNonEmpty(getString(f, "type"), "string")
		if typ == "file" {
			ct = "multipart/form-data"
			example[name] = "<file>"
		} else {
			example[name] = firstNonEmpty(stringify(f["default"]), typ)
		}
		props[name] = map[string]any{"type": typ}
	}
	if strings.Contains(consumes, "form") {
		ct = consumes
	}
	return &model.Body{ContentType: ct, Example: mustRaw(example), Schema: map[string]any{"type": "object", "properties": props}}
}

// mediaExample returns the inlined schema and an example for an OAS 3 media type object.
func (p *oaParser) mediaExample(media map[string]any) (map[string]any, json.RawMessage) {
	if media == nil {
		return nil, nil
	}
	schema := p.refRes.inlineSchema(media["schema"])
	if v, ok := media["example"]; ok {
		return schema, mustRaw(v)
	}
	if examples := getMap(media, "examples"); len(examples) > 0 {
		names := make([]string, 0, len(examples))
		for name := range examples {
			names = append(names, name)
		}
		sort.Strings(names)
		if ex, ok := examples[names[0]].(map[string]any); ok {
			if v, ok := p.refRes.resolve(ex)["value"]; ok {
				return schema, mustRaw(v)
			}
		}
	}
	if schema != nil {
		return schema, mustRaw(ExampleFromSchema(schema))
	}
	return nil, nil
}

func (p *oaParser) responses(op map[string]any) []model.Response {
	var out []model.Response
	produces := firstString(getSlice(op, "produces"), getSlice(p.doc, "produces"))
	for status, raw := range getMap(op, "responses") {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		m = p.refRes.resolve(m)
		r := model.Response{Status: status, Description: strings.TrimSpace(getString(m, "description"))}
		if p.format == FormatSwagger2 {
			ct := firstNonEmpty(produces, "application/json")
			if ex, ok := getMap(m, "examples")[ct]; ok {
				r.ContentType, r.Example = ct, mustRaw(ex)
			} else if schema := p.refRes.inlineSchema(m["schema"]); schema != nil {
				r.ContentType, r.Example = ct, mustRaw(ExampleFromSchema(schema))
			}
		} else if content := getMap(m, "content"); content != nil {
			ct := pickMediaType(content)
			_, ex := p.mediaExample(getMap(content, ct))
			r.ContentType, r.Example = ct, ex
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return []model.Response{{Status: "200", Description: "OK"}}
	}
	sortResponses(out)
	return out
}

// applySecurity uses the operation's security (or the document default) and adds the matching
// header or query parameter so Try It Out can fill it from the environment.
func (p *oaParser) applySecurity(ep *model.Endpoint, op map[string]any) {
	reqs, ok := op["security"].([]any)
	if !ok {
		reqs = getSlice(p.doc, "security")
	}
	if len(reqs) == 0 {
		return
	}
	first, _ := reqs[0].(map[string]any)
	if len(first) == 0 {
		return
	}
	names := make([]string, 0, len(first))
	for name := range first {
		names = append(names, name)
	}
	sort.Strings(names)
	name := names[0]

	defs := getMap(getMap(p.doc, "components"), "securitySchemes")
	if p.format == FormatSwagger2 {
		defs = getMap(p.doc, "securityDefinitions")
	}
	scheme, _ := defs[name].(map[string]any)
	scheme = p.refRes.resolve(scheme)

	typ := strings.ToLower(getString(scheme, "type"))
	httpScheme := strings.ToLower(getString(scheme, "scheme"))
	switch {
	case typ == "apikey":
		in := firstNonEmpty(getString(scheme, "in"), model.InHeader)
		key := firstNonEmpty(getString(scheme, "name"), "X-API-Key")
		ep.Auth = &model.Auth{Type: model.AuthAPIKey, Name: key, In: in}
		param := model.Param{Name: key, In: in, Type: "string", Required: true, Default: "{{api_key}}"}
		if in == model.InHeader {
			setParam(&ep.Headers, param)
		} else {
			setParam(&ep.Params, param)
		}
	case typ == "basic" || (typ == "http" && httpScheme == "basic"):
		ep.Auth = &model.Auth{Type: model.AuthBasic, Name: name}
		setParam(&ep.Headers, model.Param{Name: "Authorization", In: model.InHeader, Type: "string", Required: true, Default: "Basic {{basic_auth}}"})
	case typ == "http" || typ == "oauth2" || typ == "openidconnect":
		ep.Auth = &model.Auth{Type: model.AuthBearer, Name: name}
		setParam(&ep.Headers, model.Param{Name: "Authorization", In: model.InHeader, Type: "string", Required: true, Default: "Bearer {{token}}"})
	case scheme == nil || len(scheme) == 0:
		p.res.warn(fmt.Sprintf("Security scheme %q is not defined.", name))
	default:
		p.res.warn(fmt.Sprintf("Security scheme type %q is not converted.", typ))
	}
}

// orderTags puts tags in the order of the document's top-level "tags" list, then first use.
func (p *oaParser) orderTags() []string {
	rank := map[string]int{}
	for i, t := range getSlice(p.doc, "tags") {
		if m, ok := t.(map[string]any); ok {
			rank[getString(m, "name")] = i
		}
	}
	tags := append([]string{}, p.tags.order...)
	sort.SliceStable(tags, func(i, j int) bool {
		ri, okI := rank[tags[i]]
		rj, okJ := rank[tags[j]]
		switch {
		case okI && okJ:
			return ri < rj
		case okI:
			return true
		}
		return false
	})
	return tags
}

func (p *oaParser) baseURL() string {
	if p.format == FormatSwagger2 {
		host := getString(p.doc, "host")
		basePath := getString(p.doc, "basePath")
		if host == "" {
			if basePath != "" {
				p.res.warn("The document has no host; set the full Base URL in Env Setting.")
			}
			return strings.TrimRight(basePath, "/")
		}
		scheme := firstString(getSlice(p.doc, "schemes"))
		if scheme == "" {
			scheme = "https"
		}
		return strings.TrimRight(scheme+"://"+host+basePath, "/")
	}

	servers := getSlice(p.doc, "servers")
	if len(servers) == 0 {
		return ""
	}
	server, _ := servers[0].(map[string]any)
	u := getString(server, "url")
	for name, raw := range getMap(server, "variables") {
		if v, ok := raw.(map[string]any); ok {
			u = strings.ReplaceAll(u, "{"+name+"}", getString(v, "default"))
		}
	}
	if strings.HasPrefix(u, "/") {
		p.res.warn("The server URL is relative; set the full Base URL in Env Setting.")
	}
	return strings.TrimRight(u, "/")
}

// pickMediaType prefers application/json, then any JSON type, then the alphabetically first type.
func pickMediaType(content map[string]any) string {
	if len(content) == 0 {
		return ""
	}
	if _, ok := content["application/json"]; ok {
		return "application/json"
	}
	keys := make([]string, 0, len(content))
	for k := range content {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.Contains(k, "json") {
			return k
		}
	}
	return keys[0]
}

func firstString(lists ...[]any) string {
	for _, list := range lists {
		for _, v := range list {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}
