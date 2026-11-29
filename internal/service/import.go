// Package service holds operations that span several store calls in one transaction.
package service

import (
	"bytes"
	"context"
	"strings"

	"swagger-hub/internal/changelog"
	"swagger-hub/internal/importer"
	"swagger-hub/internal/model"
	"swagger-hub/internal/store"
)

// DefaultEnvNames are created, in order, for every new project. The first one is active.
var DefaultEnvNames = []string{"Development", "Staging", "Production"}

// ImportInput is one import request. ProjectID 0 creates a new project; otherwise the
// project is updated in place. Empty Name/Version/Description fall back to the document's info.
type ImportInput struct {
	Raw         []byte
	Name        string
	Version     string
	Description string
	ProjectID   int64
	UserID      int64
	// KeepEdits, on a re-import, keeps endpoints edited or added in Swagger Hub instead of
	// replacing them with the file's version (see keepEdited).
	KeepEdits bool
}

// ImportResult describes what an import did.
type ImportResult struct {
	ProjectID     int64    `json:"id"`
	Slug          string   `json:"slug"`
	Created       bool     `json:"created"`
	EndpointCount int      `json:"endpoint_count"`
	KeptEdits     int      `json:"kept_edits"` // edited endpoints kept by a re-import
	Warnings      []string `json:"warnings"`
	// Changes counts what this import changed (all endpoints are "added" for a new project).
	Changes *changelog.Summary `json:"changes,omitempty"`
}

// Importer parses documents and stores them as projects.
type Importer struct {
	store *store.Store
}

// NewImporter returns an Importer backed by st.
func NewImporter(st *store.Store) *Importer { return &Importer{store: st} }

// Import parses the document and creates or updates a project in a single transaction, so a
// failure leaves the previous endpoints and environments untouched.
func (im *Importer) Import(ctx context.Context, in ImportInput) (*ImportResult, error) {
	res, err := importer.Parse(in.Raw)
	if err != nil {
		return nil, err
	}
	raw := bytes.TrimPrefix(in.Raw, []byte("\xef\xbb\xbf")) // json columns reject a BOM
	var by *int64
	if in.UserID > 0 {
		by = &in.UserID
	}

	out := &ImportResult{EndpointCount: len(res.Endpoints), Warnings: res.Warnings, Created: in.ProjectID == 0}
	err = im.store.WithTx(ctx, func(tx *store.Store) error {
		eps := res.Endpoints
		var before []model.Endpoint
		if in.ProjectID != 0 {
			existing, err := tx.ListEndpoints(ctx, in.ProjectID)
			if err != nil {
				return err
			}
			before = existing
			if in.KeepEdits {
				eps, out.KeptEdits = keepEdited(existing, res.Endpoints)
				out.EndpointCount = len(eps)
			}
		}

		var p *store.Project
		var err error
		if in.ProjectID == 0 {
			p, err = createProject(ctx, tx, in, res, raw, by)
		} else {
			p, err = updateProject(ctx, tx, in, res, raw, len(eps))
		}
		if err != nil {
			return err
		}
		if in.ProjectID == 0 && by != nil {
			// The creator can see and edit what they imported; an admin adds everyone else.
			if err := tx.AddMember(ctx, p.ID, *by, store.ProjectRoleEditor, *by); err != nil {
				return err
			}
		}
		if err := tx.ReplaceEndpoints(ctx, p.ID, eps); err != nil {
			return err
		}
		cl := changelog.Initial(len(eps))
		if in.ProjectID != 0 {
			cl = changelog.Diff(before, eps)
		}
		out.Changes = &cl.Summary
		if _, err := tx.CreateImport(ctx, store.Import{
			ProjectID: p.ID, Version: p.Version, SourceFormat: string(res.Format),
			EndpointCount: len(eps), ImportedBy: by, Changes: &cl,
		}); err != nil {
			return err
		}
		out.ProjectID, out.Slug = p.ID, p.Slug
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func createProject(ctx context.Context, tx *store.Store, in ImportInput, res *importer.Result, raw []byte, by *int64) (*store.Project, error) {
	name := firstNonEmpty(in.Name, res.Title, "Untitled API")
	slug, err := tx.UniqueSlug(ctx, name)
	if err != nil {
		return nil, err
	}
	p, err := tx.CreateProject(ctx, store.NewProject{
		Name:          name,
		Slug:          slug,
		Description:   firstNonEmpty(in.Description, res.Description),
		Version:       firstNonEmpty(in.Version, res.Version),
		SourceFormat:  string(res.Format),
		RawJSON:       raw,
		SpecJSON:      res.Spec,
		EndpointCount: len(res.Endpoints),
		CreatedBy:     by,
	})
	if err != nil {
		return nil, err
	}

	for i, envName := range DefaultEnvNames {
		env := store.Environment{ProjectID: p.ID, Name: envName, IsActive: i == 0}
		if i == 0 {
			env.BaseURL = res.EnvSeed.BaseURL
			env.Variables = res.EnvSeed.Vars
		}
		if _, err := tx.CreateEnv(ctx, env); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func updateProject(ctx context.Context, tx *store.Store, in ImportInput, res *importer.Result, raw []byte, endpointCount int) (*store.Project, error) {
	existing, err := tx.GetProject(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}

	meta := store.ProjectMetaUpdate{}
	if v := strings.TrimSpace(in.Name); v != "" {
		meta.Name = &v
	}
	if v := strings.TrimSpace(in.Description); v != "" {
		meta.Description = &v
	}
	if meta.Name != nil || meta.Description != nil {
		if _, err := tx.UpdateProjectMeta(ctx, existing.ID, meta); err != nil {
			return nil, err
		}
	}
	if err := tx.ReplaceProjectSpec(ctx, existing.ID, store.SpecUpdate{
		Version:       firstNonEmpty(in.Version, res.Version, existing.Version),
		SourceFormat:  string(res.Format),
		RawJSON:       raw,
		SpecJSON:      res.Spec,
		EndpointCount: endpointCount,
	}); err != nil {
		return nil, err
	}

	// Keep every environment's edited values; only add variables the document introduces.
	envs, err := tx.ListEnvs(ctx, existing.ID)
	if err != nil {
		return nil, err
	}
	for _, e := range envs {
		if _, err := tx.MergeVariables(ctx, existing.ID, e.ID, res.EnvSeed.Vars); err != nil {
			return nil, err
		}
	}
	if dev := developmentEnv(envs); dev != nil && res.EnvSeed.BaseURL != "" {
		if err := tx.SetBaseURLIfEmpty(ctx, existing.ID, dev.ID, res.EnvSeed.BaseURL); err != nil {
			return nil, err
		}
	}
	if len(envs) == 0 {
		// A project always keeps at least one environment, but be safe if one was removed directly.
		if _, err := tx.CreateEnv(ctx, store.Environment{ProjectID: existing.ID, Name: DefaultEnvNames[0],
			BaseURL: res.EnvSeed.BaseURL, Variables: res.EnvSeed.Vars, IsActive: true}); err != nil {
			return nil, err
		}
	}
	return tx.GetProject(ctx, existing.ID)
}

// developmentEnv finds the environment named Development, falling back to the first one.
func developmentEnv(envs []store.Environment) *store.Environment {
	for i := range envs {
		if strings.EqualFold(envs[i].Name, DefaultEnvNames[0]) {
			return &envs[i]
		}
	}
	if len(envs) > 0 {
		return &envs[0]
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// VariableKeys lists variable names (used by the preview, which must not echo secret values).
func VariableKeys(vars []model.Variable) []string {
	keys := make([]string, 0, len(vars))
	for _, v := range vars {
		keys = append(keys, v.Key)
	}
	return keys
}
