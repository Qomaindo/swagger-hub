package store

import (
	"context"
	"encoding/json"
	"fmt"
)

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }

// GetSetting decodes the app setting stored under key into dst, or returns ErrNotFound.
func (s *Store) GetSetting(ctx context.Context, key string, dst any) error {
	var raw []byte
	if err := s.q.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, key).Scan(&raw); err != nil {
		return mapErr(err)
	}
	return json.Unmarshal(raw, dst)
}

// PutSetting stores value under key, replacing what was there.
func (s *Store) PutSetting(ctx context.Context, key string, value any, by int64) error {
	text, err := jsonText(value, "null")
	if err != nil {
		return err
	}
	_, err = s.q.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_by, updated_at) VALUES ($1, $2, NULLIF($3, 0), now())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = now()`,
		key, text, by)
	return err
}
