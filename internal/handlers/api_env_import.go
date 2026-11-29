package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/httpx"
	"swagger-hub/internal/importer"
	"swagger-hub/internal/model"
	"swagger-hub/internal/store"
)

type envImportRequest struct {
	Raw     string `json:"raw"`      // the Postman environment file's text
	Preview bool   `json:"preview"`  // only parse and summarize; nothing is saved
	Mode    string `json:"mode"`     // "create" (default) or "merge"
	EnvName string `json:"env_name"` // create: the new environment's name (defaults to the file's)
	EnvID   int64  `json:"env_id"`   // merge: the environment to merge into
}

type envImportResponse struct {
	File        *importer.EnvFile  `json:"file"`                  // secret values masked
	Environment *store.Environment `json:"environment,omitempty"` // absent for a preview
	Added       int                `json:"added"`
	Updated     int                `json:"updated"`
	Kept        int                `json:"kept"` // file had an empty value; the stored one was kept
}

// POST /projects/:id/environments/import creates an environment from a Postman export or merges
// the file into an existing one. An empty value in the file never erases a stored one, since
// Postman exports often leave secrets empty.
func (a *API) importEnv(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	var req envImportRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	if strings.TrimSpace(req.Raw) == "" {
		httpx.Validation(c, httpx.FieldErrors{"raw": "Choose a Postman environment file."})
		return
	}
	mode := req.Mode
	if mode == "" {
		mode = "create"
	}
	if mode != "create" && mode != "merge" {
		httpx.Validation(c, httpx.FieldErrors{"mode": "Choose create or merge."})
		return
	}

	ctx := c.Request.Context()
	if _, err := a.store.GetProject(ctx, id); err != nil {
		httpx.FromErr(c, err)
		return
	}
	file, err := importer.ParseEnvironment([]byte(req.Raw))
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	file.Variables = usableVariables(file)
	if len(file.Variables) > maxVariables {
		httpx.Validation(c, httpx.FieldErrors{"raw": fmt.Sprintf("The file has %d variables; at most %d are allowed.", len(file.Variables), maxVariables)})
		return
	}
	if file.BaseURL != "" && len(file.BaseURL) > maxBaseURLLen {
		file.Warnings = append(file.Warnings, "The base URL is too long to use; set it by hand.")
		file.BaseURL = ""
	}

	if req.Preview {
		c.JSON(http.StatusOK, envImportResponse{File: maskedFile(file), Added: len(file.Variables)})
		return
	}
	if mode == "create" {
		a.importEnvCreate(c, id, req, file)
		return
	}
	a.importEnvMerge(c, id, req, file)
}

func (a *API) importEnvCreate(c *gin.Context, projectID int64, req envImportRequest, file *importer.EnvFile) {
	ctx := c.Request.Context()
	name := strings.TrimSpace(req.EnvName)
	if name == "" {
		name = file.Name
	}
	if name == "" {
		name = "Imported"
	}
	if utf8.RuneCountInString(name) > maxEnvName && strings.TrimSpace(req.EnvName) == "" {
		name = string([]rune(name)[:maxEnvName]) // a long name from the file is shortened, not rejected
	}
	fields := httpx.FieldErrors{}
	checkEnvName(fields, name)
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}
	existing, err := a.store.ListEnvs(ctx, projectID)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	if len(existing) >= maxEnvironment {
		httpx.Validation(c, httpx.FieldErrors{"env_name": fmt.Sprintf("A project can have at most %d environments.", maxEnvironment)})
		return
	}
	created, err := a.store.CreateEnv(ctx, store.Environment{
		ProjectID: projectID, Name: name, BaseURL: file.BaseURL, Variables: file.Variables,
	})
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	_ = a.store.TouchProject(ctx, projectID)
	a.record(c, projectID, actEnvImported, created.Name, map[string]any{"mode": "create", "added": len(file.Variables)})
	env := maskEnv(*created, true)
	c.JSON(http.StatusCreated, envImportResponse{File: maskedFile(file), Environment: &env, Added: len(file.Variables)})
}

func (a *API) importEnvMerge(c *gin.Context, projectID int64, req envImportRequest, file *importer.EnvFile) {
	ctx := c.Request.Context()
	if req.EnvID <= 0 {
		httpx.Validation(c, httpx.FieldErrors{"env_id": "Choose the environment to merge into."})
		return
	}
	var resp envImportResponse
	err := a.store.WithTx(ctx, func(tx *store.Store) error {
		current, err := tx.GetEnv(ctx, projectID, req.EnvID)
		if err != nil {
			return err
		}
		vars, added, updated, kept := mergeEnvVariables(current.Variables, file.Variables)
		if len(vars) > maxVariables {
			return errTooManyVariables
		}
		baseURL := current.BaseURL
		if file.BaseURL != "" {
			baseURL = file.BaseURL
		}
		saved, err := tx.UpdateEnv(ctx, store.Environment{
			ID: current.ID, ProjectID: projectID, Name: current.Name, BaseURL: baseURL,
			Variables: vars, DefaultHeaders: current.DefaultHeaders, Auth: current.Auth,
		})
		if err != nil {
			return err
		}
		env := maskEnv(*saved, true)
		resp = envImportResponse{File: maskedFile(file), Environment: &env, Added: added, Updated: updated, Kept: kept}
		return nil
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpx.Validation(c, httpx.FieldErrors{"env_id": "Choose an environment of this project."})
	case errors.Is(err, errTooManyVariables):
		httpx.Validation(c, httpx.FieldErrors{"raw": fmt.Sprintf("Merging would leave more than %d variables.", maxVariables)})
	case err != nil:
		httpx.FromErr(c, err)
	default:
		_ = a.store.TouchProject(ctx, projectID)
		a.record(c, projectID, actEnvImported, resp.Environment.Name, map[string]any{
			"mode": "merge", "added": resp.Added, "updated": resp.Updated, "kept": resp.Kept,
		})
		c.JSON(http.StatusOK, resp)
	}
}

var errTooManyVariables = errors.New("too many variables")

// usableVariables drops variables the environment editor would reject (invalid names, values
// that are too long) and records a warning for each kind.
func usableVariables(file *importer.EnvFile) []model.Variable {
	out := make([]model.Variable, 0, len(file.Variables))
	var badKey, tooLong []string
	for _, v := range file.Variables {
		switch {
		case len(v.Key) > maxKeyLen || !varKeyRe.MatchString(v.Key):
			badKey = append(badKey, v.Key)
		case len(v.Value) > maxValueLen:
			tooLong = append(tooLong, v.Key)
		default:
			out = append(out, v)
		}
	}
	if len(badKey) > 0 {
		file.Warnings = append(file.Warnings, "Skipped variables whose names use characters other than letters, digits, _ . - or $: "+shortList(badKey)+".")
	}
	if len(tooLong) > 0 {
		file.Warnings = append(file.Warnings, "Skipped variables with values longer than 10,000 characters: "+shortList(tooLong)+".")
	}
	return out
}

func shortList(keys []string) string {
	if len(keys) > 5 {
		return strings.Join(keys[:5], ", ") + fmt.Sprintf(" and %d more", len(keys)-5)
	}
	return strings.Join(keys, ", ")
}

// mergeEnvVariables applies incoming onto existing, keeping existing order and appending new keys.
// A key becomes secret if either side marks it secret.
func mergeEnvVariables(existing, incoming []model.Variable) (out []model.Variable, added, updated, kept int) {
	index := make(map[string]int, len(existing))
	out = make([]model.Variable, len(existing), len(existing)+len(incoming))
	copy(out, existing)
	for i, v := range out {
		index[v.Key] = i
	}
	for _, v := range incoming {
		i, ok := index[v.Key]
		if !ok {
			index[v.Key] = len(out)
			out = append(out, v)
			added++
			continue
		}
		cur := out[i]
		secret := cur.Secret || v.Secret
		switch {
		case v.Value == "" && cur.Value != "":
			kept++
		case v.Value != cur.Value:
			cur.Value = v.Value
			updated++
		}
		cur.Secret = secret
		out[i] = cur
	}
	return out, added, updated, kept
}

// maskedFile copies the parsed file with secret values hidden, for responses.
func maskedFile(f *importer.EnvFile) *importer.EnvFile {
	cp := *f
	cp.Variables = make([]model.Variable, len(f.Variables))
	for i, v := range f.Variables {
		if v.Secret && v.Value != "" {
			v.Value = SecretMask
		}
		cp.Variables[i] = v
	}
	return &cp
}
