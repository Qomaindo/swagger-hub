package handlers

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
)

// Activity actions recorded per project. Details never hold secret values.
const (
	actProjectCreated   = "project.created"
	actProjectReimport  = "project.reimported"
	actProjectUpdated   = "project.updated"
	actEndpointCreated  = "endpoint.created"
	actEndpointUpdated  = "endpoint.updated"
	actEndpointDeleted  = "endpoint.deleted"
	actEnvCreated       = "environment.created"
	actEnvUpdated       = "environment.updated"
	actEnvDeleted       = "environment.deleted"
	actEnvActivated     = "environment.activated"
	actEnvImported      = "environment.imported"
	actMemberAdded      = "member.added"
	actMemberRole       = "member.role_changed"
	actMemberRemoved    = "member.removed"
	actShareCreated     = "share.created"
	actShareRevoked     = "share.revoked"
	activityPageSize    = 50
	changelogImportsMax = 50
)

// record adds an entry to the project's activity log. It never fails the request: the change
// itself already succeeded, so a logging error is only reported in the server log.
func (a *API) record(c *gin.Context, projectID int64, action, target string, details map[string]any) {
	var userID int64
	if u := auth.CurrentUser(c); u != nil {
		userID = u.ID
	}
	if err := a.store.AddActivity(c.Request.Context(), projectID, userID, action, target, details); err != nil {
		a.log.Error("record activity", "project_id", projectID, "action", action, "err", err)
	}
}

// GET /projects/:id/activity?before=<id>, newest first, 50 at a time.
func (a *API) listActivity(c *gin.Context) {
	id, _ := projectID(c)
	before, _ := strconv.ParseInt(c.Query("before"), 10, 64)
	items, err := a.store.ListActivity(c.Request.Context(), id, max(before, 0), activityPageSize)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "more": len(items) == activityPageSize})
}

// GET /projects/:id/changes lists imports with what each one changed, newest first.
func (a *API) listChanges(c *gin.Context) {
	id, _ := projectID(c)
	imports, err := a.store.ListProjectImports(c.Request.Context(), id, changelogImportsMax)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, imports)
}
