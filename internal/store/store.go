// Package store holds all SQL access. There is no ORM: each function runs explicit queries.
package store

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"swagger-hub/internal/jsonx"
)

// Sentinel errors. Handlers map them to HTTP statuses.
var (
	ErrNotFound        = errors.New("not found")
	ErrConflict        = errors.New("already exists")
	ErrLastEnvironment = errors.New("a project must keep at least one environment")
)

// ConflictError is a unique-constraint violation. errors.Is(err, ErrConflict) is true for it.
type ConflictError struct {
	Constraint string
}

func (e *ConflictError) Error() string { return "already exists (" + e.Constraint + ")" }

// Is makes errors.Is(err, ErrConflict) match.
func (e *ConflictError) Is(target error) bool { return target == ErrConflict }

// Field names the user-facing field behind the violated constraint, or "".
func (e *ConflictError) Field() string {
	switch e.Constraint {
	case "users_email_key":
		return "email"
	case "projects_slug_key":
		return "slug"
	case "project_environments_project_id_env_name_key":
		return "env_name"
	}
	return ""
}

// Querier is satisfied by both *pgxpool.Pool and pgx.Tx.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	CopyFrom(ctx context.Context, table pgx.Identifier, columns []string, src pgx.CopyFromSource) (int64, error)
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Store runs queries against the pool, or against a transaction inside WithTx.
type Store struct {
	q Querier
}

// New returns a Store backed by the pool.
func New(pool *pgxpool.Pool) *Store { return &Store{q: pool} }

// WithTx runs fn in a transaction (a savepoint when already inside one).
// The transaction commits when fn returns nil and rolls back otherwise.
func (s *Store) WithTx(ctx context.Context, fn func(tx *Store) error) error {
	return pgx.BeginFunc(ctx, s.q, func(tx pgx.Tx) error {
		return fn(&Store{q: tx})
	})
}

// mapErr converts driver errors into the package's sentinel errors.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return &ConflictError{Constraint: pgErr.ConstraintName}
	}
	return err
}

// jsonText renders v as JSON text for json (not jsonb) columns, without HTML escaping.
// nil renders as fallback.
func jsonText(v any, fallback string) (string, error) {
	if v == nil {
		return fallback, nil
	}
	b, err := jsonx.Marshal(v)
	if err != nil {
		return "", err
	}
	if string(b) == "null" {
		return fallback, nil
	}
	return string(b), nil
}

// likePattern escapes LIKE wildcards in user input and wraps it in %...%.
func likePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(strings.TrimSpace(q)) + "%"
}

// Ping checks that the database answers a trivial query.
func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.q.QueryRow(ctx, "SELECT 1").Scan(&one)
}
