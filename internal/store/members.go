package store

import (
	"context"
	"fmt"
)

// memberOf is a SQL condition: the project aliased alias has the user in placeholder $arg as a
// member. Every query that lists projects for a non-admin goes through it.
func memberOf(alias string, arg int) string {
	return fmt.Sprintf("EXISTS (SELECT 1 FROM project_members m WHERE m.project_id = %s.id AND m.user_id = $%d)", alias, arg)
}

// visibleProjects is a subquery of the project IDs a caller may see, for counting related rows.
// arg is the placeholder holding Access.UserID.
func visibleProjects(a Access, arg int) string {
	if a.All {
		return "SELECT id FROM projects"
	}
	return fmt.Sprintf("SELECT project_id FROM project_members WHERE user_id = $%d", arg)
}

// ProjectRole returns the user's role in the project ("viewer" or "editor"), or ErrNotFound
// when the user is not a member. It does not check that the project exists.
func (s *Store) ProjectRole(ctx context.Context, projectID, userID int64) (string, error) {
	var role string
	err := s.q.QueryRow(ctx, `SELECT role FROM project_members WHERE project_id = $1 AND user_id = $2`,
		projectID, userID).Scan(&role)
	return role, mapErr(err)
}

// IsEditorAnywhere reports whether the user is an editor of at least one project.
func (s *Store) IsEditorAnywhere(ctx context.Context, userID int64) (bool, error) {
	var ok bool
	err := s.q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM project_members WHERE user_id = $1 AND role = 'editor')`,
		userID).Scan(&ok)
	return ok, mapErr(err)
}

// ListMembers returns a project's members, editors first, then by name.
func (s *Store) ListMembers(ctx context.Context, projectID int64) ([]Member, error) {
	rows, err := s.q.Query(ctx, `
		SELECT m.project_id, m.user_id, m.role, u.name, u.email, u.avatar_url, u.role, u.status,
			COALESCE(a.name, ''), m.created_at
		FROM project_members m
		JOIN users u ON u.id = m.user_id
		LEFT JOIN users a ON a.id = m.added_by
		WHERE m.project_id = $1
		ORDER BY m.role = 'editor' DESC, lower(u.name), u.id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ProjectID, &m.UserID, &m.Role, &m.Name, &m.Email, &m.AvatarURL, &m.UserRole,
			&m.Status, &m.AddedByName, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetMember returns one membership, or ErrNotFound.
func (s *Store) GetMember(ctx context.Context, projectID, userID int64) (*Member, error) {
	members, err := s.ListMembers(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for i := range members {
		if members[i].UserID == userID {
			return &members[i], nil
		}
	}
	return nil, ErrNotFound
}

// AddMember gives a user access to a project; addedBy 0 records no one. An existing membership
// gives a ConflictError.
func (s *Store) AddMember(ctx context.Context, projectID, userID int64, role string, addedBy int64) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO project_members (project_id, user_id, role, added_by) VALUES ($1, $2, $3, NULLIF($4, 0))`,
		projectID, userID, role, addedBy)
	return mapErr(err)
}

// SetMemberRole changes a member's role; ErrNotFound when the user is not a member.
func (s *Store) SetMemberRole(ctx context.Context, projectID, userID int64, role string) error {
	tag, err := s.q.Exec(ctx, `UPDATE project_members SET role = $3 WHERE project_id = $1 AND user_id = $2`,
		projectID, userID, role)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RemoveMember takes away a user's access; ErrNotFound when the user is not a member.
func (s *Store) RemoveMember(ctx context.Context, projectID, userID int64) error {
	tag, err := s.q.Exec(ctx, `DELETE FROM project_members WHERE project_id = $1 AND user_id = $2`, projectID, userID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// accessArgs is the query argument for memberOf / visibleProjects: the user ID, or nothing for
// admins, whose queries do not reference it (Postgres rejects unused parameters).
func accessArgs(a Access) []any {
	if a.All {
		return nil
	}
	return []any{a.UserID}
}
