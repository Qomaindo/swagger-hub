package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/httpx"
	"swagger-hub/internal/model"
	"swagger-hub/internal/store"
)

// SecretMask replaces secret values in API responses. Sending it back unchanged in a PUT keeps
// the stored value, so the UI never needs to know a secret to save other edits.
const SecretMask = "••••••••"

const (
	maxVariables   = 200
	maxHeaders     = 50
	maxKeyLen      = 100
	maxValueLen    = 10000
	maxBaseURLLen  = 500
	maxEnvironment = 20
)

var (
	varKeyRe    = regexp.MustCompile(`^[A-Za-z0-9_.\-$]+$`)
	headerKeyRe = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")
)

func envID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("envId"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Not found.", nil)
		return 0, false
	}
	return id, true
}

func maskEnv(e store.Environment, reveal bool) store.Environment {
	if reveal {
		return e
	}
	vars := make([]model.Variable, len(e.Variables))
	for i, v := range e.Variables {
		if v.Secret && v.Value != "" {
			v.Value = SecretMask
		}
		vars[i] = v
	}
	e.Variables = vars
	return e
}

// GET /projects/:id/environments?reveal=1. Revealing secrets needs the editor role.
func (a *API) listEnvs(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	reveal := c.Query("reveal") == "1"
	if reveal && projectRoleOf(c) != store.ProjectRoleEditor {
		httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "Only project editors can reveal secrets.", nil)
		return
	}
	ctx := c.Request.Context()
	if _, err := a.store.GetProject(ctx, id); err != nil {
		httpx.FromErr(c, err)
		return
	}
	envs, err := a.store.ListEnvs(ctx, id)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	out := make([]store.Environment, len(envs))
	for i, e := range envs {
		out[i] = maskEnv(e, reveal)
	}
	c.JSON(http.StatusOK, out)
}

type envCreate struct {
	Name      string `json:"env_name"`
	BaseURL   string `json:"base_url"`
	CloneFrom int64  `json:"clone_from"`
}

// POST /projects/:id/environments, optionally copying variables and headers.
func (a *API) createEnv(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	var req envCreate
	if !httpx.BindJSON(c, &req) {
		return
	}
	fields := httpx.FieldErrors{}
	checkEnvName(fields, req.Name)
	checkBaseURL(fields, req.BaseURL)
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	ctx := c.Request.Context()
	if _, err := a.store.GetProject(ctx, id); err != nil {
		httpx.FromErr(c, err)
		return
	}
	existing, err := a.store.ListEnvs(ctx, id)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	if len(existing) >= maxEnvironment {
		httpx.Validation(c, httpx.FieldErrors{"env_name": fmt.Sprintf("A project can have at most %d environments.", maxEnvironment)})
		return
	}

	env := store.Environment{ProjectID: id, Name: req.Name, BaseURL: req.BaseURL}
	if req.CloneFrom != 0 {
		src, err := a.store.GetEnv(ctx, id, req.CloneFrom)
		if errors.Is(err, store.ErrNotFound) {
			httpx.Validation(c, httpx.FieldErrors{"clone_from": "Choose an environment of this project."})
			return
		}
		if err != nil {
			httpx.FromErr(c, err)
			return
		}
		env.Variables, env.DefaultHeaders, env.Auth = src.Variables, src.DefaultHeaders, src.Auth
		if strings.TrimSpace(env.BaseURL) == "" {
			env.BaseURL = src.BaseURL
		}
	}
	created, err := a.store.CreateEnv(ctx, env)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	_ = a.store.TouchProject(ctx, id)
	a.record(c, id, actEnvCreated, created.Name, nil)
	c.JSON(http.StatusCreated, maskEnv(*created, true))
}

type envUpdate struct {
	Name           string           `json:"env_name"`
	BaseURL        string           `json:"base_url"`
	Variables      []model.Variable `json:"variables"`
	DefaultHeaders []model.HeaderKV `json:"default_headers"`
	// Auth is the login helper; null or a zero endpoint_id removes it.
	Auth *store.EnvAuth `json:"auth"`
}

var tokenPathRe = regexp.MustCompile(`^[A-Za-z0-9_\-$]+(\.[A-Za-z0-9_\-$]+|\[[0-9]+\])*$`)

// checkEnvAuth validates the login helper: an endpoint of this project, a token path such as
// data.access_token or items[0].token, and the variable that receives the token.
func (a *API) checkEnvAuth(c *gin.Context, f httpx.FieldErrors, projectID int64, in *store.EnvAuth) (*store.EnvAuth, error) {
	if in == nil || in.EndpointID <= 0 {
		return nil, nil
	}
	out := &store.EnvAuth{EndpointID: in.EndpointID, TokenPath: strings.TrimSpace(in.TokenPath), Variable: strings.TrimSpace(in.Variable)}
	if _, err := a.store.GetEndpoint(c.Request.Context(), projectID, in.EndpointID); errors.Is(err, store.ErrNotFound) {
		f.Add("auth.endpoint_id", "Choose an endpoint of this project.")
	} else if err != nil {
		return nil, err
	}
	if len(out.TokenPath) > 200 || !tokenPathRe.MatchString(out.TokenPath) {
		f.Add("auth.token_path", "Use a path such as access_token, data.token or items[0].token.")
	}
	if out.Variable == "" || len(out.Variable) > maxKeyLen || !varKeyRe.MatchString(out.Variable) {
		f.Add("auth.variable", "Use a variable name such as token (letters, digits, _ . - $).")
	}
	return out, nil
}

// PUT /projects/:id/environments/:envId replaces the whole environment. A secret sent back as
// SecretMask keeps its stored value.
func (a *API) updateEnv(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	eid, ok := envID(c)
	if !ok {
		return
	}
	var req envUpdate
	if !httpx.BindJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	current, err := a.store.GetEnv(ctx, id, eid)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}

	fields := httpx.FieldErrors{}
	checkEnvName(fields, req.Name)
	checkBaseURL(fields, req.BaseURL)
	vars := checkVariables(fields, req.Variables, current.Variables)
	headers := checkHeaders(fields, req.DefaultHeaders)
	envAuth, err := a.checkEnvAuth(c, fields, id, req.Auth)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	updated, err := a.store.UpdateEnv(ctx, store.Environment{
		ID: eid, ProjectID: id, Name: req.Name, BaseURL: req.BaseURL, Variables: vars, DefaultHeaders: headers,
		Auth: envAuth,
	})
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	_ = a.store.TouchProject(ctx, id)
	details := map[string]any{}
	if current.Name != updated.Name {
		details["was"] = current.Name
	}
	a.record(c, id, actEnvUpdated, updated.Name, details)
	c.JSON(http.StatusOK, maskEnv(*updated, false))
}

// DELETE /projects/:id/environments/:envId. The last environment cannot be deleted.
func (a *API) deleteEnv(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	eid, ok := envID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	env, err := a.store.GetEnv(ctx, id, eid)
	if err == nil {
		err = a.store.DeleteEnv(ctx, id, eid)
	}
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	_ = a.store.TouchProject(ctx, id)
	a.record(c, id, actEnvDeleted, env.Name, nil)
	c.Status(http.StatusNoContent)
}

// POST /projects/:id/environments/:envId/activate
func (a *API) activateEnv(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	eid, ok := envID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	env, err := a.store.GetEnv(ctx, id, eid)
	if err == nil && !env.IsActive {
		err = a.store.ActivateEnv(ctx, id, eid)
		if err == nil {
			a.record(c, id, actEnvActivated, env.Name, nil)
		}
	}
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func checkEnvName(f httpx.FieldErrors, name string) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		f.Add("env_name", "Environment name is required.")
	case utf8.RuneCountInString(name) > maxEnvName:
		f.Add("env_name", "Environment name must be at most 50 characters.")
	}
}

// checkBaseURL accepts empty, or an http(s) URL. {{variables}} are allowed inside it.
func checkBaseURL(f httpx.FieldErrors, v string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return
	}
	lower := strings.ToLower(v)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") || len(v) > maxBaseURLLen || strings.ContainsAny(v, " \t\r\n") {
		f.Add("base_url", "Base URL must start with http:// or https://.")
	}
}

// checkVariables validates keys and restores masked secret values from the stored variables.
func checkVariables(f httpx.FieldErrors, in, stored []model.Variable) []model.Variable {
	if len(in) > maxVariables {
		f.Add("variables", fmt.Sprintf("At most %d variables.", maxVariables))
		return nil
	}
	old := make(map[string]model.Variable, len(stored))
	for _, v := range stored {
		old[v.Key] = v
	}
	seen := map[string]bool{}
	out := make([]model.Variable, 0, len(in))
	for i, v := range in {
		field := fmt.Sprintf("variables.%d", i)
		v.Key = strings.TrimSpace(v.Key)
		switch {
		case v.Key == "":
			f.Add(field+".key", "Variable name is required.")
		case len(v.Key) > maxKeyLen || !varKeyRe.MatchString(v.Key):
			f.Add(field+".key", "Use letters, digits, _ . - or $ only.")
		case seen[v.Key]:
			f.Add(field+".key", "Duplicate variable name.")
		}
		seen[v.Key] = true
		if v.Value == SecretMask {
			if prev, ok := old[v.Key]; ok && prev.Secret {
				v.Value = prev.Value
			} else {
				v.Value = ""
			}
		}
		if len(v.Value) > maxValueLen {
			f.Add(field+".value", "Value is too long.")
		}
		out = append(out, v)
	}
	return out
}

func checkHeaders(f httpx.FieldErrors, in []model.HeaderKV) []model.HeaderKV {
	if len(in) > maxHeaders {
		f.Add("default_headers", fmt.Sprintf("At most %d headers.", maxHeaders))
		return nil
	}
	out := make([]model.HeaderKV, 0, len(in))
	for i, h := range in {
		field := fmt.Sprintf("default_headers.%d", i)
		h.Key = strings.TrimSpace(h.Key)
		if h.Key == "" {
			f.Add(field+".key", "Header name is required.")
		} else if len(h.Key) > maxKeyLen || !headerKeyRe.MatchString(h.Key) {
			f.Add(field+".key", "Not a valid header name.")
		}
		if len(h.Value) > maxValueLen || strings.ContainsAny(h.Value, "\r\n") {
			f.Add(field+".value", "Header value must be a single line.")
		}
		out = append(out, h)
	}
	return out
}
