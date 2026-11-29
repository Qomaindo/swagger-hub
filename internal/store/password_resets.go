package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// CreatePasswordReset stores a reset link for a user (by the SHA-256 of its token). Links the
// user was sent before and has not used stop working: only the newest one counts.
func (s *Store) CreatePasswordReset(ctx context.Context, userID int64, tokenHash string, expires time.Time) error {
	return s.WithTx(ctx, func(tx *Store) error {
		if _, err := tx.q.Exec(ctx, `DELETE FROM password_resets WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
			return mapErr(err)
		}
		_, err := tx.q.Exec(ctx, `INSERT INTO password_resets (user_id, token_hash, expires_at) VALUES ($1, $2, $3)`,
			userID, tokenHash, expires)
		return mapErr(err)
	})
}

// LastPasswordReset returns when the user was last sent a reset link (zero time if never).
func (s *Store) LastPasswordReset(ctx context.Context, userID int64) (time.Time, error) {
	var at time.Time
	err := s.q.QueryRow(ctx, `SELECT created_at FROM password_resets WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1`,
		userID).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	return at, mapErr(err)
}

// ResetPassword sets the new password hash, marks the link used and raises the session version,
// which ends every session. Used, expired and inactive users' links all give ErrNotFound.
func (s *Store) ResetPassword(ctx context.Context, tokenHash, passwordHash string) (*User, error) {
	var user *User
	err := s.WithTx(ctx, func(tx *Store) error {
		var userID int64
		err := tx.q.QueryRow(ctx, `
			SELECT r.user_id FROM password_resets r JOIN users u ON u.id = r.user_id
			WHERE r.token_hash = $1 AND r.used_at IS NULL AND r.expires_at > now() AND u.status = $2
			FOR UPDATE OF r`, tokenHash, StatusActive).Scan(&userID)
		if err != nil {
			return mapErr(err)
		}
		if _, err := tx.q.Exec(ctx, `UPDATE password_resets SET used_at = now() WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
			return mapErr(err)
		}
		user, err = scanUser(tx.q.QueryRow(ctx, `
			UPDATE users SET password_hash = $2, session_version = session_version + 1, updated_at = now()
			WHERE id = $1 RETURNING `+userCols, userID, passwordHash))
		return err
	})
	return user, err
}
