package store

import (
	"context"
	"encoding/json"

	"swagger-hub/internal/changelog"
)

// CreateImport records one import in the history feed, with what it changed.
func (s *Store) CreateImport(ctx context.Context, imp Import) (*Import, error) {
	var changes any
	if imp.Changes != nil {
		text, err := jsonText(imp.Changes, "null")
		if err != nil {
			return nil, err
		}
		changes = text
	}
	err := s.q.QueryRow(ctx, `
		INSERT INTO project_imports (project_id, version, source_format, endpoint_count, imported_by, changes_json)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, created_at`,
		imp.ProjectID, imp.Version, imp.SourceFormat, imp.EndpointCount, imp.ImportedBy, changes).
		Scan(&imp.ID, &imp.CreatedAt)
	if err != nil {
		return nil, mapErr(err)
	}
	return &imp, nil
}

// ListRecentImports returns the newest imports, with project and importer names, of the projects
// the caller may see. Changes are left out.
func (s *Store) ListRecentImports(ctx context.Context, a Access, limit int) ([]Import, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.q.Query(ctx, `
		SELECT i.id, i.project_id, p.name, p.slug, i.version, i.source_format, i.endpoint_count,
			i.imported_by, COALESCE(u.name, ''), i.created_at
		FROM project_imports i
		JOIN projects p ON p.id = i.project_id
		LEFT JOIN users u ON u.id = i.imported_by
		WHERE i.project_id IN (`+visibleProjects(a, 2)+`)
		ORDER BY i.created_at DESC, i.id DESC
		LIMIT $1`, append([]any{limit}, accessArgs(a)...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Import{}
	for rows.Next() {
		var imp Import
		if err := rows.Scan(&imp.ID, &imp.ProjectID, &imp.ProjectName, &imp.ProjectSlug, &imp.Version,
			&imp.SourceFormat, &imp.EndpointCount, &imp.ImportedBy, &imp.ImportedByName, &imp.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, imp)
	}
	return out, rows.Err()
}

// ListProjectImports returns one project's imports, newest first, with their changelogs.
func (s *Store) ListProjectImports(ctx context.Context, projectID int64, limit int) ([]Import, error) {
	rows, err := s.q.Query(ctx, `
		SELECT i.id, i.project_id, p.name, p.slug, i.version, i.source_format, i.endpoint_count,
			i.imported_by, COALESCE(u.name, ''), i.created_at, i.changes_json
		FROM project_imports i
		JOIN projects p ON p.id = i.project_id
		LEFT JOIN users u ON u.id = i.imported_by
		WHERE i.project_id = $1
		ORDER BY i.created_at DESC, i.id DESC
		LIMIT $2`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Import{}
	for rows.Next() {
		var imp Import
		var changes []byte
		if err := rows.Scan(&imp.ID, &imp.ProjectID, &imp.ProjectName, &imp.ProjectSlug, &imp.Version,
			&imp.SourceFormat, &imp.EndpointCount, &imp.ImportedBy, &imp.ImportedByName, &imp.CreatedAt, &changes); err != nil {
			return nil, err
		}
		if len(changes) > 0 {
			var cl changelog.Changelog
			if err := json.Unmarshal(changes, &cl); err == nil {
				imp.Changes = &cl
			}
		}
		out = append(out, imp)
	}
	return out, rows.Err()
}

// decodeInto unmarshals JSON text read from a json column.
func decodeInto(text string, dst any) error {
	return json.Unmarshal([]byte(text), dst)
}
