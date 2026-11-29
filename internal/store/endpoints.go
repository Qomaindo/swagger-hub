package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"swagger-hub/internal/model"
)

var endpointCopyCols = []string{"project_id", "folder_tag", "method", "path", "summary", "description",
	"sort_order", "headers_json", "params_json", "body_json", "responses_json", "auth_json", "source_key", "edited"}

const endpointCols = `id, project_id, folder_tag, method, path, summary, description, sort_order,
	headers_json::text, params_json::text, body_json::text, responses_json::text, auth_json::text, source_key, edited`

// endpointJSON holds the JSON column values of one endpoint as text, ready for the database.
type endpointJSON struct {
	headers, params, responses string
	body, auth                 any // nil -> SQL NULL
}

func encodeEndpoint(ep model.Endpoint) (endpointJSON, error) {
	var out endpointJSON
	var err error
	if out.headers, err = jsonText(nonNilParams(ep.Headers), "[]"); err != nil {
		return out, fmt.Errorf("headers: %w", err)
	}
	if out.params, err = jsonText(nonNilParams(ep.Params), "[]"); err != nil {
		return out, fmt.Errorf("params: %w", err)
	}
	if out.responses, err = jsonText(nonNilResponses(ep.Responses), "[]"); err != nil {
		return out, fmt.Errorf("responses: %w", err)
	}
	if ep.Body != nil {
		if out.body, err = jsonText(ep.Body, ""); err != nil {
			return out, fmt.Errorf("body: %w", err)
		}
	}
	if ep.Auth != nil {
		if out.auth, err = jsonText(ep.Auth, ""); err != nil {
			return out, fmt.Errorf("auth: %w", err)
		}
	}
	return out, nil
}

// ReplaceEndpoints deletes a project's endpoints and inserts the given ones. Call it inside WithTx
// together with ReplaceProjectSpec so a failed import leaves the old endpoints in place.
// Imported endpoints get a source key from their method and path; edited ones keep theirs.
func (s *Store) ReplaceEndpoints(ctx context.Context, projectID int64, eps []model.Endpoint) error {
	if _, err := s.q.Exec(ctx, `DELETE FROM project_endpoints WHERE project_id = $1`, projectID); err != nil {
		return mapErr(err)
	}
	if len(eps) == 0 {
		return nil
	}

	rows := make([][]any, 0, len(eps))
	for i, ep := range eps {
		enc, err := encodeEndpoint(ep)
		if err != nil {
			return fmt.Errorf("endpoint %d %w", i, err)
		}
		key := ep.SourceKey
		if !ep.Edited && key == "" {
			key = model.EndpointKey(ep.Method, ep.Path)
		}
		rows = append(rows, []any{projectID, ep.FolderTag, ep.Method, ep.Path, ep.Summary, ep.Description,
			ep.SortOrder, enc.headers, enc.params, enc.body, enc.responses, enc.auth, key, ep.Edited})
	}

	_, err := s.q.CopyFrom(ctx, pgx.Identifier{"project_endpoints"}, endpointCopyCols, pgx.CopyFromRows(rows))
	return mapErr(err)
}

// ListEndpoints returns a project's endpoints in display order.
func (s *Store) ListEndpoints(ctx context.Context, projectID int64) ([]model.Endpoint, error) {
	rows, err := s.q.Query(ctx, `SELECT `+endpointCols+` FROM project_endpoints
		WHERE project_id = $1
		ORDER BY sort_order, id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []model.Endpoint{}
	for rows.Next() {
		ep, err := scanEndpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ep)
	}
	return out, rows.Err()
}

// GetEndpoint returns one endpoint of a project, or ErrNotFound.
func (s *Store) GetEndpoint(ctx context.Context, projectID, id int64) (*model.Endpoint, error) {
	return scanEndpoint(s.q.QueryRow(ctx, `SELECT `+endpointCols+` FROM project_endpoints
		WHERE project_id = $1 AND id = $2`, projectID, id))
}

// CreateEndpoint adds an endpoint by hand: it is marked edited, has no source key, and goes last.
func (s *Store) CreateEndpoint(ctx context.Context, ep model.Endpoint) (*model.Endpoint, error) {
	enc, err := encodeEndpoint(ep)
	if err != nil {
		return nil, err
	}
	return scanEndpoint(s.q.QueryRow(ctx, `
		INSERT INTO project_endpoints (project_id, folder_tag, method, path, summary, description, sort_order,
			headers_json, params_json, body_json, responses_json, auth_json, source_key, edited)
		VALUES ($1, $2, $3, $4, $5, $6,
			(SELECT coalesce(max(sort_order), -1) + 1 FROM project_endpoints WHERE project_id = $1),
			$7, $8, $9, $10, $11, '', true)
		RETURNING `+endpointCols,
		ep.ProjectID, ep.FolderTag, ep.Method, ep.Path, ep.Summary, ep.Description,
		enc.headers, enc.params, enc.body, enc.responses, enc.auth))
}

// UpdateEndpoint replaces an endpoint's editable fields and marks it edited. Its source key and
// position stay, so a re-import can still match it.
func (s *Store) UpdateEndpoint(ctx context.Context, ep model.Endpoint) (*model.Endpoint, error) {
	enc, err := encodeEndpoint(ep)
	if err != nil {
		return nil, err
	}
	return scanEndpoint(s.q.QueryRow(ctx, `
		UPDATE project_endpoints SET
			folder_tag = $3, method = $4, path = $5, summary = $6, description = $7,
			headers_json = $8, params_json = $9, body_json = $10, responses_json = $11, auth_json = $12,
			edited = true, updated_at = now()
		WHERE project_id = $1 AND id = $2
		RETURNING `+endpointCols,
		ep.ProjectID, ep.ID, ep.FolderTag, ep.Method, ep.Path, ep.Summary, ep.Description,
		enc.headers, enc.params, enc.body, enc.responses, enc.auth))
}

// DeleteEndpoint removes one endpoint of a project.
func (s *Store) DeleteEndpoint(ctx context.Context, projectID, id int64) error {
	tag, err := s.q.Exec(ctx, `DELETE FROM project_endpoints WHERE project_id = $1 AND id = $2`, projectID, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RecountEndpoints refreshes a project's stored endpoint count and marks it updated.
func (s *Store) RecountEndpoints(ctx context.Context, projectID int64) error {
	_, err := s.q.Exec(ctx, `UPDATE projects SET
			endpoint_count = (SELECT count(*) FROM project_endpoints WHERE project_id = $1),
			updated_at = now()
		WHERE id = $1`, projectID)
	return mapErr(err)
}

// CountEditedEndpoints returns how many of a project's endpoints were edited or added by hand.
func (s *Store) CountEditedEndpoints(ctx context.Context, projectID int64) (int, error) {
	var n int
	err := s.q.QueryRow(ctx, `SELECT count(*) FROM project_endpoints WHERE project_id = $1 AND edited`, projectID).Scan(&n)
	return n, mapErr(err)
}

func scanEndpoint(row pgx.Row) (*model.Endpoint, error) {
	var ep model.Endpoint
	var headers, params, responses string
	var body, auth *string
	if err := row.Scan(&ep.ID, &ep.ProjectID, &ep.FolderTag, &ep.Method, &ep.Path, &ep.Summary,
		&ep.Description, &ep.SortOrder, &headers, &params, &body, &responses, &auth, &ep.SourceKey, &ep.Edited); err != nil {
		return nil, mapErr(err)
	}
	// Decoding from text keeps example key order (json.RawMessage copies the bytes as stored).
	if err := decodeInto(headers, &ep.Headers); err != nil {
		return nil, fmt.Errorf("endpoint %d headers: %w", ep.ID, err)
	}
	if err := decodeInto(params, &ep.Params); err != nil {
		return nil, fmt.Errorf("endpoint %d params: %w", ep.ID, err)
	}
	if err := decodeInto(responses, &ep.Responses); err != nil {
		return nil, fmt.Errorf("endpoint %d responses: %w", ep.ID, err)
	}
	if body != nil {
		ep.Body = &model.Body{}
		if err := decodeInto(*body, ep.Body); err != nil {
			return nil, fmt.Errorf("endpoint %d body: %w", ep.ID, err)
		}
	}
	if auth != nil {
		ep.Auth = &model.Auth{}
		if err := decodeInto(*auth, ep.Auth); err != nil {
			return nil, fmt.Errorf("endpoint %d auth: %w", ep.ID, err)
		}
	}
	ep.Headers = nonNilParams(ep.Headers)
	ep.Params = nonNilParams(ep.Params)
	ep.Responses = nonNilResponses(ep.Responses)
	return &ep, nil
}

// MethodCounts returns endpoint counts per HTTP method for one project.
func (s *Store) MethodCounts(ctx context.Context, projectID int64) (map[string]int, error) {
	rows, err := s.q.Query(ctx, `SELECT method, count(*) FROM project_endpoints WHERE project_id = $1 GROUP BY method`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var method string
		var n int
		if err := rows.Scan(&method, &n); err != nil {
			return nil, err
		}
		counts[method] = n
	}
	return counts, rows.Err()
}

func nonNilParams(p []model.Param) []model.Param {
	if p == nil {
		return []model.Param{}
	}
	return p
}

func nonNilResponses(r []model.Response) []model.Response {
	if r == nil {
		return []model.Response{}
	}
	return r
}
