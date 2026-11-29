package handlers

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/importer"
	"swagger-hub/internal/model"
	"swagger-hub/internal/store"
)

const (
	maxDescriptionLen = 2000
	maxVersionLen     = 50
)

// projectID parses the :id path parameter. Invalid IDs are answered with 404 and return false.
func projectID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Not found.", nil)
		return 0, false
	}
	return id, true
}

// envSummary is an environment without its variables or headers (those are served by the
// environments API, which masks secrets).
type envSummary struct {
	ID       int64  `json:"id"`
	Name     string `json:"env_name"`
	BaseURL  string `json:"base_url"`
	IsActive bool   `json:"is_active"`
}

type projectDetail struct {
	store.Project
	MethodCounts map[string]int `json:"method_counts"`
	Environments []envSummary   `json:"environments"`
	// EditedCount is how many endpoints were edited or added by hand (kept on re-import unless overwritten).
	EditedCount int `json:"edited_count"`
	// MyRole is the caller's role in this project (admins: editor); CanManage is set for admins,
	// who delete projects and manage members.
	MyRole    string `json:"my_role"`
	CanManage bool   `json:"can_manage"`
}

// GET /projects?q=&source=postman|openapi
func (a *API) listProjects(c *gin.Context) {
	source := c.Query("source")
	if source != "" && source != "postman" && source != "openapi" {
		httpx.Validation(c, httpx.FieldErrors{"source": "Source must be postman or openapi."})
		return
	}
	projects, err := a.store.ListProjects(c.Request.Context(), store.ProjectFilter{Q: c.Query("q"), Source: source, Access: accessFor(auth.CurrentUser(c))})
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, projects)
}

// GET /projects/:id
func (a *API) getProject(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	detail, err := a.projectDetail(c, id)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, detail)
}

func (a *API) projectDetail(c *gin.Context, id int64) (*projectDetail, error) {
	ctx := c.Request.Context()
	p, err := a.store.GetProject(ctx, id)
	if err != nil {
		return nil, err
	}
	counts, err := a.store.MethodCounts(ctx, id)
	if err != nil {
		return nil, err
	}
	envs, err := a.store.ListEnvs(ctx, id)
	if err != nil {
		return nil, err
	}
	edited, err := a.store.CountEditedEndpoints(ctx, id)
	if err != nil {
		return nil, err
	}
	summaries := make([]envSummary, len(envs))
	for i, e := range envs {
		summaries[i] = envSummary{ID: e.ID, Name: e.Name, BaseURL: e.BaseURL, IsActive: e.IsActive}
	}
	return &projectDetail{
		Project: *p, MethodCounts: counts, Environments: summaries, EditedCount: edited,
		MyRole: projectRoleOf(c), CanManage: auth.CurrentUser(c).Role == store.RoleAdmin,
	}, nil
}

type projectPatch struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Version     *string `json:"version"`
}

// PATCH /projects/:id
func (a *API) patchProject(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	var req projectPatch
	if !httpx.BindJSON(c, &req) {
		return
	}
	fields := httpx.FieldErrors{}
	if req.Name != nil {
		checkName(fields, "name", *req.Name)
	}
	checkProjectText(fields, req.Description, req.Version)
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	if _, err := a.store.UpdateProjectMeta(c.Request.Context(), id, store.ProjectMetaUpdate{
		Name: req.Name, Description: req.Description, Version: req.Version,
	}); err != nil {
		httpx.FromErr(c, err)
		return
	}
	detail, err := a.projectDetail(c, id)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	var changed []string
	if req.Name != nil {
		changed = append(changed, "name")
	}
	if req.Description != nil {
		changed = append(changed, "description")
	}
	if req.Version != nil {
		changed = append(changed, "version")
	}
	a.record(c, id, actProjectUpdated, detail.Name, map[string]any{"fields": changed})
	c.JSON(http.StatusOK, detail)
}

func checkProjectText(fields httpx.FieldErrors, description, version *string) {
	if description != nil && utf8.RuneCountInString(strings.TrimSpace(*description)) > maxDescriptionLen {
		fields.Add("description", "Description must be at most 2000 characters.")
	}
	if version != nil && utf8.RuneCountInString(strings.TrimSpace(*version)) > maxVersionLen {
		fields.Add("version", "Version must be at most 50 characters.")
	}
}

// DELETE /projects/:id
func (a *API) deleteProject(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	if err := a.store.DeleteProject(c.Request.Context(), id); err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

type tagGroup struct {
	Name      string           `json:"name"`
	Endpoints []model.Endpoint `json:"endpoints"`
}

type endpointsResponse struct {
	Total        int            `json:"total"`
	MethodCounts map[string]int `json:"method_counts"`
	Tags         []tagGroup     `json:"tags"`
}

// GET /projects/:id/endpoints, grouped by tag in import order.
func (a *API) listEndpoints(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if _, err := a.store.GetProject(ctx, id); err != nil {
		httpx.FromErr(c, err)
		return
	}
	eps, err := a.store.ListEndpoints(ctx, id)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, groupEndpoints(eps))
}

func groupEndpoints(eps []model.Endpoint) endpointsResponse {
	resp := endpointsResponse{Total: len(eps), MethodCounts: map[string]int{}, Tags: []tagGroup{}}
	index := map[string]int{}
	for _, ep := range eps {
		resp.MethodCounts[ep.Method]++
		i, seen := index[ep.FolderTag]
		if !seen {
			i = len(resp.Tags)
			index[ep.FolderTag] = i
			resp.Tags = append(resp.Tags, tagGroup{Name: ep.FolderTag})
		}
		resp.Tags[i].Endpoints = append(resp.Tags[i].Endpoints, ep)
	}
	return resp
}

var unsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// GET /projects/:id/export downloads an OpenAPI 3.0.3 file with each environment's base URL as a
// server. Variables are never included.
func (a *API) exportProject(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	p, err := a.store.GetProject(ctx, id)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	eps, err := a.store.ListEndpoints(ctx, id)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	envs, err := a.store.ListEnvs(ctx, id)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}

	var servers []importer.SpecServer
	for _, e := range envs {
		if strings.TrimSpace(e.BaseURL) != "" {
			servers = append(servers, importer.SpecServer{URL: e.BaseURL, Description: e.Name})
		}
	}
	spec, err := importer.BuildSpec(importer.SpecMeta{Title: p.Name, Version: p.Version, Description: p.Description}, eps, servers)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}

	name := p.Slug
	if v := strings.Trim(unsafeFileChars.ReplaceAllString(p.Version, "-"), "-."); v != "" {
		name += "-" + v
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.openapi.json"`, name))
	c.Data(http.StatusOK, "application/json; charset=utf-8", spec)
}
