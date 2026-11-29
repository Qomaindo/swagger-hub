package service

import "swagger-hub/internal/model"

// keepEdited merges a re-imported document with the endpoints edited in Swagger Hub:
//
//   - An edited endpoint replaces the imported one it matches, in the file's position. Matching
//     uses the source key, so an edited method or path still matches; endpoints added by hand
//     match by their current method and path.
//   - Edited endpoints the file no longer has, and hand-made ones, follow at the end.
//   - Unedited endpoints come from the file, so ones it dropped are gone.
//
// It returns the endpoints, numbered in order, and how many edited ones it kept.
func keepEdited(existing, imported []model.Endpoint) ([]model.Endpoint, int) {
	byKey := map[string]int{} // match key -> index in existing
	for i, ep := range existing {
		if !ep.Edited {
			continue
		}
		key := ep.SourceKey
		if key == "" {
			key = model.EndpointKey(ep.Method, ep.Path)
		}
		if _, dup := byKey[key]; !dup {
			byKey[key] = i
		}
	}

	used := map[int]bool{}
	out := make([]model.Endpoint, 0, len(imported)+len(byKey))
	for _, ep := range imported {
		key := model.EndpointKey(ep.Method, ep.Path)
		if i, ok := byKey[key]; ok && !used[i] {
			used[i] = true
			kept := existing[i]
			kept.SourceKey = key // an endpoint added by hand is now tied to the file's endpoint
			out = append(out, kept)
			continue
		}
		out = append(out, ep)
	}
	for i, ep := range existing {
		if ep.Edited && !used[i] {
			out = append(out, ep)
		}
	}

	kept := 0
	for i := range out {
		out[i].ID = 0
		out[i].SortOrder = i
		if out[i].Edited {
			kept++
		}
	}
	return out, kept
}
