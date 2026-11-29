// Package seed fills an empty database with demo users and three sample projects, and embeds
// the sample documents that the app also offers as downloads.
package seed

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/model"
	"swagger-hub/internal/service"
	"swagger-hub/internal/store"
)

//go:embed samples/*.json
var embedded embed.FS

// Samples holds the sample documents at their file names (e.g. "core-payment.postman.json").
var Samples, _ = fs.Sub(embedded, "samples")

// FallbackPassword is used for the seeded accounts when SEED_ADMIN_PASSWORD is empty.
// It is documented in README.md and must be changed after the first login.
const FallbackPassword = "admin12345"

// Seeded account emails.
const (
	AdminEmail     = "admin@swaggerhub.local"
	DeveloperEmail = "dev@swaggerhub.local"
	ViewerEmail    = "viewer@swaggerhub.local"
)

type sampleProject struct {
	file       string
	importedBy string // email
	stagingURL string
	prodURL    string
}

var sampleProjects = []sampleProject{
	{"core-payment.postman.json", AdminEmail, "https://payments-staging.example.com", "https://payments.example.com"},
	{"user-auth.postman.json", DeveloperEmail, "https://auth-staging.example.com", "https://auth.example.com"},
	{"inventory.openapi.json", AdminEmail, "https://inventory-staging.example.com", "https://inventory.example.com"},
}

// ErrNoSeedPassword is returned in production when the database is empty and
// SEED_ADMIN_PASSWORD is not set, so a public server never starts with a known password.
var ErrNoSeedPassword = errors.New("SEED_ADMIN_PASSWORD must be set to seed a production database")

// Run seeds the database only when it has no users. It returns whether anything was seeded.
// Everything happens in one transaction, so a failure leaves the database empty.
func Run(ctx context.Context, st *store.Store, adminPassword string, production bool, log *slog.Logger) (bool, error) {
	n, err := st.CountUsers(ctx)
	if err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}

	password := adminPassword
	if password == "" {
		if production {
			return false, ErrNoSeedPassword
		}
		password = FallbackPassword
		log.Warn("SEED_ADMIN_PASSWORD is not set; the seeded accounts use the default password from README.md. Change it after logging in.")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return false, fmt.Errorf("SEED_ADMIN_PASSWORD: %w", err)
	}

	err = st.WithTx(ctx, func(tx *store.Store) error {
		users := map[string]int64{}
		for _, u := range []store.User{
			{Name: "Alex Mercer", Email: AdminEmail, Role: store.RoleAdmin},
			{Name: "Dana Kim", Email: DeveloperEmail, Role: store.RoleDeveloper},
			{Name: "Victor Ruiz", Email: ViewerEmail, Role: store.RoleViewer},
		} {
			u.PasswordHash = hash
			created, err := tx.CreateUser(ctx, u)
			if err != nil {
				return fmt.Errorf("seeding user %s: %w", u.Email, err)
			}
			users[u.Email] = created.ID
		}

		importer := service.NewImporter(tx)
		for _, sp := range sampleProjects {
			raw, err := fs.ReadFile(Samples, sp.file)
			if err != nil {
				return err
			}
			res, err := importer.Import(ctx, service.ImportInput{Raw: raw, UserID: users[sp.importedBy]})
			if err != nil {
				return fmt.Errorf("seeding %s: %w", sp.file, err)
			}
			if err := setUpEnvironments(ctx, tx, res.ProjectID, sp); err != nil {
				return fmt.Errorf("seeding environments for %s: %w", sp.file, err)
			}
			// Demo access: the developer edits and the viewer reads every sample project. The importer
			// is already an editor and admins need no membership.
			for email, role := range map[string]string{DeveloperEmail: store.ProjectRoleEditor, ViewerEmail: store.ProjectRoleViewer} {
				if email == sp.importedBy {
					continue
				}
				if err := tx.AddMember(ctx, res.ProjectID, users[email], role, users[AdminEmail]); err != nil {
					return fmt.Errorf("seeding members for %s: %w", sp.file, err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	log.Info("seeded demo data", "users", 3, "projects", len(sampleProjects))
	return true, nil
}

// setUpEnvironments gives Staging/Production placeholder URLs and makes Development ready for
// Try It Out: a token variable (secret) and an Accept header.
func setUpEnvironments(ctx context.Context, tx *store.Store, projectID int64, sp sampleProject) error {
	envs, err := tx.ListEnvs(ctx, projectID)
	if err != nil {
		return err
	}
	for _, e := range envs {
		switch strings.ToLower(e.Name) {
		case "development":
			if _, err := tx.MergeVariables(ctx, projectID, e.ID, []model.Variable{
				{Key: "token", Value: "demo-token", Secret: true},
			}); err != nil {
				return err
			}
			e, err := tx.GetEnv(ctx, projectID, e.ID)
			if err != nil {
				return err
			}
			e.DefaultHeaders = []model.HeaderKV{{Key: "Accept", Value: "application/json", Enabled: true}}
			if _, err := tx.UpdateEnv(ctx, *e); err != nil {
				return err
			}
		case "staging":
			e.BaseURL = sp.stagingURL
			if _, err := tx.UpdateEnv(ctx, e); err != nil {
				return err
			}
		case "production":
			e.BaseURL = sp.prodURL
			if _, err := tx.UpdateEnv(ctx, e); err != nil {
				return err
			}
		}
	}
	return nil
}
