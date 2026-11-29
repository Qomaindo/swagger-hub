package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/importer"
	"swagger-hub/internal/service"
	"swagger-hub/internal/store"
)

// maxImportBody allows a 25 MB document plus multipart/JSON overhead.
const maxImportBody = importer.MaxSize + 1<<20

// importRequest is the parsed import body, from either multipart or JSON.
type importRequest struct {
	Raw         []byte
	Name        string
	Version     string
	Description string
	ProjectID   int64
	KeepEdits   bool // re-import: keep endpoints edited in Swagger Hub (default true)
}

// jsonImportBody is the JSON form: {"raw": <object or JSON string>, "name": ..., "project_id": ...}.
type jsonImportBody struct {
	Raw         json.RawMessage `json:"raw"`
	Name        string          `json:"name"`
	Version     string          `json:"version"`
	Description string          `json:"description"`
	ProjectID   int64           `json:"project_id"`
	KeepEdits   *bool           `json:"keep_edits"`
}

// readImport reads either multipart/form-data (field "file" plus text fields) or a JSON body.
// On failure it writes the error response and returns false.
func readImport(c *gin.Context) (*importRequest, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxImportBody)
	req := &importRequest{KeepEdits: true}

	if strings.HasPrefix(c.ContentType(), "multipart/form-data") {
		if err := c.Request.ParseMultipartForm(8 << 20); err != nil {
			fail(c, err, "Could not read the upload.")
			return nil, false
		}
		req.Name = c.Request.FormValue("name")
		req.Version = c.Request.FormValue("version")
		req.Description = c.Request.FormValue("description")
		if v := strings.TrimSpace(c.Request.FormValue("keep_edits")); v != "" {
			req.KeepEdits = v != "false" && v != "0"
		}
		if v := strings.TrimSpace(c.Request.FormValue("project_id")); v != "" {
			id, err := strconv.ParseInt(v, 10, 64)
			if err != nil || id <= 0 {
				httpx.Validation(c, httpx.FieldErrors{"project_id": "Choose a valid project."})
				return nil, false
			}
			req.ProjectID = id
		}
		if file, _, err := c.Request.FormFile("file"); err == nil {
			defer file.Close()
			raw, err := io.ReadAll(io.LimitReader(file, importer.MaxSize+1))
			if err != nil {
				fail(c, err, "Could not read the uploaded file.")
				return nil, false
			}
			req.Raw = raw
		} else if text := c.Request.FormValue("raw"); text != "" {
			req.Raw = []byte(text)
		}
	} else {
		var body jsonImportBody
		if err := json.NewDecoder(c.Request.Body).Decode(&body); err != nil {
			fail(c, err, "The request body is not valid JSON.")
			return nil, false
		}
		req.Name, req.Version, req.Description, req.ProjectID = body.Name, body.Version, body.Description, body.ProjectID
		if body.KeepEdits != nil {
			req.KeepEdits = *body.KeepEdits
		}
		req.Raw = body.Raw
		// Pasted text arrives as a JSON string containing the document.
		var text string
		if len(body.Raw) > 0 && body.Raw[0] == '"' && json.Unmarshal(body.Raw, &text) == nil {
			req.Raw = []byte(text)
		}
	}

	if len(bytes.TrimSpace(req.Raw)) == 0 || string(bytes.TrimSpace(req.Raw)) == "null" {
		httpx.Validation(c, httpx.FieldErrors{"file": "Choose a JSON file or paste JSON."})
		return nil, false
	}
	if len(req.Raw) > importer.MaxSize {
		httpx.FromErr(c, importer.ErrTooLarge)
		return nil, false
	}
	return req, true
}

func fail(c *gin.Context, err error, msg string) {
	var maxBytes *http.MaxBytesError
	if errors.As(err, &maxBytes) {
		httpx.FromErr(c, err)
		return
	}
	httpx.Error(c, http.StatusBadRequest, httpx.CodeInvalidJSON, msg, nil)
}

type previewResponse struct {
	Format        string         `json:"format"`
	Title         string         `json:"title"`
	Version       string         `json:"version"`
	Description   string         `json:"description"`
	EndpointCount int            `json:"endpoint_count"`
	MethodCounts  map[string]int `json:"method_counts"`
	Tags          []string       `json:"tags"`
	BaseURL       string         `json:"base_url"`
	Variables     []string       `json:"variables"`
	Warnings      []string       `json:"warnings"`
}

// POST /projects/import/preview parses without saving. Variable names are returned, never values.
func (a *API) previewImport(c *gin.Context) {
	if !a.mayImport(c) {
		return
	}
	req, ok := readImport(c)
	if !ok {
		return
	}
	res, err := importer.Parse(req.Raw)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, previewResponse{
		Format:        string(res.Format),
		Title:         res.Title,
		Version:       res.Version,
		Description:   res.Description,
		EndpointCount: len(res.Endpoints),
		MethodCounts:  res.MethodCounts(),
		Tags:          res.Tags,
		BaseURL:       res.EnvSeed.BaseURL,
		Variables:     service.VariableKeys(res.EnvSeed.Vars),
		Warnings:      res.Warnings,
	})
}

// POST /projects/import creates a project, or re-imports into project_id.
func (a *API) importProject(c *gin.Context) {
	req, ok := readImport(c)
	if !ok {
		return
	}
	if !a.mayImportInto(c, req.ProjectID) {
		return
	}
	fields := httpx.FieldErrors{}
	if strings.TrimSpace(req.Name) != "" {
		checkName(fields, "name", req.Name)
	}
	checkProjectText(fields, &req.Description, &req.Version)
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	result, err := a.importer.Import(c.Request.Context(), service.ImportInput{
		Raw:         req.Raw,
		Name:        req.Name,
		Version:     req.Version,
		Description: req.Description,
		ProjectID:   req.ProjectID,
		UserID:      auth.CurrentUser(c).ID,
		KeepEdits:   req.KeepEdits,
	})
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	status := http.StatusOK
	action := actProjectReimport
	if result.Created {
		status, action = http.StatusCreated, actProjectCreated
	}
	details := map[string]any{"endpoints": result.EndpointCount, "kept_edits": result.KeptEdits}
	if p, err := a.store.GetProject(c.Request.Context(), result.ProjectID); err == nil {
		details["version"] = p.Version
	}
	if result.Changes != nil {
		details["changes"] = result.Changes
	}
	a.record(c, result.ProjectID, action, "", details)
	c.JSON(status, result)
}

// mayImport allows the preview to anyone who could import something: developers and admins
// (new projects) and editors of at least one project (re-import). It answers 403 otherwise.
func (a *API) mayImport(c *gin.Context) bool {
	u := auth.CurrentUser(c)
	if canCreateProjects(u) {
		return true
	}
	ok, err := a.store.IsEditorAnywhere(c.Request.Context(), u.ID)
	if err != nil {
		httpx.FromErr(c, err)
		return false
	}
	if !ok {
		httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "You need the Editor role in a project to import.", nil)
	}
	return ok
}

// mayImportInto checks an import: a new project (projectID 0) needs developer or admin; a
// re-import needs the editor role in that project, and a project the caller cannot see is 404.
func (a *API) mayImportInto(c *gin.Context, projectID int64) bool {
	u := auth.CurrentUser(c)
	if projectID == 0 {
		if !canCreateProjects(u) {
			httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "Only developers and admins can create projects.", nil)
			return false
		}
		return true
	}
	role, err := a.projectRole(c.Request.Context(), u, projectID)
	switch {
	case err != nil:
		httpx.FromErr(c, err)
		return false
	case role == "":
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "That project does not exist.", nil)
		return false
	case role != store.ProjectRoleEditor:
		httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "You need the Editor role in this project to re-import it.", nil)
		return false
	}
	return true
}
