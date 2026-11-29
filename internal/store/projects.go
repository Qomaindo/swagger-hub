package store

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

const projectCols = `p.id, p.name, p.slug, p.description, p.version, p.source_format, p.endpoint_count,
	p.created_by, COALESCE(u.name, ''), p.created_at, p.updated_at`

const projectFrom = ` FROM projects p LEFT JOIN users u ON u.id = p.created_by `

func scanProject(row pgx.Row, extra ...any) (*Project, error) {
	var p Project
	dest := append([]any{&p.ID, &p.Name, &p.Slug, &p.Description, &p.Version, &p.SourceFormat,
		&p.EndpointCount, &p.CreatedBy, &p.CreatedByName, &p.CreatedAt, &p.UpdatedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, mapErr(err)
	}
	return &p, nil
}

// CreateProject inserts a project and returns it.
func (s *Store) CreateProject(ctx context.Context, np NewProject) (*Project, error) {
	raw, spec := docText(np.RawJSON), docText(np.SpecJSON)
	var id int64
	err := s.q.QueryRow(ctx, `
		INSERT INTO projects (name, slug, description, version, source_format, raw_json, swagger_spec_json,
			endpoint_count, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id`,
		strings.TrimSpace(np.Name), np.Slug, strings.TrimSpace(np.Description), strings.TrimSpace(np.Version),
		np.SourceFormat, raw, spec, np.EndpointCount, np.CreatedBy).Scan(&id)
	if err != nil {
		return nil, mapErr(err)
	}
	return s.GetProject(ctx, id)
}

// GetProject returns ErrNotFound when the project does not exist.
func (s *Store) GetProject(ctx context.Context, id int64) (*Project, error) {
	return scanProject(s.q.QueryRow(ctx, `SELECT `+projectCols+projectFrom+`WHERE p.id = $1`, id))
}

// GetProjectBySlug returns ErrNotFound when no project has the slug.
func (s *Store) GetProjectBySlug(ctx context.Context, slug string) (*Project, error) {
	return scanProject(s.q.QueryRow(ctx, `SELECT `+projectCols+projectFrom+`WHERE p.slug = $1`, slug))
}

// GetProjectDocuments returns the imported document and the stored OpenAPI spec, byte for byte.
func (s *Store) GetProjectDocuments(ctx context.Context, id int64) (raw, spec []byte, err error) {
	var rawText, specText string
	err = s.q.QueryRow(ctx, `SELECT raw_json::text, swagger_spec_json::text FROM projects WHERE id = $1`, id).
		Scan(&rawText, &specText)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	return []byte(rawText), []byte(specText), nil
}

// ListProjects returns project summaries the caller may see (f.Access), most recently updated
// first, each with the caller's role in it.
func (s *Store) ListProjects(ctx context.Context, f ProjectFilter) ([]ProjectSummary, error) {
	var where []string
	args := []any{f.Access.UserID}
	if !f.Access.All {
		where = append(where, memberOf("p", 1))
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		args = append(args, likePattern(q))
		n := len(args)
		where = append(where, fmt.Sprintf("(p.name ILIKE $%d OR p.description ILIKE $%d OR p.slug ILIKE $%d)", n, n, n))
	}
	switch f.Source {
	case "":
	case "openapi":
		where = append(where, "p.source_format IN ('openapi', 'swagger2')")
	default:
		args = append(args, f.Source)
		where = append(where, fmt.Sprintf("p.source_format = $%d", len(args)))
	}

	sql := `SELECT ` + projectCols + `,
			(SELECT count(*) FROM project_environments e WHERE e.project_id = p.id),
			COALESCE((SELECT jsonb_object_agg(m.method, m.n)
			          FROM (SELECT method, count(*) AS n FROM project_endpoints
			                WHERE project_id = p.id GROUP BY method) m), '{}'::jsonb),
			COALESCE((SELECT m.role FROM project_members m WHERE m.project_id = p.id AND m.user_id = $1), '')` + projectFrom
	if len(where) > 0 {
		sql += "WHERE " + strings.Join(where, " AND ")
	}
	sql += " ORDER BY p.updated_at DESC, p.id DESC"
	if f.Limit > 0 {
		args = append(args, f.Limit)
		sql += fmt.Sprintf(" LIMIT $%d", len(args))
	}

	rows, err := s.q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ProjectSummary{}
	for rows.Next() {
		var sum ProjectSummary
		p, err := scanProject(rows, &sum.EnvCount, &sum.MethodCounts, &sum.MyRole)
		if err != nil {
			return nil, err
		}
		sum.Project = *p
		if f.Access.All {
			sum.MyRole = ProjectRoleEditor
		}
		if sum.MethodCounts == nil {
			sum.MethodCounts = map[string]int{}
		}
		out = append(out, sum)
	}
	return out, rows.Err()
}

// UpdateProjectMeta applies a partial update of name, description and version.
func (s *Store) UpdateProjectMeta(ctx context.Context, id int64, up ProjectMetaUpdate) (*Project, error) {
	tag, err := s.q.Exec(ctx, `
		UPDATE projects SET
			name        = COALESCE($2, name),
			description = COALESCE($3, description),
			version     = COALESCE($4, version),
			updated_at  = now()
		WHERE id = $1`,
		id, trimPtr(up.Name), trimPtr(up.Description), trimPtr(up.Version))
	if err != nil {
		return nil, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return s.GetProject(ctx, id)
}

// ReplaceProjectSpec stores re-imported documents and the new endpoint count.
func (s *Store) ReplaceProjectSpec(ctx context.Context, id int64, up SpecUpdate) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE projects SET
			version           = $2,
			source_format     = $3,
			raw_json          = $4,
			swagger_spec_json = $5,
			endpoint_count    = $6,
			updated_at        = now()
		WHERE id = $1`,
		id, strings.TrimSpace(up.Version), up.SourceFormat, docText(up.RawJSON), docText(up.SpecJSON), up.EndpointCount)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchProject bumps updated_at (e.g. after environment changes).
func (s *Store) TouchProject(ctx context.Context, id int64) error {
	_, err := s.q.Exec(ctx, `UPDATE projects SET updated_at = now() WHERE id = $1`, id)
	return mapErr(err)
}

// DeleteProject removes a project and, by cascade, its endpoints, environments and imports.
func (s *Store) DeleteProject(ctx context.Context, id int64) error {
	tag, err := s.q.Exec(ctx, `DELETE FROM projects WHERE id = $1`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

var slugInvalid = regexp.MustCompile(`[^a-z0-9]+`)

const maxSlugLen = 60

// Slugify turns a name into a URL-safe slug ("Core Payment API" -> "core-payment-api").
func Slugify(name string) string {
	slug := strings.Trim(slugInvalid.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(slug) > maxSlugLen {
		slug = strings.TrimRight(slug[:maxSlugLen], "-")
	}
	if slug == "" {
		slug = "project"
	}
	return slug
}

// UniqueSlug returns Slugify(name), or the first free "-2", "-3", ... variant.
// A concurrent insert can still take it first; CreateProject then returns a ConflictError.
func (s *Store) UniqueSlug(ctx context.Context, name string) (string, error) {
	base := Slugify(name)
	rows, err := s.q.Query(ctx, `SELECT slug FROM projects WHERE slug = $1 OR slug LIKE $2`,
		base, strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(base)+"-%")
	if err != nil {
		return "", err
	}
	taken, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	used := make(map[string]bool, len(taken))
	for _, t := range taken {
		used[t] = true
	}
	if !used[base] {
		return base, nil
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-%d", base, i)
		if !used[candidate] {
			return candidate, nil
		}
	}
}

// docText converts document bytes for a json column; empty input becomes {}.
func docText(b []byte) string {
	if len(strings.TrimSpace(string(b))) == 0 {
		return "{}"
	}
	return string(b)
}

func trimPtr(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	return &t
}
