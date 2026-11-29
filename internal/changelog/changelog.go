// Package changelog describes what a re-import changed in a project's endpoints and which of
// those changes can break existing clients.
//
// Endpoints are matched by method and path, so a renamed path shows as one removed and one added.
package changelog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"swagger-hub/internal/model"
)

// Change kinds.
const (
	Added   = "added"
	Removed = "removed"
	Changed = "changed"
)

// Detail is one difference inside a changed endpoint.
type Detail struct {
	Text     string `json:"text"`
	Breaking bool   `json:"breaking,omitempty"`
}

// Change is one endpoint that was added, removed or changed.
type Change struct {
	Kind     string   `json:"kind"`
	Method   string   `json:"method"`
	Path     string   `json:"path"`
	Summary  string   `json:"summary,omitempty"`
	Breaking bool     `json:"breaking,omitempty"`
	Details  []Detail `json:"details,omitempty"`
}

// Summary counts the changes.
type Summary struct {
	Added    int `json:"added"`
	Removed  int `json:"removed"`
	Changed  int `json:"changed"`
	Breaking int `json:"breaking"`
}

// Changelog is what one import changed.
type Changelog struct {
	// Initial is set for the import that created the project: everything is new.
	Initial bool     `json:"initial,omitempty"`
	Summary Summary  `json:"summary"`
	Changes []Change `json:"changes"`
}

// Initial describes the first import of a project.
func Initial(endpoints int) Changelog {
	return Changelog{Initial: true, Summary: Summary{Added: endpoints}, Changes: []Change{}}
}

// Diff compares the endpoints a project had with the ones it has after an import.
func Diff(before, after []model.Endpoint) Changelog {
	old := map[string]model.Endpoint{}
	for _, e := range before {
		old[model.EndpointKey(e.Method, e.Path)] = e
	}
	seen := map[string]bool{}
	out := Changelog{Changes: []Change{}}

	for _, e := range after {
		key := model.EndpointKey(e.Method, e.Path)
		seen[key] = true
		prev, ok := old[key]
		if !ok {
			out.Changes = append(out.Changes, Change{Kind: Added, Method: e.Method, Path: e.Path, Summary: e.Summary})
			continue
		}
		if details := compare(prev, e); len(details) > 0 {
			c := Change{Kind: Changed, Method: e.Method, Path: e.Path, Summary: e.Summary, Details: details}
			for _, d := range details {
				c.Breaking = c.Breaking || d.Breaking
			}
			out.Changes = append(out.Changes, c)
		}
	}
	for _, e := range before {
		if !seen[model.EndpointKey(e.Method, e.Path)] {
			out.Changes = append(out.Changes, Change{Kind: Removed, Method: e.Method, Path: e.Path, Summary: e.Summary, Breaking: true})
		}
	}

	order := map[string]int{Removed: 0, Changed: 1, Added: 2}
	sort.SliceStable(out.Changes, func(i, j int) bool {
		a, b := out.Changes[i], out.Changes[j]
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] < order[b.Kind]
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Method < b.Method
	})
	for _, c := range out.Changes {
		switch c.Kind {
		case Added:
			out.Summary.Added++
		case Removed:
			out.Summary.Removed++
		case Changed:
			out.Summary.Changed++
		}
		if c.Breaking {
			out.Summary.Breaking++
		}
	}
	return out
}

// compare lists the differences between two versions of one endpoint.
func compare(a, b model.Endpoint) []Detail {
	var d []Detail
	add := func(breaking bool, format string, args ...any) {
		d = append(d, Detail{Text: fmt.Sprintf(format, args...), Breaking: breaking})
	}

	if strings.TrimSpace(a.Summary) != strings.TrimSpace(b.Summary) {
		add(false, "Summary changed")
	}
	if strings.TrimSpace(a.Description) != strings.TrimSpace(b.Description) {
		add(false, "Description changed")
	}
	if a.FolderTag != b.FolderTag {
		add(false, "Moved from %s to %s", quoteTag(a.FolderTag), quoteTag(b.FolderTag))
	}
	d = append(d, compareParams(append(append([]model.Param{}, a.Params...), a.Headers...),
		append(append([]model.Param{}, b.Params...), b.Headers...))...)
	d = append(d, compareBody(a.Body, b.Body)...)
	d = append(d, compareResponses(a.Responses, b.Responses)...)
	d = append(d, compareAuth(a.Auth, b.Auth)...)
	return d
}

func quoteTag(t string) string {
	if t == "" {
		return "no tag"
	}
	return "“" + t + "”"
}

func paramLabel(p model.Param) string {
	in := p.In
	if in == "" {
		in = model.InHeader
	}
	return fmt.Sprintf("%s parameter `%s`", in, p.Name)
}

func compareParams(a, b []model.Param) []Detail {
	var d []Detail
	key := func(p model.Param) string {
		in := p.In
		if in == "" {
			in = model.InHeader
		}
		name := p.Name
		if in == model.InHeader {
			name = strings.ToLower(name) // header names are case-insensitive
		}
		return in + " " + name
	}
	old := map[string]model.Param{}
	for _, p := range a {
		old[key(p)] = p
	}
	seen := map[string]bool{}
	for _, p := range b {
		k := key(p)
		seen[k] = true
		prev, ok := old[k]
		switch {
		case !ok && p.Required:
			d = append(d, Detail{Text: "New required " + paramLabel(p), Breaking: true})
		case !ok:
			d = append(d, Detail{Text: "New optional " + paramLabel(p)})
		default:
			if !prev.Required && p.Required {
				d = append(d, Detail{Text: upperFirst(paramLabel(p)) + " is now required", Breaking: true})
			} else if prev.Required && !p.Required {
				d = append(d, Detail{Text: upperFirst(paramLabel(p)) + " is now optional"})
			}
			if prev.Type != "" && p.Type != "" && prev.Type != p.Type {
				d = append(d, Detail{Text: fmt.Sprintf("Type of %s changed from %s to %s", paramLabel(p), prev.Type, p.Type), Breaking: true})
			}
		}
	}
	for _, p := range a {
		if !seen[key(p)] {
			d = append(d, Detail{Text: upperFirst(paramLabel(p)) + " removed"})
		}
	}
	return d
}

func compareBody(a, b *model.Body) []Detail {
	switch {
	case a == nil && b == nil:
		return nil
	case a == nil:
		required := requiredFields(b.Schema)
		return []Detail{{Text: "Request body added", Breaking: len(required) > 0}}
	case b == nil:
		return []Detail{{Text: "Request body removed"}}
	}
	var d []Detail
	if a.ContentType != "" && b.ContentType != "" && a.ContentType != b.ContentType {
		d = append(d, Detail{Text: fmt.Sprintf("Request body type changed from %s to %s", a.ContentType, b.ContentType), Breaking: true})
	}
	if a.Schema != nil && b.Schema != nil {
		oldProps, newProps := properties(a.Schema), properties(b.Schema)
		oldReq, newReq := requiredFields(a.Schema), requiredFields(b.Schema)
		for _, name := range sortedKeys(newProps) {
			_, existed := oldProps[name]
			switch {
			case !existed && newReq[name]:
				d = append(d, Detail{Text: fmt.Sprintf("New required body field `%s`", name), Breaking: true})
			case !existed:
				d = append(d, Detail{Text: fmt.Sprintf("New optional body field `%s`", name)})
			default:
				if !oldReq[name] && newReq[name] {
					d = append(d, Detail{Text: fmt.Sprintf("Body field `%s` is now required", name), Breaking: true})
				}
				if ot, nt := schemaType(oldProps[name]), schemaType(newProps[name]); ot != "" && nt != "" && ot != nt {
					d = append(d, Detail{Text: fmt.Sprintf("Type of body field `%s` changed from %s to %s", name, ot, nt), Breaking: true})
				}
			}
		}
		for _, name := range sortedKeys(oldProps) {
			if _, ok := newProps[name]; !ok {
				d = append(d, Detail{Text: fmt.Sprintf("Body field `%s` removed", name)})
			}
		}
		return d
	}
	if !sameJSON(a.Example, b.Example) {
		d = append(d, examplesDiff("Request body", a.Example, b.Example, false)...)
	}
	return d
}

func compareResponses(a, b []model.Response) []Detail {
	var d []Detail
	old := map[string]model.Response{}
	for _, r := range a {
		old[r.Status] = r
	}
	seen := map[string]bool{}
	for _, r := range b {
		seen[r.Status] = true
		prev, ok := old[r.Status]
		if !ok {
			d = append(d, Detail{Text: fmt.Sprintf("New response %s", r.Status)})
			continue
		}
		if prev.ContentType != "" && r.ContentType != "" && prev.ContentType != r.ContentType {
			d = append(d, Detail{Text: fmt.Sprintf("Response %s type changed from %s to %s", r.Status, prev.ContentType, r.ContentType), Breaking: true})
		}
		if !sameJSON(prev.Example, r.Example) {
			d = append(d, examplesDiff("Response "+r.Status, prev.Example, r.Example, true)...)
		}
	}
	for _, r := range a {
		if !seen[r.Status] {
			// Losing a success response changes what clients get back; losing an error one does not.
			d = append(d, Detail{Text: fmt.Sprintf("Response %s removed", r.Status), Breaking: strings.HasPrefix(r.Status, "2")})
		}
	}
	return d
}

func compareAuth(a, b *model.Auth) []Detail {
	switch {
	case a == nil && b == nil:
		return nil
	case a == nil:
		return []Detail{{Text: "Now requires authentication (" + b.Type + ")", Breaking: true}}
	case b == nil:
		return []Detail{{Text: "No longer requires authentication"}}
	case a.Type != b.Type || a.Name != b.Name || a.In != b.In:
		return []Detail{{Text: fmt.Sprintf("Authentication changed from %s to %s", authLabel(a), authLabel(b)), Breaking: true}}
	}
	return nil
}

func authLabel(a *model.Auth) string {
	if a.Name != "" {
		return a.Type + " " + a.Name
	}
	return a.Type
}

// examplesDiff names the top-level fields added, removed or retyped when both examples are
// objects. In a response (fieldsBreak), a removed or retyped field breaks clients.
func examplesDiff(what string, a, b json.RawMessage, fieldsBreak bool) []Detail {
	var oa, ob map[string]any
	if json.Unmarshal(a, &oa) != nil || json.Unmarshal(b, &ob) != nil || oa == nil || ob == nil {
		return []Detail{{Text: what + " example changed"}}
	}
	var d []Detail
	for _, k := range sortedKeys(ob) {
		if _, ok := oa[k]; !ok {
			d = append(d, Detail{Text: fmt.Sprintf("%s: new field `%s`", what, k)})
		} else if ot, nt := jsonType(oa[k]), jsonType(ob[k]); ot != nt && ot != "null" && nt != "null" {
			d = append(d, Detail{Text: fmt.Sprintf("%s: type of `%s` changed from %s to %s", what, k, ot, nt), Breaking: fieldsBreak})
		}
	}
	for _, k := range sortedKeys(oa) {
		if _, ok := ob[k]; !ok {
			d = append(d, Detail{Text: fmt.Sprintf("%s: field `%s` removed", what, k), Breaking: fieldsBreak})
		}
	}
	if len(d) == 0 {
		d = append(d, Detail{Text: what + " example changed"})
	}
	return d
}

/* ---------- Helpers ---------- */

func properties(schema map[string]any) map[string]any {
	if p, ok := schema["properties"].(map[string]any); ok {
		return p
	}
	return map[string]any{}
}

func requiredFields(schema map[string]any) map[string]bool {
	out := map[string]bool{}
	if schema == nil {
		return out
	}
	if list, ok := schema["required"].([]any); ok {
		for _, v := range list {
			if s, ok := v.(string); ok {
				out[s] = true
			}
		}
	}
	return out
}

func schemaType(v any) string {
	if m, ok := v.(map[string]any); ok {
		if t, ok := m["type"].(string); ok {
			return t
		}
	}
	return ""
}

func jsonType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	default:
		return "object"
	}
}

func sameJSON(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var va, vb any
	if json.Unmarshal(a, &va) != nil || json.Unmarshal(b, &vb) != nil {
		return false
	}
	ca, _ := json.Marshal(va)
	cb, _ := json.Marshal(vb)
	return bytes.Equal(ca, cb)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
