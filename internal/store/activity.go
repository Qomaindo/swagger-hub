package store

import (
	"context"
	"encoding/json"
	"time"
)

// Activity is one entry in a project's activity log.
type Activity struct {
	ID        int64          `json:"id"`
	ProjectID int64          `json:"project_id"`
	UserID    *int64         `json:"user_id"`
	UserName  string         `json:"user_name"`
	AvatarURL string         `json:"avatar_url"`
	Action    string         `json:"action"`
	Target    string         `json:"target"`
	Details   map[string]any `json:"details"`
	CreatedAt time.Time      `json:"created_at"`
}

// AddActivity records that userID did action on target in a project. details must not hold
// secret values.
func (s *Store) AddActivity(ctx context.Context, projectID, userID int64, action, target string, details map[string]any) error {
	text, err := jsonText(details, "{}")
	if err != nil {
		return err
	}
	_, err = s.q.Exec(ctx, `
		INSERT INTO project_activity (project_id, user_id, action, target, details)
		VALUES ($1, NULLIF($2, 0), $3, $4, $5)`, projectID, userID, action, target, text)
	return mapErr(err)
}

// ListActivity returns a project's activity newest first: up to limit entries older than
// beforeID (0 for the newest).
func (s *Store) ListActivity(ctx context.Context, projectID, beforeID int64, limit int) ([]Activity, error) {
	rows, err := s.q.Query(ctx, `
		SELECT a.id, a.project_id, a.user_id, COALESCE(u.name, ''), COALESCE(u.avatar_url, ''), a.action,
			a.target, a.details, a.created_at
		FROM project_activity a
		LEFT JOIN users u ON u.id = a.user_id
		WHERE a.project_id = $1 AND ($2 = 0 OR a.id < $2)
		ORDER BY a.id DESC
		LIMIT $3`, projectID, beforeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Activity{}
	for rows.Next() {
		var a Activity
		var details []byte
		if err := rows.Scan(&a.ID, &a.ProjectID, &a.UserID, &a.UserName, &a.AvatarURL, &a.Action, &a.Target,
			&details, &a.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(details, &a.Details); err != nil || a.Details == nil {
			a.Details = map[string]any{}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
