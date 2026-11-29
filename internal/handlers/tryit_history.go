package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/proxy"
	"swagger-hub/internal/store"
)

// Try It history keeps each user's last requests per endpoint, visible only to that user. Inputs
// are stored as typed ({{variables}} unresolved) without literal secrets, and responses get the
// same redaction as shared links.

const (
	historyMaxBody   = 256 << 10
	historyMaxInputs = 64 << 10
)

type historyRow struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Enabled bool   `json:"enabled"`
	// Hidden marks a literal sensitive value that was not stored; the user types it again.
	Hidden bool `json:"hidden,omitempty"`
}

// historyInputs mirrors what the Try It panel sends.
type historyInputs struct {
	Path    map[string]string `json:"path"`
	Query   []historyRow      `json:"query"`
	Headers []historyRow      `json:"headers"`
	Body    string            `json:"body"`
}

// cleanInputs keeps the inputs as typed but drops literal secrets: a sensitive header or query
// value that is not a {{variable}}, and secret values inside the body.
func cleanInputs(raw json.RawMessage, red *redactor) json.RawMessage {
	if len(raw) == 0 || len(raw) > historyMaxInputs {
		return nil
	}
	var in historyInputs
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	scrub := func(rows []historyRow) []historyRow {
		out := make([]historyRow, 0, len(rows))
		for _, r := range rows {
			if sensitiveName(r.Key) && strings.TrimSpace(r.Value) != "" && !strings.Contains(r.Value, "{{") {
				r.Value, r.Hidden = "", true
			}
			out = append(out, r)
		}
		return out
	}
	in.Query, in.Headers = scrub(in.Query), scrub(in.Headers)
	in.Body, _ = red.apply(in.Body)
	b, err := json.Marshal(in)
	if err != nil {
		return nil
	}
	return b
}

// saveHistory stores a Try It request and its response for the caller, if the endpoint belongs
// to a project the caller can see. Failures are logged, never returned: the request succeeded.
func (a *API) saveHistory(c *gin.Context, call proxyCall, res *proxy.Result) int64 {
	ctx := c.Request.Context()
	u := auth.CurrentUser(c)
	role, err := a.projectRole(ctx, u, call.ProjectID)
	if err != nil || role == "" {
		return 0
	}
	if _, err := a.store.GetEndpoint(ctx, call.ProjectID, call.EndpointID); err != nil {
		return 0
	}
	reqSecrets := requestSecrets(call.Request)
	snap, err := a.redactResult(ctx, call.ProjectID, reqSecrets, strings.ToUpper(strings.TrimSpace(call.Method)),
		proxy.LogTarget(call.URL), res, historyMaxBody)
	if err != nil {
		a.log.Error("save try it history", "err", err)
		return 0
	}
	secrets, _ := a.projectSecrets(ctx, call.ProjectID)
	id, err := a.store.AddTryIt(ctx, store.TryItEntry{
		UserID: u.ID, ProjectID: call.ProjectID, EndpointID: call.EndpointID, EnvName: truncate(call.EnvName, 50),
		Method: snap.method, Target: snap.target, Inputs: cleanInputs(call.Inputs, newRedactor(append(secrets, reqSecrets...))),
		Status: snap.status, StatusText: snap.statusText, LatencyMS: snap.latencyMS, Size: snap.size,
		Headers: snap.headers, Body: snap.body, BodyIsJSON: snap.bodyIsJSON, Truncated: snap.truncated, Binary: snap.binary,
	})
	if err != nil {
		a.log.Error("save try it history", "err", err)
		return 0
	}
	return id
}

// GET /projects/:id/endpoints/:epId/history lists the caller's recent requests.
func (a *API) listHistory(c *gin.Context) {
	pid, _ := projectID(c)
	eid, ok := endpointID(c)
	if !ok {
		return
	}
	items, err := a.store.ListTryIt(c.Request.Context(), auth.CurrentUser(c).ID, pid, eid)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, items)
}

// DELETE /projects/:id/endpoints/:epId/history deletes the caller's entries.
func (a *API) clearHistory(c *gin.Context) {
	pid, _ := projectID(c)
	eid, ok := endpointID(c)
	if !ok {
		return
	}
	if err := a.store.ClearTryIt(c.Request.Context(), auth.CurrentUser(c).ID, pid, eid); err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// GET /history/:historyId. Project access is checked again, so a user removed from the project
// no longer reads what they saved there.
func (a *API) getHistory(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("historyId"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Not found.", nil)
		return
	}
	ctx := c.Request.Context()
	u := auth.CurrentUser(c)
	e, err := a.store.GetTryIt(ctx, u.ID, id)
	if err == nil {
		var role string
		role, err = a.projectRole(ctx, u, e.ProjectID)
		if err == nil && role == "" {
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Not found.", nil)
		return
	}
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, e)
}
