package db_test

import (
	"context"
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgconn"

	"swagger-hub/internal/db"
	"swagger-hub/internal/testutil"
	"swagger-hub/migrations"
)

func TestMigrateIsIdempotent(t *testing.T) {
	pool := testutil.NewTestDB(t) // already migrated once
	ctx := context.Background()

	applied, err := db.Migrate(ctx, pool, migrations.FS)
	if err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	if len(applied) != 0 {
		t.Errorf("second run applied %v, want nothing", applied)
	}

	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM schema_migrations").Scan(&n); err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if n != len(files) {
		t.Errorf("schema_migrations rows = %d, want %d (one per migration file)", n, len(files))
	}

	for _, table := range []string{"users", "projects", "project_endpoints", "project_environments", "project_imports"} {
		var exists bool
		err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists)
		if err != nil || !exists {
			t.Errorf("table %s missing (err %v)", table, err)
		}
	}
}

func TestMigrateAppliesNewFilesInOrderAndRollsBackFailures(t *testing.T) {
	pool := testutil.NewTestDB(t)
	ctx := context.Background()

	fsys := fstest.MapFS{
		"002_b.sql": {Data: []byte("CREATE TABLE extra_b (id INT); CREATE TABLE extra_b2 (id INT);")},
		"003_c.sql": {Data: []byte("CREATE TABLE extra_c (id INT); SELECT * FROM no_such_table;")},
	}
	applied, err := db.Migrate(ctx, pool, fsys)
	if err == nil {
		t.Fatal("expected the broken migration to fail")
	}
	if len(applied) != 1 || applied[0] != "002_b" {
		t.Errorf("applied = %v, want [002_b]", applied)
	}

	var cExists bool
	_ = pool.QueryRow(ctx, "SELECT to_regclass('extra_c') IS NOT NULL").Scan(&cExists)
	if cExists {
		t.Error("failed migration was not rolled back")
	}
	var b2Exists bool
	_ = pool.QueryRow(ctx, "SELECT to_regclass('extra_b2') IS NOT NULL").Scan(&b2Exists)
	if !b2Exists {
		t.Error("multi-statement migration did not run every statement")
	}
}

func TestSchemaConstraints(t *testing.T) {
	pool := testutil.NewTestDB(t)
	ctx := context.Background()

	mustCode := func(t *testing.T, err error, code string) {
		t.Helper()
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != code {
			t.Fatalf("err = %v, want SQLSTATE %s", err, code)
		}
	}

	if _, err := pool.Exec(ctx, `INSERT INTO users (name, email, password_hash, role) VALUES ('A', 'a@x.io', 'h', 'admin')`); err != nil {
		t.Fatal(err)
	}
	_, err := pool.Exec(ctx, `INSERT INTO users (name, email, password_hash) VALUES ('B', 'A@X.IO', 'h')`)
	mustCode(t, err, "23505") // case-insensitive unique email

	_, err = pool.Exec(ctx, `INSERT INTO users (name, email, password_hash, role) VALUES ('C', 'c@x.io', 'h', 'owner')`)
	mustCode(t, err, "23514") // role CHECK

	var projectID int64
	err = pool.QueryRow(ctx, `INSERT INTO projects (name, slug, source_format, raw_json, swagger_spec_json)
		VALUES ('P', 'p', 'postman', '{"b":1,"a":2}', '{}') RETURNING id`).Scan(&projectID)
	if err != nil {
		t.Fatal(err)
	}

	// JSON (not JSONB) keeps key order for examples.
	var raw string
	if err := pool.QueryRow(ctx, "SELECT raw_json::text FROM projects WHERE id = $1", projectID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw != `{"b":1,"a":2}` {
		t.Errorf("raw_json = %s, key order not preserved", raw)
	}

	insertEnv := `INSERT INTO project_environments (project_id, env_name, is_active) VALUES ($1, $2, $3)`
	if _, err := pool.Exec(ctx, insertEnv, projectID, "Development", true); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, insertEnv, projectID, "Staging", false); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, insertEnv, projectID, "Production", true)
	mustCode(t, err, "23505") // one active environment per project
	_, err = pool.Exec(ctx, insertEnv, projectID, "Staging", false)
	mustCode(t, err, "23505") // unique env name per project

	if _, err := pool.Exec(ctx, `INSERT INTO project_endpoints (project_id, method, path) VALUES ($1, 'GET', '/a')`, projectID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM projects WHERE id = $1", projectID); err != nil {
		t.Fatal(err)
	}
	var left int
	_ = pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM project_endpoints) + (SELECT count(*) FROM project_environments)").Scan(&left)
	if left != 0 {
		t.Errorf("%d child rows left after project delete; want cascade", left)
	}
}
