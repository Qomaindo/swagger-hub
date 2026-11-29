package store

import (
	"context"
	"encoding/json"
	"time"
)

// TryItHistoryKeep is how many entries each user keeps per endpoint.
const TryItHistoryKeep = 20

// TryItEntry is one Try It Out request a user sent, with its (redacted) response. Inputs are the
// request as typed, {{variables}} unresolved. Lists leave Inputs, Headers and Body empty.
type TryItEntry struct {
	ID         int64           `json:"id"`
	UserID     int64           `json:"user_id"`
	ProjectID  int64           `json:"project_id"`
	EndpointID int64           `json:"endpoint_id"`
	EnvName    string          `json:"env_name"`
	Method     string          `json:"method"`
	Target     string          `json:"target"`
	Inputs     json.RawMessage `json:"inputs,omitempty"`
	Status     int             `json:"status"`
	StatusText string          `json:"status_text"`
	LatencyMS  int64           `json:"latency_ms"`
	Size       int             `json:"size"`
	Headers    []ShareHeader   `json:"headers,omitempty"`
	Body       string          `json:"body,omitempty"`
	BodyIsJSON bool            `json:"body_is_json"`
	Truncated  bool            `json:"truncated"`
	Binary     bool            `json:"binary"`
	CreatedAt  time.Time       `json:"created_at"`
}

// AddTryIt stores an entry and drops the user's oldest ones for that endpoint beyond the limit.
func (s *Store) AddTryIt(ctx context.Context, e TryItEntry) (int64, error) {
	headers, err := jsonText(e.Headers, "[]")
	if err != nil {
		return 0, err
	}
	inputs := string(e.Inputs)
	if inputs == "" || !json.Valid(e.Inputs) {
		inputs = "{}"
	}
	var id int64
	err = s.WithTx(ctx, func(tx *Store) error {
		if err := tx.q.QueryRow(ctx, `
			INSERT INTO tryit_history (user_id, project_id, endpoint_id, env_name, method, target, request_json,
				status, status_text, latency_ms, size, headers_json, body, body_is_json, truncated, is_binary)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			RETURNING id`,
			e.UserID, e.ProjectID, e.EndpointID, e.EnvName, e.Method, e.Target, inputs, e.Status, e.StatusText,
			e.LatencyMS, e.Size, headers, e.Body, e.BodyIsJSON, e.Truncated, e.Binary).Scan(&id); err != nil {
			return mapErr(err)
		}
		_, err := tx.q.Exec(ctx, `
			DELETE FROM tryit_history WHERE user_id = $1 AND endpoint_id = $2 AND id NOT IN (
				SELECT id FROM tryit_history WHERE user_id = $1 AND endpoint_id = $2 ORDER BY id DESC LIMIT $3)`,
			e.UserID, e.EndpointID, TryItHistoryKeep)
		return mapErr(err)
	})
	return id, err
}

const tryItCols = `id, user_id, project_id, endpoint_id, env_name, method, target, status, status_text,
	latency_ms, size, body_is_json, truncated, is_binary, created_at`

func scanTryIt(row interface{ Scan(...any) error }, extra ...any) (*TryItEntry, error) {
	var e TryItEntry
	dst := []any{&e.ID, &e.UserID, &e.ProjectID, &e.EndpointID, &e.EnvName, &e.Method, &e.Target, &e.Status,
		&e.StatusText, &e.LatencyMS, &e.Size, &e.BodyIsJSON, &e.Truncated, &e.Binary, &e.CreatedAt}
	if err := row.Scan(append(dst, extra...)...); err != nil {
		return nil, mapErr(err)
	}
	return &e, nil
}

// ListTryIt returns a user's recent entries for one endpoint, newest first, without bodies.
func (s *Store) ListTryIt(ctx context.Context, userID, projectID, endpointID int64) ([]TryItEntry, error) {
	rows, err := s.q.Query(ctx, `SELECT `+tryItCols+` FROM tryit_history
		WHERE user_id = $1 AND project_id = $2 AND endpoint_id = $3 ORDER BY id DESC LIMIT $4`,
		userID, projectID, endpointID, TryItHistoryKeep)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TryItEntry{}
	for rows.Next() {
		e, err := scanTryIt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// GetTryIt returns one of the user's entries in full, or ErrNotFound (also for other users').
func (s *Store) GetTryIt(ctx context.Context, userID, id int64) (*TryItEntry, error) {
	var inputs, headers []byte
	var body string
	e, err := scanTryIt(s.q.QueryRow(ctx, `SELECT `+tryItCols+`, request_json, headers_json, body
		FROM tryit_history WHERE id = $1 AND user_id = $2`, id, userID), &inputs, &headers, &body)
	if err != nil {
		return nil, err
	}
	e.Inputs, e.Body = inputs, body
	if json.Unmarshal(headers, &e.Headers) != nil || e.Headers == nil {
		e.Headers = []ShareHeader{}
	}
	return e, nil
}

// ClearTryIt deletes a user's entries for one endpoint.
func (s *Store) ClearTryIt(ctx context.Context, userID, projectID, endpointID int64) error {
	_, err := s.q.Exec(ctx, `DELETE FROM tryit_history WHERE user_id = $1 AND project_id = $2 AND endpoint_id = $3`,
		userID, projectID, endpointID)
	return mapErr(err)
}
