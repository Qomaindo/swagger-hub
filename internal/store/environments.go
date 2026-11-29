package store

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"

	"swagger-hub/internal/model"
)

const envCols = `id, project_id, env_name, base_url, variables_json, default_headers_json, is_active,
	sort_order, created_at, updated_at, auth_json`

func scanEnv(row pgx.Row) (*Environment, error) {
	var e Environment
	var auth []byte
	if err := row.Scan(&e.ID, &e.ProjectID, &e.Name, &e.BaseURL, &e.Variables, &e.DefaultHeaders,
		&e.IsActive, &e.SortOrder, &e.CreatedAt, &e.UpdatedAt, &auth); err != nil {
		return nil, mapErr(err)
	}
	if len(auth) > 0 {
		var a EnvAuth
		if json.Unmarshal(auth, &a) == nil && a.EndpointID > 0 {
			e.Auth = &a
		}
	}
	if e.Variables == nil {
		e.Variables = []model.Variable{}
	}
	if e.DefaultHeaders == nil {
		e.DefaultHeaders = []model.HeaderKV{}
	}
	return &e, nil
}

func nonNilVars(v []model.Variable) []model.Variable {
	if v == nil {
		return []model.Variable{}
	}
	return v
}

func nonNilHeaders(h []model.HeaderKV) []model.HeaderKV {
	if h == nil {
		return []model.HeaderKV{}
	}
	return h
}

// ListEnvs returns a project's environments in display order.
func (s *Store) ListEnvs(ctx context.Context, projectID int64) ([]Environment, error) {
	rows, err := s.q.Query(ctx, `SELECT `+envCols+` FROM project_environments
		WHERE project_id = $1 ORDER BY sort_order, id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Environment{}
	for rows.Next() {
		e, err := scanEnv(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// GetEnv returns ErrNotFound unless the environment belongs to the project.
func (s *Store) GetEnv(ctx context.Context, projectID, envID int64) (*Environment, error) {
	return scanEnv(s.q.QueryRow(ctx, `SELECT `+envCols+` FROM project_environments
		WHERE project_id = $1 AND id = $2`, projectID, envID))
}

// GetActiveEnv returns the project's active environment, or ErrNotFound.
func (s *Store) GetActiveEnv(ctx context.Context, projectID int64) (*Environment, error) {
	return scanEnv(s.q.QueryRow(ctx, `SELECT `+envCols+` FROM project_environments
		WHERE project_id = $1 AND is_active`, projectID))
}

// CreateEnv appends an environment to the project. When e.IsActive is set, the previously
// active environment is deactivated in the same transaction.
func (s *Store) CreateEnv(ctx context.Context, e Environment) (*Environment, error) {
	var created *Environment
	err := s.WithTx(ctx, func(tx *Store) error {
		if e.IsActive {
			if _, err := tx.q.Exec(ctx, `UPDATE project_environments SET is_active = false
				WHERE project_id = $1 AND is_active`, e.ProjectID); err != nil {
				return mapErr(err)
			}
		}
		var err error
		created, err = scanEnv(tx.q.QueryRow(ctx, `
			INSERT INTO project_environments (project_id, env_name, base_url, variables_json,
				default_headers_json, is_active, sort_order, auth_json)
			VALUES ($1, $2, $3, $4, $5, $6,
				COALESCE((SELECT max(sort_order) + 1 FROM project_environments WHERE project_id = $1), 0), $7)
			RETURNING `+envCols,
			e.ProjectID, strings.TrimSpace(e.Name), strings.TrimSpace(e.BaseURL),
			nonNilVars(e.Variables), nonNilHeaders(e.DefaultHeaders), e.IsActive, authJSON(e.Auth)))
		return err
	})
	return created, err
}

// UpdateEnv replaces name, base URL, variables and default headers.
func (s *Store) UpdateEnv(ctx context.Context, e Environment) (*Environment, error) {
	return scanEnv(s.q.QueryRow(ctx, `
		UPDATE project_environments SET
			env_name             = $3,
			base_url             = $4,
			variables_json       = $5,
			default_headers_json = $6,
			auth_json            = $7,
			updated_at           = now()
		WHERE project_id = $1 AND id = $2
		RETURNING `+envCols,
		e.ProjectID, e.ID, strings.TrimSpace(e.Name), strings.TrimSpace(e.BaseURL),
		nonNilVars(e.Variables), nonNilHeaders(e.DefaultHeaders), authJSON(e.Auth)))
}

// authJSON is the auth_json value: NULL when there is no login helper.
func authJSON(a *EnvAuth) any {
	if a == nil || a.EndpointID <= 0 {
		return nil
	}
	b, _ := json.Marshal(a)
	return string(b)
}

// DeleteEnv removes an environment. The last environment cannot be deleted. When the active one
// is removed, the first remaining environment becomes active.
func (s *Store) DeleteEnv(ctx context.Context, projectID, envID int64) error {
	return s.WithTx(ctx, func(tx *Store) error {
		// Lock the project's environments so concurrent deletes cannot remove the last two.
		rows, err := tx.q.Query(ctx, `SELECT id FROM project_environments WHERE project_id = $1 FOR UPDATE`, projectID)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		found := false
		for _, id := range ids {
			if id == envID {
				found = true
			}
		}
		if !found {
			return ErrNotFound
		}
		if len(ids) <= 1 {
			return ErrLastEnvironment
		}

		var wasActive bool
		if err := tx.q.QueryRow(ctx, `DELETE FROM project_environments WHERE id = $1 RETURNING is_active`, envID).
			Scan(&wasActive); err != nil {
			return mapErr(err)
		}
		if wasActive {
			_, err := tx.q.Exec(ctx, `
				UPDATE project_environments SET is_active = true, updated_at = now()
				WHERE id = (SELECT id FROM project_environments WHERE project_id = $1 ORDER BY sort_order, id LIMIT 1)`,
				projectID)
			return mapErr(err)
		}
		return nil
	})
}

// ActivateEnv makes one environment the project's active environment.
func (s *Store) ActivateEnv(ctx context.Context, projectID, envID int64) error {
	return s.WithTx(ctx, func(tx *Store) error {
		if _, err := tx.GetEnv(ctx, projectID, envID); err != nil {
			return err
		}
		if _, err := tx.q.Exec(ctx, `UPDATE project_environments SET is_active = false
			WHERE project_id = $1 AND is_active AND id <> $2`, projectID, envID); err != nil {
			return mapErr(err)
		}
		_, err := tx.q.Exec(ctx, `UPDATE project_environments SET is_active = true, updated_at = now()
			WHERE id = $1`, envID)
		return mapErr(err)
	})
}

// MergeVariables adds variables whose keys the environment does not have yet.
// Existing values are never overwritten. It returns the number of variables added.
func (s *Store) MergeVariables(ctx context.Context, projectID, envID int64, vars []model.Variable) (int, error) {
	added := 0
	err := s.WithTx(ctx, func(tx *Store) error {
		env, err := scanEnv(tx.q.QueryRow(ctx, `SELECT `+envCols+` FROM project_environments
			WHERE project_id = $1 AND id = $2 FOR UPDATE`, projectID, envID))
		if err != nil {
			return err
		}
		have := make(map[string]bool, len(env.Variables))
		for _, v := range env.Variables {
			have[v.Key] = true
		}
		merged := env.Variables
		for _, v := range vars {
			if v.Key == "" || have[v.Key] {
				continue
			}
			have[v.Key] = true
			merged = append(merged, v)
			added++
		}
		if added == 0 {
			return nil
		}
		_, err = tx.q.Exec(ctx, `UPDATE project_environments SET variables_json = $2, updated_at = now()
			WHERE id = $1`, envID, merged)
		return mapErr(err)
	})
	return added, err
}

// SetBaseURLIfEmpty fills the base URL only when it is blank (used on re-import).
func (s *Store) SetBaseURLIfEmpty(ctx context.Context, projectID, envID int64, baseURL string) error {
	_, err := s.q.Exec(ctx, `UPDATE project_environments SET base_url = $3, updated_at = now()
		WHERE project_id = $1 AND id = $2 AND base_url = ''`, projectID, envID, strings.TrimSpace(baseURL))
	return mapErr(err)
}
