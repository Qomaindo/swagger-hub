package seed_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"strings"
	"testing"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/importer"
	"swagger-hub/internal/store"
	"swagger-hub/internal/testutil"
	"swagger-hub/seed"
)

var wantEndpoints = map[string]int{
	"core-payment.postman.json": 14,
	"user-auth.postman.json":    10,
	"inventory.openapi.json":    8,
}

// The samples are what new users import first, so they must parse cleanly.
func TestSamplesParseWithoutWarnings(t *testing.T) {
	entries, err := fs.ReadDir(seed.Samples, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(wantEndpoints) {
		t.Errorf("sample files = %d, want %d", len(entries), len(wantEndpoints))
	}
	for name, want := range wantEndpoints {
		raw, err := fs.ReadFile(seed.Samples, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		res, err := importer.Parse(raw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(res.Endpoints) != want || len(res.Warnings) != 0 {
			t.Errorf("%s: %d endpoints (want %d), warnings %v", name, len(res.Endpoints), want, res.Warnings)
		}
		if res.EnvSeed.BaseURL != "https://httpbin.org/anything" {
			t.Errorf("%s: base url %q", name, res.EnvSeed.BaseURL)
		}
		for _, ep := range res.Endpoints {
			if ep.Summary == "" || len(ep.Responses) == 0 {
				t.Errorf("%s: %s %s lacks a summary or responses", name, ep.Method, ep.Path)
			}
		}
	}
}

func TestRunSeedsEmptyDatabaseOnce(t *testing.T) {
	st := store.New(testutil.NewTestDB(t))
	ctx := context.Background()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))

	seeded, err := seed.Run(ctx, st, "", false, log)
	if err != nil || !seeded {
		t.Fatalf("first run = %v %v", seeded, err)
	}
	if !strings.Contains(logs.String(), "SEED_ADMIN_PASSWORD is not set") {
		t.Error("missing warning about the fallback password")
	}

	users, _ := st.ListUsers(ctx)
	roles := map[string]string{}
	for _, u := range users {
		roles[u.Email] = u.Role
		if !auth.CheckPassword(u.PasswordHash, seed.FallbackPassword) {
			t.Errorf("%s does not use the fallback password", u.Email)
		}
	}
	if len(users) != 3 || roles[seed.AdminEmail] != store.RoleAdmin || roles[seed.DeveloperEmail] != store.RoleDeveloper ||
		roles[seed.ViewerEmail] != store.RoleViewer {
		t.Errorf("users = %v", roles)
	}

	projects, _ := st.ListProjects(ctx, store.ProjectFilter{Access: store.Access{All: true}})
	if len(projects) != 3 {
		t.Fatalf("projects = %d", len(projects))
	}
	byName := map[string]store.ProjectSummary{}
	for _, p := range projects {
		byName[p.Name] = p
	}
	for name, want := range map[string]int{"Core Payment API": 14, "User Auth Service": 10, "Inventory Service": 8} {
		if byName[name].EndpointCount != want || byName[name].EnvCount != 3 {
			t.Errorf("%s: %d endpoints, %d envs", name, byName[name].EndpointCount, byName[name].EnvCount)
		}
	}
	if byName["User Auth Service"].CreatedByName != "Dana Kim" {
		t.Errorf("auth service importer = %q", byName["User Auth Service"].CreatedByName)
	}

	// Demo access: the developer edits and the viewer reads every sample project.
	ids := map[string]int64{}
	for _, u := range users {
		ids[u.Email] = u.ID
	}
	for email, want := range map[string]string{seed.DeveloperEmail: store.ProjectRoleEditor, seed.ViewerEmail: store.ProjectRoleViewer} {
		mine, _ := st.ListProjects(ctx, store.ProjectFilter{Access: store.Access{UserID: ids[email]}})
		if len(mine) != 3 {
			t.Errorf("%s sees %d projects", email, len(mine))
		}
		for _, p := range mine {
			if p.MyRole != want {
				t.Errorf("%s on %s = %q, want %q", email, p.Name, p.MyRole, want)
			}
		}
	}

	for _, p := range projects {
		envs, _ := st.ListEnvs(ctx, p.ID)
		dev, staging, prod := envs[0], envs[1], envs[2]
		if !dev.IsActive || dev.BaseURL != "https://httpbin.org/anything" {
			t.Errorf("%s development = %+v", p.Name, dev)
		}
		hasToken := false
		for _, v := range dev.Variables {
			if v.Key == "token" && v.Secret && v.Value != "" {
				hasToken = true
			}
		}
		if !hasToken || len(dev.DefaultHeaders) != 1 || dev.DefaultHeaders[0].Key != "Accept" {
			t.Errorf("%s development vars/headers = %+v / %+v", p.Name, dev.Variables, dev.DefaultHeaders)
		}
		if !strings.HasPrefix(staging.BaseURL, "https://") || !strings.Contains(staging.BaseURL, "staging") ||
			!strings.HasPrefix(prod.BaseURL, "https://") || staging.IsActive || prod.IsActive {
			t.Errorf("%s staging/prod = %q / %q", p.Name, staging.BaseURL, prod.BaseURL)
		}
	}
	// The payment collection's own token value wins over the seed default.
	payEnvs, _ := st.ListEnvs(ctx, byName["Core Payment API"].ID)
	for _, v := range payEnvs[0].Variables {
		if v.Key == "token" && v.Value != "demo-payment-token" {
			t.Errorf("collection token overwritten: %q", v.Value)
		}
	}

	if imports, _ := st.ListRecentImports(ctx, store.Access{All: true}, 10); len(imports) != 3 {
		t.Errorf("imports = %d", len(imports))
	}

	again, err := seed.Run(ctx, st, "", false, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil || again {
		t.Errorf("second run = %v %v, want no-op", again, err)
	}
	if projects, _ := st.ListProjects(ctx, store.ProjectFilter{Access: store.Access{All: true}}); len(projects) != 3 {
		t.Errorf("second run changed projects: %d", len(projects))
	}
}

func TestRunWithCustomAndInvalidPassword(t *testing.T) {
	ctx := context.Background()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	st := store.New(testutil.NewTestDB(t))
	if _, err := seed.Run(ctx, st, "short", false, quiet); err == nil {
		t.Fatal("a too-short SEED_ADMIN_PASSWORD should fail")
	}
	if n, _ := st.CountUsers(ctx); n != 0 {
		t.Errorf("failed seed left %d users", n)
	}

	if _, err := seed.Run(ctx, st, "", true, quiet); !errors.Is(err, seed.ErrNoSeedPassword) {
		t.Fatalf("production without SEED_ADMIN_PASSWORD: err = %v", err)
	}
	if n, _ := st.CountUsers(ctx); n != 0 {
		t.Errorf("refused seed left %d users", n)
	}

	if _, err := seed.Run(ctx, st, "my-own-admin-pass", true, quiet); err != nil {
		t.Fatal(err)
	}
	admin, _ := st.GetUserByEmail(ctx, seed.AdminEmail)
	if !auth.CheckPassword(admin.PasswordHash, "my-own-admin-pass") {
		t.Error("SEED_ADMIN_PASSWORD not used")
	}
}
