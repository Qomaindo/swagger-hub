package importer

import (
	"fmt"
	"strconv"
	"strings"
)

const maxRefDepth = 32

// maxInlineNodes caps how many nodes one schema may expand to. Cycle detection does not stop a
// diamond-shaped $ref graph, which doubles at every level and can grow a few KB into billions of nodes.
const maxInlineNodes = 50_000

// refResolver resolves local JSON references ("#/components/schemas/X") inside one document.
type refResolver struct {
	doc    map[string]any
	warn   func(string)
	budget int // nodes still allowed to be produced by the current inline(); reset per call
}

// lookup follows a JSON pointer. Only local references are supported.
func (r *refResolver) lookup(ref string) (any, bool) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, false
	}
	var cur any = r.doc
	for _, part := range strings.Split(ref[2:], "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[part]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(node) {
				return nil, false
			}
			cur = node[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

// resolve follows a chain of $ref on one node (not its children). Unresolvable refs give an empty map.
func (r *refResolver) resolve(node map[string]any) map[string]any {
	for i := 0; node != nil && i < maxRefDepth; i++ {
		ref, ok := node["$ref"].(string)
		if !ok {
			return node
		}
		target, found := r.lookup(ref)
		m, isMap := target.(map[string]any)
		if !found || !isMap {
			r.warn(fmt.Sprintf("Could not resolve reference %q; only local references (#/...) are supported.", ref))
			return map[string]any{}
		}
		node = m
	}
	if node == nil {
		return map[string]any{}
	}
	if _, stillRef := node["$ref"]; stillRef {
		return map[string]any{}
	}
	return node
}

// inline returns a deep copy of v with every $ref replaced by its target.
// Circular references are cut off with a placeholder object.
func (r *refResolver) inline(v any) any {
	r.budget = maxInlineNodes
	return r.inlineAt(v, map[string]bool{}, 0)
}

func (r *refResolver) inlineAt(v any, stack map[string]bool, depth int) any {
	if r.budget <= 0 {
		return map[string]any{"type": "object", "description": "Schema too large to expand"}
	}
	r.budget--
	switch node := v.(type) {
	case map[string]any:
		if ref, ok := node["$ref"].(string); ok {
			name := ref[strings.LastIndex(ref, "/")+1:]
			if stack[ref] || depth >= maxRefDepth {
				return map[string]any{"type": "object", "description": "Circular reference to " + name}
			}
			target, found := r.lookup(ref)
			if !found {
				r.warn(fmt.Sprintf("Could not resolve reference %q; only local references (#/...) are supported.", ref))
				return map[string]any{}
			}
			stack[ref] = true
			out := r.inlineAt(target, stack, depth+1)
			delete(stack, ref)
			return out
		}
		out := make(map[string]any, len(node))
		for k, child := range node {
			out[k] = r.inlineAt(child, stack, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(node))
		for i, child := range node {
			out[i] = r.inlineAt(child, stack, depth+1)
		}
		return out
	default:
		return v
	}
}

// inlineSchema is inline for schema objects; non-object results give nil.
func (r *refResolver) inlineSchema(v any) map[string]any {
	if v == nil {
		return nil
	}
	m, _ := r.inline(v).(map[string]any)
	return m
}
