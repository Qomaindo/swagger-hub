package store

import "context"

// DashboardCounts returns the metric-card numbers over the projects the caller may see.
// Recent imports cover the last 7 days.
func (s *Store) DashboardCounts(ctx context.Context, a Access) (DashboardCounts, error) {
	var c DashboardCounts
	vis := visibleProjects(a, 1)
	err := s.q.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM projects WHERE id IN (`+vis+`)),
			(SELECT count(*) FROM project_endpoints WHERE project_id IN (`+vis+`)),
			(SELECT count(*) FROM project_imports WHERE created_at > now() - interval '7 days' AND project_id IN (`+vis+`)),
			(SELECT count(*) FROM project_environments WHERE is_active AND project_id IN (`+vis+`))`, accessArgs(a)...).
		Scan(&c.Projects, &c.Endpoints, &c.RecentImports, &c.ActiveEnvironments)
	return c, mapErr(err)
}

// TopProjects returns the most recently updated projects the caller may see.
func (s *Store) TopProjects(ctx context.Context, a Access, limit int) ([]ProjectSummary, error) {
	if limit <= 0 {
		limit = 5
	}
	return s.ListProjects(ctx, ProjectFilter{Limit: limit, Access: a})
}

// Search finds projects by name and endpoints by path or summary, within the projects the
// caller may see. Projects come first.
func (s *Store) Search(ctx context.Context, a Access, q string, limit int) ([]SearchHit, error) {
	if limit <= 0 {
		limit = 20
	}
	visible := "TRUE"
	if !a.All {
		visible = memberOf("p", 3)
	}
	pattern := likePattern(q)
	rows, err := s.q.Query(ctx, `
		(SELECT 'project', p.id, p.name, 0::bigint, '', '', p.description, 0 AS grp, p.updated_at, 0 AS ord
		 FROM projects p
		 WHERE (p.name ILIKE $1 OR p.slug ILIKE $1) AND `+visible+`
		 ORDER BY p.updated_at DESC
		 LIMIT $2)
		UNION ALL
		(SELECT 'endpoint', p.id, p.name, e.id, e.method, e.path, e.summary, 1 AS grp, p.updated_at, e.sort_order
		 FROM project_endpoints e
		 JOIN projects p ON p.id = e.project_id
		 WHERE (e.path ILIKE $1 OR e.summary ILIKE $1) AND `+visible+`
		 ORDER BY p.updated_at DESC, e.sort_order
		 LIMIT $2)
		ORDER BY grp, updated_at DESC, ord
		LIMIT $2`, append([]any{pattern, limit}, accessArgs(a)...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []SearchHit{}
	for rows.Next() {
		var h SearchHit
		var grp, ord int
		var updated any
		if err := rows.Scan(&h.Kind, &h.ProjectID, &h.ProjectName, &h.EndpointID, &h.Method, &h.Path,
			&h.Summary, &grp, &updated, &ord); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
