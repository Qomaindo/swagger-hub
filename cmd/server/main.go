// Command server runs Swagger Hub: HTML pages, static assets and the JSON API on one port.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/config"
	"swagger-hub/internal/db"
	"swagger-hub/internal/handlers"
	"swagger-hub/internal/store"
	"swagger-hub/internal/tunnel"
	"swagger-hub/migrations"
	"swagger-hub/seed"
)

const shutdownTimeout = 10 * time.Second

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log) // httpx.FromErr and auth log through the default logger
	if err := run(log); err != nil {
		log.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	migrateOnly := flag.Bool("migrate", false, "apply database migrations and exit")
	seedOnly := flag.Bool("seed", false, "apply migrations, seed demo data if the database has no users, and exit")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	applied, err := db.Migrate(ctx, pool, migrations.FS)
	if err != nil {
		return err
	}
	if len(applied) > 0 {
		log.Info("migrations applied", "versions", applied)
	} else {
		log.Info("database schema up to date")
	}
	if *migrateOnly {
		return nil
	}

	st := store.New(pool)
	seeded, err := seed.Run(ctx, st, cfg.SeedAdminPassword, cfg.IsProduction(), log)
	if err != nil {
		return fmt.Errorf("seeding demo data: %w", err)
	}
	if *seedOnly {
		if !seeded {
			log.Info("database already has users; nothing seeded")
		}
		return nil
	}

	// ngrok tunnel: serves only shared response links, never the app.
	tun := tunnel.New(tunnel.Ngrok, log)
	deps := handlers.Deps{
		Config:       cfg,
		Log:          log,
		Store:        st,
		Auth:         auth.New(cfg.JWTSecret, st, cfg.IsProduction()),
		LoginLimiter: auth.NewLimiter(5),
		Samples:      seed.Samples,
		Tunnel:       tun,
	}
	router := handlers.NewRouter(deps)
	go handlers.StartPlugins(ctx, deps)
	defer tun.Disconnect()

	srv := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		// Write timeout must outlast the Try-It-Out proxy timeout.
		WriteTimeout: cfg.ProxyTimeout + 15*time.Second,
		IdleTimeout:  2 * time.Minute,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", "http://localhost"+cfg.Addr(), "env", cfg.AppEnv)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("listen: %w", err)
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}
