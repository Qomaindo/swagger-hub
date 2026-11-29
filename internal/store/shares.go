package store

import (
	"context"
	"encoding/json"
	"time"
)

// ShareHeader is one response header kept in a shared response.
type ShareHeader struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ResponseShare is a read-only snapshot of one Try It Out response that anyone with the link can
// open until it expires or is revoked. Body is empty in lists.
type ResponseShare struct {
	ID            int64         `json:"id"`
	ProjectID     int64         `json:"project_id"`
	ProjectName   string        `json:"project_name"`
	EndpointID    *int64        `json:"endpoint_id"`
	CreatedBy     *int64        `json:"created_by"`
	CreatedByName string        `json:"created_by_name"`
	Title         string        `json:"title"`
	Method        string        `json:"method"`
	Target        string        `json:"target"`
	Status        int           `json:"status"`
	StatusText    string        `json:"status_text"`
	LatencyMS     int64         `json:"latency_ms"`
	Size          int           `json:"size"`
	Headers       []ShareHeader `json:"headers"`
	Body          string        `json:"body,omitempty"`
	BodyIsJSON    bool          `json:"body_is_json"`
	Truncated     bool          `json:"truncated"`
	Binary        bool          `json:"binary"`
	HiddenHeaders int           `json:"hidden_headers"`
	Redactions    int           `json:"redactions"`
	ExpiresAt     time.Time     `json:"expires_at"`
	RevokedAt     *time.Time    `json:"revoked_at"`
	ViewCount     int           `json:"view_count"`
	LastViewedAt  *time.Time    `json:"last_viewed_at"`
	CreatedAt     time.Time     `json:"created_at"`
}

// Active reports whether the link still opens.
func (s ResponseShare) Active(now time.Time) bool {
	return s.RevokedAt == nil && now.Before(s.ExpiresAt)
}

// shareKeep is how long expired or revoked shares stay listed before they are deleted.
const shareKeep = 7 * 24 * time.Hour

const shareCols = `s.id, s.project_id, p.name, s.endpoint_id, s.created_by, COALESCE(u.name, ''), s.title,
	s.method, s.target, s.status, s.status_text, s.latency_ms, s.size, s.headers_json, %s, s.body_is_json,
	s.truncated, s.is_binary, s.hidden_headers, s.redactions, s.expires_at, s.revoked_at, s.view_count,
	s.last_viewed_at, s.created_at`

func shareSelect(withBody bool) string {
	body := "''"
	if withBody {
		body = "s.body"
	}
	return "SELECT " + sprintf(shareCols, body)
}

func scanShare(row interface{ Scan(...any) error }) (*ResponseShare, error) {
	var s ResponseShare
	var headers []byte
	if err := row.Scan(&s.ID, &s.ProjectID, &s.ProjectName, &s.EndpointID, &s.CreatedBy, &s.CreatedByName,
		&s.Title, &s.Method, &s.Target, &s.Status, &s.StatusText, &s.LatencyMS, &s.Size, &headers, &s.Body,
		&s.BodyIsJSON, &s.Truncated, &s.Binary, &s.HiddenHeaders, &s.Redactions, &s.ExpiresAt, &s.RevokedAt,
		&s.ViewCount, &s.LastViewedAt, &s.CreatedAt); err != nil {
		return nil, mapErr(err)
	}
	if err := json.Unmarshal(headers, &s.Headers); err != nil || s.Headers == nil {
		s.Headers = []ShareHeader{}
	}
	return &s, nil
}

// CreateShare stores a snapshot under the hash of its link token. It also deletes shares that
// expired or were revoked more than a week ago.
func (s *Store) CreateShare(ctx context.Context, sh ResponseShare, tokenHash []byte) (*ResponseShare, error) {
	if _, err := s.q.Exec(ctx, `DELETE FROM response_shares WHERE LEAST(expires_at, COALESCE(revoked_at, expires_at)) < $1`,
		time.Now().Add(-shareKeep)); err != nil {
		return nil, err
	}
	headers, err := jsonText(sh.Headers, "[]")
	if err != nil {
		return nil, err
	}
	var id int64
	err = s.q.QueryRow(ctx, `
		INSERT INTO response_shares (token_hash, project_id, endpoint_id, created_by, title, method, target,
			status, status_text, latency_ms, size, headers_json, body, body_is_json, truncated, is_binary,
			hidden_headers, redactions, expires_at)
		VALUES ($1, $2, $3, NULLIF($4, 0), $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)
		RETURNING id`,
		tokenHash, sh.ProjectID, sh.EndpointID, derefID(sh.CreatedBy), sh.Title, sh.Method, sh.Target, sh.Status,
		sh.StatusText, sh.LatencyMS, sh.Size, headers, sh.Body, sh.BodyIsJSON, sh.Truncated, sh.Binary,
		sh.HiddenHeaders, sh.Redactions, sh.ExpiresAt).Scan(&id)
	if err != nil {
		return nil, mapErr(err)
	}
	return s.GetShare(ctx, id)
}

func derefID(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// GetShare returns a share without its body, active or not.
func (s *Store) GetShare(ctx context.Context, id int64) (*ResponseShare, error) {
	return scanShare(s.q.QueryRow(ctx, shareSelect(false)+`
		FROM response_shares s JOIN projects p ON p.id = s.project_id LEFT JOIN users u ON u.id = s.created_by
		WHERE s.id = $1`, id))
}

// OpenShare returns an active share by its token hash and counts the view. Expired, revoked and
// unknown links are all ErrNotFound.
func (s *Store) OpenShare(ctx context.Context, tokenHash []byte) (*ResponseShare, error) {
	return scanShare(s.q.QueryRow(ctx, `
		WITH s AS (
			UPDATE response_shares SET view_count = view_count + 1, last_viewed_at = now()
			WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now()
			RETURNING *
		)
		`+shareSelect(true)+`
		FROM s JOIN projects p ON p.id = s.project_id LEFT JOIN users u ON u.id = s.created_by`, tokenHash))
}

// ListShares returns shares newest first, without bodies: everyone's when all is set, otherwise
// the ones userID created.
func (s *Store) ListShares(ctx context.Context, userID int64, all bool) ([]ResponseShare, error) {
	where, args := "WHERE s.created_by = $1", []any{userID}
	if all {
		where, args = "", nil
	}
	rows, err := s.q.Query(ctx, shareSelect(false)+`
		FROM response_shares s JOIN projects p ON p.id = s.project_id LEFT JOIN users u ON u.id = s.created_by
		`+where+` ORDER BY s.created_at DESC, s.id DESC LIMIT 200`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ResponseShare{}
	for rows.Next() {
		sh, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sh)
	}
	return out, rows.Err()
}

// RevokeShare stops a link from opening. Revoking twice is not an error.
func (s *Store) RevokeShare(ctx context.Context, id int64) error {
	tag, err := s.q.Exec(ctx, `UPDATE response_shares SET revoked_at = COALESCE(revoked_at, now()) WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
