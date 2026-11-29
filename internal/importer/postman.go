package importer

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"swagger-hub/internal/model"
)

// Postman Collection v2.0 / v2.1 shapes. Fields that vary between versions or tools are
// kept as json.RawMessage and read leniently.

type pmCollection struct {
	Info struct {
		Name        string          `json:"name"`
		Description json.RawMessage `json:"description"`
		Version     json.RawMessage `json:"version"`
	} `json:"info"`
	Item     []pmItem     `json:"item"`
	Auth     *pmAuth      `json:"auth"`
	Variable []pmVariable `json:"variable"`
}

type pmItem struct {
	Name        string          `json:"name"`
	Description json.RawMessage `json:"description"`
	Item        []pmItem        `json:"item"`
	Request     json.RawMessage `json:"request"`
	Response    []pmResponse    `json:"response"`
	Auth        *pmAuth         `json:"auth"`
}

type pmRequest struct {
	Method      string          `json:"method"`
	Header      json.RawMessage `json:"header"`
	Body        *pmBody         `json:"body"`
	URL         json.RawMessage `json:"url"`
	Auth        *pmAuth         `json:"auth"`
	Description json.RawMessage `json:"description"`
}

type pmURL struct {
	Raw      string          `json:"raw"`
	Protocol string          `json:"protocol"`
	Host     json.RawMessage `json:"host"`
	Port     string          `json:"port"`
	Path     json.RawMessage `json:"path"`
	Query    []pmKV          `json:"query"`
	Variable []pmKV          `json:"variable"`
}

type pmKV struct {
	Key         string          `json:"key"`
	Value       any             `json:"value"`
	Disabled    bool            `json:"disabled"`
	Description json.RawMessage `json:"description"`
	Type        string          `json:"type"`
}

type pmBody struct {
	Mode       string `json:"mode"`
	Raw        string `json:"raw"`
	URLEncoded []pmKV `json:"urlencoded"`
	FormData   []pmKV `json:"formdata"`
	GraphQL    *struct {
		Query     string `json:"query"`
		Variables string `json:"variables"`
	} `json:"graphql"`
	Options struct {
		Raw struct {
			Language string `json:"language"`
		} `json:"raw"`
	} `json:"options"`
	Disabled bool `json:"disabled"`
}

type pmAuth struct {
	Type   string          `json:"type"`
	Bearer json.RawMessage `json:"bearer"`
	APIKey json.RawMessage `json:"apikey"`
	Basic  json.RawMessage `json:"basic"`
}

type pmResponse struct {
	Name            string          `json:"name"`
	Code            int             `json:"code"`
	Status          string          `json:"status"`
	Header          json.RawMessage `json:"header"`
	Body            string          `json:"body"`
	PreviewLanguage string          `json:"_postman_previewlanguage"`
}

type pmVariable struct {
	Key      string `json:"key"`
	ID       string `json:"id"` // v2.0 used "id"
	Value    any    `json:"value"`
	Type     string `json:"type"`
	Disabled bool   `json:"disabled"`
}

const rootTag = "General"

var (
	wholeVarRe   = regexp.MustCompile(`^\{\{([^{}]+)\}\}$`)
	bareVarInRaw = regexp.MustCompile(`([:\[,]\s*)\{\{([^{}]+)\}\}`)
	baseURLKeys  = []string{"base_url", "baseUrl", "baseURL", "BASE_URL"}
	secretHints  = []string{"token", "secret", "password", "passwd", "apikey", "api_key", "private", "credential"}
)

type pmParser struct {
	res          *Result
	vars         map[string]string
	tags         tagList
	order        int
	firstHost    string // scheme://host[:port] of the first request with a literal host
	firstHostVar string // name of the first {{var}} used as a host
	hosts        map[string]bool
	seeded       []model.Variable
}

func parsePostman(raw []byte) (*Result, error) {
	var col pmCollection
	if err := json.Unmarshal(raw, &col); err != nil {
		return nil, fmt.Errorf("%w: malformed Postman collection: %s", ErrUnknownFormat, err.Error())
	}

	p := &pmParser{
		res:   &Result{Format: FormatPostman},
		vars:  map[string]string{},
		hosts: map[string]bool{},
	}
	p.res.Title = strings.TrimSpace(col.Info.Name)
	p.res.Description = textOf(col.Info.Description)
	p.res.Version = postmanVersion(col.Info.Version)

	var colVars []model.Variable
	seen := map[string]bool{}
	for _, v := range col.Variable {
		key := v.Key
		if key == "" {
			key = v.ID
		}
		if key == "" || v.Disabled || seen[key] {
			continue
		}
		seen[key] = true
		val := stringify(v.Value)
		p.vars[key] = val
		colVars = append(colVars, model.Variable{Key: key, Value: val, Secret: v.Type == "secret" || looksSecret(key)})
	}

	p.walk(col.Item, nil, col.Auth)

	p.res.Tags = p.tags.order
	p.res.EnvSeed = EnvSeed{BaseURL: p.baseURL(), Vars: append(colVars, p.seeded...)}
	if len(p.hosts) > 1 {
		p.res.warn("Requests use more than one host; only the first was used as the Base URL.")
	}
	seenOps := map[string]bool{}
	for _, ep := range p.res.Endpoints {
		key := ep.Method + " " + ep.Path
		if seenOps[key] {
			p.res.warn("Some requests share a method and path; the exported OpenAPI spec keeps only the first of each.")
			break
		}
		seenOps[key] = true
	}

	var servers []SpecServer
	if p.res.EnvSeed.BaseURL != "" {
		servers = append(servers, SpecServer{URL: p.res.EnvSeed.BaseURL, Description: "Development"})
	}
	spec, err := BuildSpec(SpecMeta{Title: p.res.Title, Version: p.res.Version, Description: p.res.Description}, p.res.Endpoints, servers)
	if err != nil {
		return nil, err
	}
	p.res.Spec = spec
	return p.res, nil
}

func (p *pmParser) walk(items []pmItem, folder []string, inherited *pmAuth) {
	for _, it := range items {
		auth := inherited
		if it.Auth != nil && it.Auth.Type != "inherit" {
			auth = it.Auth
		}
		if it.Item != nil {
			sub := append(append([]string{}, folder...), strings.TrimSpace(it.Name))
			p.walk(it.Item, sub, auth)
			continue
		}
		if len(bytes.TrimSpace(it.Request)) == 0 {
			continue
		}
		p.request(it, folder, auth)
	}
}

func (p *pmParser) request(it pmItem, folder []string, auth *pmAuth) {
	var req pmRequest
	var urlStr string
	if json.Unmarshal(it.Request, &urlStr) == nil {
		req.URL, _ = json.Marshal(urlStr) // request given as a bare URL string
	} else if err := json.Unmarshal(it.Request, &req); err != nil {
		p.res.warn(fmt.Sprintf("Skipped %q: unreadable request (%s).", it.Name, err.Error()))
		return
	}
	if req.Auth != nil && req.Auth.Type != "inherit" {
		auth = req.Auth
	}

	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = "GET"
	}

	tag := strings.Join(folder, " / ")
	if tag == "" {
		tag = rootTag
	}
	p.tags.add(tag)

	path, params := p.parseURL(req.URL)
	headers := kvParams(req.Header, model.InHeader)

	ep := model.Endpoint{
		FolderTag:   tag,
		Method:      method,
		Path:        path,
		Summary:     strings.TrimSpace(it.Name),
		Description: firstNonEmpty(textOf(req.Description), textOf(it.Description)),
		SortOrder:   p.order,
		Headers:     headers,
		Params:      params,
	}
	if ep.Summary == "" {
		ep.Summary = method + " " + path
	}
	p.order++

	p.applyAuth(&ep, auth)
	ep.Body = p.body(req.Body, ep.Headers)
	ep.Responses = postmanResponses(it.Response)
	p.res.Endpoints = append(p.res.Endpoints, ep)
}

// parseURL returns the normalized path and the path + query params.
func (p *pmParser) parseURL(raw json.RawMessage) (string, []model.Param) {
	var u pmURL
	var s string
	if json.Unmarshal(raw, &s) == nil {
		u.Raw = s
	} else {
		_ = json.Unmarshal(raw, &u)
	}

	host, segments := "", []string(nil)
	if len(u.Path) > 0 && string(u.Path) != "null" {
		segments = pathSegments(u.Path)
		host = hostString(u.Host)
		if host != "" && u.Port != "" {
			host += ":" + u.Port
		}
	} else {
		host, segments = splitRawURL(u.Raw)
	}

	// Remember the host for the Base URL seed.
	if m := wholeVarRe.FindStringSubmatch(host); m != nil {
		if p.firstHostVar == "" {
			p.firstHostVar = m[1]
		}
		p.hosts[host] = true
	} else if host != "" {
		proto := u.Protocol
		if proto == "" {
			if i := strings.Index(u.Raw, "://"); i > 0 {
				proto = u.Raw[:i]
			} else {
				proto = "https"
			}
		}
		full := proto + "://" + host
		if p.firstHost == "" {
			p.firstHost = full
		}
		p.hosts[full] = true
	}

	varDefaults := map[string]pmKV{}
	for _, v := range u.Variable {
		varDefaults[v.Key] = v
	}

	var params []model.Param
	out := make([]string, 0, len(segments))
	for _, seg := range segments {
		name, fromVar := "", false
		switch {
		case strings.HasPrefix(seg, ":") && len(seg) > 1:
			name = seg[1:]
		case wholeVarRe.MatchString(seg):
			name = wholeVarRe.FindStringSubmatch(seg)[1]
			fromVar = true
		}
		if name == "" {
			out = append(out, seg)
			continue
		}
		out = append(out, "{"+name+"}")
		param := model.Param{Name: name, In: model.InPath, Type: "string", Required: true}
		if v, ok := varDefaults[name]; ok {
			param.Default = stringify(v.Value)
			param.Description = textOf(v.Description)
		}
		if param.Default == "" && fromVar {
			param.Default = "{{" + name + "}}"
		}
		params = append(params, param)
	}

	path := "/" + strings.Join(out, "/")

	query := u.Query
	if query == nil {
		query = rawQuery(u.Raw)
	}
	for _, q := range query {
		if q.Key == "" {
			continue
		}
		params = append(params, model.Param{
			Name: q.Key, In: model.InQuery, Type: "string", Required: !q.Disabled,
			Default: stringify(q.Value), Description: textOf(q.Description),
		})
	}
	return path, params
}

// splitRawURL separates the host (literal or {{var}}) from the path segments of a raw URL.
func splitRawURL(raw string) (string, []string) {
	r := strings.TrimSpace(raw)
	if i := strings.IndexAny(r, "?#"); i >= 0 {
		r = r[:i]
	}
	host := ""
	switch {
	case strings.Contains(r, "://"):
		r = r[strings.Index(r, "://")+3:]
		host, r = cutFirst(r)
	case strings.HasPrefix(r, "{{"):
		if end := strings.Index(r, "}}"); end > 0 {
			host, r = r[:end+2], r[end+2:]
		}
	default:
		first, rest := cutFirst(r)
		if first == "localhost" || strings.ContainsAny(first, ".:") {
			host, r = first, rest
		}
	}
	return host, splitSegments(r)
}

func cutFirst(s string) (string, string) {
	if i := strings.Index(s, "/"); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

func splitSegments(s string) []string {
	var out []string
	for _, seg := range strings.Split(s, "/") {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

// pathSegments reads url.path, which may be a string or an array of strings / {value} objects.
func pathSegments(raw json.RawMessage) []string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return splitSegments(s)
	}
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) != nil {
		return nil
	}
	var out []string
	for _, el := range arr {
		var seg string
		if json.Unmarshal(el, &seg) != nil {
			var obj struct {
				Value string `json:"value"`
			}
			_ = json.Unmarshal(el, &obj)
			seg = obj.Value
		}
		out = append(out, splitSegments(seg)...)
	}
	return out
}

func hostString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []string
	if json.Unmarshal(raw, &parts) == nil {
		return strings.Join(parts, ".")
	}
	return ""
}

func rawQuery(raw string) []pmKV {
	i := strings.Index(raw, "?")
	if i < 0 {
		return nil
	}
	q := raw[i+1:]
	if j := strings.Index(q, "#"); j >= 0 {
		q = q[:j]
	}
	var out []pmKV
	for _, pair := range strings.Split(q, "&") {
		if pair == "" {
			continue
		}
		k, v, _ := strings.Cut(pair, "=")
		if dk, err := url.QueryUnescape(k); err == nil {
			k = dk
		}
		if dv, err := url.QueryUnescape(v); err == nil {
			v = dv
		}
		out = append(out, pmKV{Key: k, Value: v})
	}
	return out
}

// kvParams converts a Postman header list (array form) into params. The rare string form is ignored.
func kvParams(raw json.RawMessage, in string) []model.Param {
	var kvs []pmKV
	if len(raw) == 0 || json.Unmarshal(raw, &kvs) != nil {
		return []model.Param{}
	}
	out := make([]model.Param, 0, len(kvs))
	for _, kv := range kvs {
		if strings.TrimSpace(kv.Key) == "" {
			continue
		}
		out = append(out, model.Param{
			Name: kv.Key, In: in, Type: "string", Required: !kv.Disabled,
			Default: stringify(kv.Value), Description: textOf(kv.Description),
		})
	}
	return out
}

// authAttrs reads auth attributes in v2.1 array form ([{key,value}]) or v2.0 object form.
func authAttrs(raw json.RawMessage) map[string]string {
	out := map[string]string{}
	var arr []struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
	}
	if json.Unmarshal(raw, &arr) == nil {
		for _, a := range arr {
			out[a.Key] = stringify(a.Value)
		}
		return out
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil {
		for k, v := range obj {
			out[k] = stringify(v)
		}
	}
	return out
}

func (p *pmParser) applyAuth(ep *model.Endpoint, a *pmAuth) {
	if a == nil {
		return
	}
	switch a.Type {
	case "", "noauth":
		return
	case "bearer":
		attrs := authAttrs(a.Bearer)
		ep.Auth = &model.Auth{Type: model.AuthBearer, Name: "bearerAuth"}
		setParam(&ep.Headers, model.Param{
			Name: "Authorization", In: model.InHeader, Type: "string", Required: true,
			Default: "Bearer " + p.varOrSeed(attrs["token"], "token"),
		})
	case "apikey":
		attrs := authAttrs(a.APIKey)
		key := firstNonEmpty(attrs["key"], "X-API-Key")
		in := model.InHeader
		if attrs["in"] == "query" {
			in = model.InQuery
		}
		ep.Auth = &model.Auth{Type: model.AuthAPIKey, Name: key, In: in}
		param := model.Param{Name: key, In: in, Type: "string", Required: true, Default: p.varOrSeed(attrs["value"], "api_key")}
		if in == model.InQuery {
			setParam(&ep.Params, param)
		} else {
			setParam(&ep.Headers, param)
		}
	case "basic":
		attrs := authAttrs(a.Basic)
		ep.Auth = &model.Auth{Type: model.AuthBasic, Name: "basicAuth"}
		value := "{{basic_auth}}"
		user, pass := attrs["username"], attrs["password"]
		if user != "" && !strings.Contains(user+pass, "{{") {
			value = p.varOrSeed(base64.StdEncoding.EncodeToString([]byte(user+":"+pass)), "basic_auth")
		}
		setParam(&ep.Headers, model.Param{Name: "Authorization", In: model.InHeader, Type: "string", Required: true, Default: "Basic " + value})
	default:
		p.res.warn(fmt.Sprintf("Auth type %q is not converted; add the credentials as default headers in Env Setting.", a.Type))
	}
}

// varOrSeed keeps {{var}} references as they are. A literal credential is moved into a secret
// environment variable so it is masked, and a {{name}} reference is returned instead.
func (p *pmParser) varOrSeed(value, name string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "{{" + name + "}}"
	}
	if wholeVarRe.MatchString(value) {
		return value
	}
	p.res.warn("Literal credentials were moved into secret environment variables.")
	key := name
	for i := 2; ; i++ {
		existing, taken := p.lookupVar(key)
		if !taken {
			p.seeded = append(p.seeded, model.Variable{Key: key, Value: value, Secret: true})
			return "{{" + key + "}}"
		}
		if existing == value {
			return "{{" + key + "}}"
		}
		key = fmt.Sprintf("%s_%d", name, i)
	}
}

// lookupVar finds a variable among collection variables and already-seeded secrets.
func (p *pmParser) lookupVar(key string) (string, bool) {
	if v, ok := p.vars[key]; ok {
		return v, true
	}
	for _, v := range p.seeded {
		if v.Key == key {
			return v.Value, true
		}
	}
	return "", false
}

// setParam adds a param unless one with the same name already exists (case-insensitive).
func setParam(list *[]model.Param, param model.Param) {
	for _, existing := range *list {
		if strings.EqualFold(existing.Name, param.Name) && existing.In == param.In {
			return
		}
	}
	*list = append(*list, param)
}

func (p *pmParser) body(b *pmBody, headers []model.Param) *model.Body {
	if b == nil || b.Disabled {
		return nil
	}
	headerCT := ""
	for _, h := range headers {
		if strings.EqualFold(h.Name, "Content-Type") {
			headerCT = mediaType(h.Default)
		}
	}

	switch b.Mode {
	case "raw":
		if strings.TrimSpace(b.Raw) == "" {
			return nil
		}
		ex, isJSON := rawOrString([]byte(b.Raw))
		if !isJSON {
			// Unquoted {{vars}} make otherwise-valid JSON invalid; quote them and retry.
			if quoted, ok := rawOrString([]byte(bareVarInRaw.ReplaceAllString(b.Raw, `$1"{{$2}}"`))); ok {
				ex, isJSON = quoted, true
			}
		}
		ct := firstNonEmpty(headerCT, languageType(b.Options.Raw.Language))
		if ct == "" {
			ct = "text/plain"
			if isJSON {
				ct = "application/json"
			}
		}
		body := &model.Body{ContentType: ct, Example: ex}
		if isJSON {
			if v, err := decodeJSON(ex); err == nil {
				switch v.(type) {
				case map[string]any, []any:
					body.Schema = InferSchema(v)
				}
			}
		}
		return body
	case "urlencoded":
		return formBody(b.URLEncoded, firstNonEmpty(headerCT, "application/x-www-form-urlencoded"))
	case "formdata":
		return formBody(b.FormData, firstNonEmpty(headerCT, "multipart/form-data"))
	case "graphql":
		if b.GraphQL == nil {
			return nil
		}
		vars := json.RawMessage(`{}`)
		if v, ok := rawOrString([]byte(b.GraphQL.Variables)); ok {
			vars = v
		}
		q, _ := marshalPlain(b.GraphQL.Query)
		ex := json.RawMessage(`{"query":` + string(q) + `,"variables":` + string(vars) + `}`)
		v, _ := decodeJSON(ex)
		return &model.Body{ContentType: "application/json", Example: ex, Schema: InferSchema(v)}
	case "file":
		return &model.Body{ContentType: firstNonEmpty(headerCT, "application/octet-stream")}
	}
	return nil
}

// formBody renders form fields as a JSON object in field order.
func formBody(fields []pmKV, ct string) *model.Body {
	var buf bytes.Buffer
	buf.WriteByte('{')
	props := map[string]any{}
	n := 0
	for _, f := range fields {
		if f.Key == "" || f.Disabled {
			continue
		}
		val := stringify(f.Value)
		if f.Type == "file" {
			val = "<file>"
		}
		if n > 0 {
			buf.WriteByte(',')
		}
		k, _ := marshalPlain(f.Key)
		v, _ := marshalPlain(val)
		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(v)
		props[f.Key] = map[string]any{"type": "string"}
		n++
	}
	buf.WriteByte('}')
	if n == 0 {
		return &model.Body{ContentType: ct}
	}
	return &model.Body{
		ContentType: ct,
		Example:     json.RawMessage(buf.Bytes()),
		Schema:      map[string]any{"type": "object", "properties": props},
	}
}

func postmanResponses(rs []pmResponse) []model.Response {
	byStatus := map[string]bool{}
	var out []model.Response
	for _, r := range rs {
		status := "default"
		if r.Code > 0 {
			status = strconv.Itoa(r.Code)
		}
		if byStatus[status] {
			continue
		}
		byStatus[status] = true

		ct := ""
		for _, h := range kvParams(r.Header, model.InHeader) {
			if strings.EqualFold(h.Name, "Content-Type") {
				ct = mediaType(h.Default)
			}
		}
		ex, isJSON := rawOrString([]byte(r.Body))
		if ct == "" && ex != nil {
			ct = "text/plain"
			if isJSON || r.PreviewLanguage == "json" {
				ct = "application/json"
			}
		}
		out = append(out, model.Response{
			Status:      status,
			Description: firstNonEmpty(strings.TrimSpace(r.Name), r.Status),
			ContentType: ct,
			Example:     ex,
		})
	}
	if len(out) == 0 {
		return []model.Response{{Status: "200", Description: "OK"}}
	}
	sortResponses(out)
	return out
}

// sortResponses orders numeric statuses ascending, then anything else (e.g. "default").
func sortResponses(rs []model.Response) {
	sort.SliceStable(rs, func(i, j int) bool {
		a, errA := strconv.Atoi(rs[i].Status)
		b, errB := strconv.Atoi(rs[j].Status)
		switch {
		case errA == nil && errB == nil:
			return a < b
		case errA == nil:
			return true
		case errB == nil:
			return false
		}
		return rs[i].Status < rs[j].Status
	})
}

func (p *pmParser) baseURL() string {
	for _, k := range baseURLKeys {
		if v := p.vars[k]; v != "" {
			return strings.TrimRight(v, "/")
		}
	}
	if p.firstHostVar != "" {
		if v := p.vars[p.firstHostVar]; v != "" {
			return strings.TrimRight(v, "/")
		}
		p.res.warn(fmt.Sprintf("Requests use {{%s}} as the host but the collection does not define it; set the Base URL in Env Setting.", p.firstHostVar))
	}
	return p.firstHost
}

func postmanVersion(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var v struct {
		Major, Minor, Patch int
	}
	if json.Unmarshal(raw, &v) == nil {
		return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	}
	return ""
}

func languageType(lang string) string {
	switch strings.ToLower(lang) {
	case "json":
		return "application/json"
	case "xml":
		return "application/xml"
	case "html":
		return "text/html"
	case "text":
		return "text/plain"
	case "javascript":
		return "application/javascript"
	}
	return ""
}

// mediaType strips parameters such as "; charset=utf-8".
func mediaType(ct string) string {
	ct, _, _ = strings.Cut(ct, ";")
	return strings.ToLower(strings.TrimSpace(ct))
}

func looksSecret(key string) bool {
	k := strings.ToLower(key)
	for _, hint := range secretHints {
		if strings.Contains(k, hint) {
			return true
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
