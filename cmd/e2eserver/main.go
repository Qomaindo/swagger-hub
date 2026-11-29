// Command e2eserver serves Swagger Hub on 127.0.0.1:8091 for the Playwright tests in e2e/, using a
// fresh seeded test_e2e_<random> schema in TEST_DATABASE_URL. Reset emails go to files in E2E_MAIL_DIR.
// Playwright's teardown runs `-cleanup` to drop leftover schemas, since on Windows the server is killed.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/config"
	"swagger-hub/internal/db"
	"swagger-hub/internal/handlers"
	"swagger-hub/internal/mail"
	"swagger-hub/internal/store"
	"swagger-hub/internal/testutil"
	"swagger-hub/internal/tunnel"
	"swagger-hub/migrations"
	"swagger-hub/seed"
)

const schemaPrefix = "test_e2e_"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "e2eserver:", err)
		os.Exit(1)
	}
}

func run() error {
	cleanup := flag.Bool("cleanup", false, "drop every "+schemaPrefix+" schema and exit")
	addr := flag.String("addr", "127.0.0.1:8091", "listen address")
	flag.Parse()

	url := testutil.TestDatabaseURL()
	if url == "" {
		return errors.New("TEST_DATABASE_URL is not set (environment or .env)")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))

	admin, err := db.Connect(ctx, url)
	if err != nil {
		return fmt.Errorf("connecting to TEST_DATABASE_URL: %w", err)
	}
	defer admin.Close()
	if *cleanup {
		return dropAll(ctx, admin)
	}

	schema := schemaPrefix + randomHex(6)
	ident := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+ident); err != nil {
		return fmt.Errorf("creating schema: %w", err)
	}
	defer func() {
		dctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = admin.Exec(dctx, "DROP SCHEMA "+ident+" CASCADE")
	}()

	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return err
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := db.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool, migrations.FS); err != nil {
		return fmt.Errorf("migrating: %w", err)
	}
	st := store.New(pool)
	password := os.Getenv("E2E_ADMIN_PASSWORD")
	if password == "" {
		return errors.New("E2E_ADMIN_PASSWORD is not set (playwright.config.js sets it)")
	}
	if _, err := seed.Run(ctx, st, password, false, log); err != nil {
		return fmt.Errorf("seeding: %w", err)
	}

	mailDir := os.Getenv("E2E_MAIL_DIR")
	if mailDir == "" {
		mailDir = filepath.Join("e2e", ".mail")
	}
	_ = os.RemoveAll(mailDir)
	if err := os.MkdirAll(mailDir, 0o755); err != nil {
		return err
	}

	secret := randomHex(32)
	base := "http://" + *addr
	deps := handlers.Deps{
		Config: config.Config{
			AppEnv: config.EnvDevelopment, JWTSecret: secret, ProxyTimeout: 10 * time.Second,
			ProxyAllowPrivate: true, PublicBaseURL: base,
		},
		Log:   log,
		Store: st,
		Auth:  auth.New(secret, st, false),
		// Every test signs in from 127.0.0.1; the real limit would block the suite.
		LoginLimiter: auth.NewLimiter(1000),
		Samples:      seed.Samples,
		Tunnel:       tunnel.New(tunnel.Ngrok, log),
		Mailer:       fileMailer{dir: mailDir},
	}
	srv := &http.Server{Addr: *addr, Handler: handlers.NewRouter(deps), ReadHeaderTimeout: 10 * time.Second}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	fmt.Println("e2eserver listening on", base, "schema", schema)

	select {
	case <-ctx.Done():
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}

var validSchema = regexp.MustCompile(`^` + schemaPrefix + `[0-9a-f]+$`)

// dropAll drops the schemas earlier runs left behind. Only names this command creates match.
func dropAll(ctx context.Context, admin *pgxpool.Pool) error {
	rows, err := admin.Query(ctx, `SELECT nspname FROM pg_namespace WHERE nspname LIKE 'test\_e2e\_%'`)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, n := range names {
		if !validSchema.MatchString(n) {
			continue
		}
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{n}.Sanitize()+" CASCADE"); err != nil {
			return fmt.Errorf("dropping %s: %w", n, err)
		}
	}
	fmt.Printf("e2eserver: dropped %d test schema(s)\n", len(names))
	return nil
}

// fileMailer writes each email to <dir>/<recipient>.txt, where the tests read the reset link.
type fileMailer struct{ dir string }

func (f fileMailer) Send(_ context.Context, m mail.Message) error {
	name := strings.NewReplacer("@", "_at_", "/", "_", "\\", "_").Replace(strings.ToLower(m.To)) + ".txt"
	return os.WriteFile(filepath.Join(f.dir, name), []byte("Subject: "+m.Subject+"\n\n"+m.Text), 0o600)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
