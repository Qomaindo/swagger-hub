package store

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

const userCols = `id, name, email, password_hash, role, status, avatar_url, preferences,
	last_login_at, created_at, updated_at, session_version`

func scanUser(row pgx.Row) (*User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Name, &u.Email, &u.PasswordHash, &u.Role, &u.Status, &u.AvatarURL,
		&u.Preferences, &u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt, &u.SessionVersion)
	if err != nil {
		return nil, mapErr(err)
	}
	return &u, nil
}

func normalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// CreateUser inserts a user. Email is stored lower-cased; Role and Status default to viewer/active.
func (s *Store) CreateUser(ctx context.Context, u User) (*User, error) {
	if u.Role == "" {
		u.Role = RoleViewer
	}
	if u.Status == "" {
		u.Status = StatusActive
	}
	return scanUser(s.q.QueryRow(ctx, `
		INSERT INTO users (name, email, password_hash, role, status, avatar_url, preferences)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+userCols,
		strings.TrimSpace(u.Name), normalizeEmail(u.Email), u.PasswordHash, u.Role, u.Status, u.AvatarURL, u.Preferences))
}

// GetUserByID returns ErrNotFound when the user does not exist.
func (s *Store) GetUserByID(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.q.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id))
}

// GetUserByEmail matches case-insensitively.
func (s *Store) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	return scanUser(s.q.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE lower(email) = $1`, normalizeEmail(email)))
}

// ListUsers returns every user ordered by name.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.q.Query(ctx, `SELECT `+userCols+` FROM users ORDER BY lower(name), id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, *u)
	}
	return users, rows.Err()
}

// UpdateUser applies a partial update and returns the updated user.
func (s *Store) UpdateUser(ctx context.Context, id int64, up UserUpdate) (*User, error) {
	var email *string
	if up.Email != nil {
		e := normalizeEmail(*up.Email)
		email = &e
	}
	var name *string
	if up.Name != nil {
		n := strings.TrimSpace(*up.Name)
		name = &n
	}
	return scanUser(s.q.QueryRow(ctx, `
		UPDATE users SET
			name        = COALESCE($2, name),
			email       = COALESCE($3, email),
			avatar_url  = COALESCE($4, avatar_url),
			role        = COALESCE($5, role),
			status      = COALESCE($6, status),
			preferences = COALESCE($7, preferences),
			updated_at  = now()
		WHERE id = $1
		RETURNING `+userCols,
		id, name, email, up.AvatarURL, up.Role, up.Status, up.Preferences))
}

// UpdatePassword stores a new password hash.
func (s *Store) UpdatePassword(ctx context.Context, id int64, hash string) error {
	tag, err := s.q.Exec(ctx, `UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1`, id, hash)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchLastLogin records a successful login.
func (s *Store) TouchLastLogin(ctx context.Context, id int64) error {
	_, err := s.q.Exec(ctx, `UPDATE users SET last_login_at = now() WHERE id = $1`, id)
	return mapErr(err)
}

// CountUsers returns the number of users (used to decide whether to seed).
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.q.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, mapErr(err)
}

// CountActiveAdmins returns the number of active admins (for last-admin protection).
func (s *Store) CountActiveAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.q.QueryRow(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND status = 'active'`).Scan(&n)
	return n, mapErr(err)
}
