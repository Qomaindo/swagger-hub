// Package testutil provides an isolated, migrated PostgreSQL schema for DB-backed tests.
package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"swagger-hub/internal/db"
	"swagger-hub/migrations"
)

// TestDatabaseURL returns TEST_DATABASE_URL from the environment, falling back to the
// repository's .env file. It never reads DATABASE_URL, so tests cannot hit the app database by accident.
func TestDatabaseURL() string {
	if v := os.Getenv("TEST_DATABASE_URL"); v != "" {
		return v
	}
	if root := repoRoot(); root != "" {
		if env, err := godotenv.Read(filepath.Join(root, ".env")); err == nil {
			return env["TEST_DATABASE_URL"]
		}
	}
	return ""
}

// NewTestDB creates a schema named test_<random>, opens a pool whose search_path is that schema,
// runs all migrations and drops the schema when the test ends. It skips the test when
// TEST_DATABASE_URL is not set. The public schema is never touched.
func NewTestDB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	url := TestDatabaseURL()
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping database test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	schema := "test_" + randomHex(6)
	ident := pgx.Identifier{schema}.Sanitize()

	admin, err := db.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connecting to TEST_DATABASE_URL: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+ident); err != nil {
		admin.Close()
		t.Fatalf("creating test schema (the user needs CREATE privilege on the database): %v", err)
	}

	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parsing TEST_DATABASE_URL: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := db.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connecting with test schema: %v", err)
	}

	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := admin.Exec(cleanupCtx, "DROP SCHEMA "+ident+" CASCADE"); err != nil {
			t.Errorf("dropping test schema %s: %v", schema, err)
		}
		admin.Close()
	})

	if _, err := db.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrating test schema: %v", err)
	}
	return pool
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// repoRoot walks up from the working directory to the directory containing go.mod.
func repoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
