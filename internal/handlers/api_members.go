package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/store"
)

func memberUserID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("userId"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Not found.", nil)
		return 0, false
	}
	return id, true
}

func checkProjectRole(f httpx.FieldErrors, role string) {
	if role != store.ProjectRoleViewer && role != store.ProjectRoleEditor {
		f["role"] = "Role must be viewer or editor."
	}
}

// GET /projects/:id/members. Admins need no membership, so one is listed only as the creator,
// which keeps their access if they are demoted.
func (a *API) listMembers(c *gin.Context) {
	id, _ := projectID(c)
	members, err := a.store.ListMembers(c.Request.Context(), id)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, members)
}

type addMemberRequest struct {
	UserID int64  `json:"user_id"`
	Role   string `json:"role"`
}

// POST /projects/:id/members {user_id, role}
func (a *API) addMember(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	var req addMemberRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	if _, err := a.store.GetProject(ctx, id); err != nil {
		httpx.FromErr(c, err)
		return
	}

	fields := httpx.FieldErrors{}
	checkProjectRole(fields, req.Role)
	var user *store.User
	if req.UserID <= 0 {
		fields["user_id"] = "Choose a user."
	} else if u, err := a.store.GetUserByID(ctx, req.UserID); errors.Is(err, store.ErrNotFound) {
		fields["user_id"] = "That user does not exist."
	} else if err != nil {
		httpx.FromErr(c, err)
		return
	} else if u.Role == store.RoleAdmin {
		fields["user_id"] = "Admins already have access to every project."
	} else {
		user = u
	}
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	err := a.store.AddMember(ctx, id, user.ID, req.Role, auth.CurrentUser(c).ID)
	var conflict *store.ConflictError
	if errors.As(err, &conflict) {
		httpx.Validation(c, httpx.FieldErrors{"user_id": user.Name + " is already a member of this project."})
		return
	}
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	m, err := a.store.GetMember(ctx, id, user.ID)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	a.log.Info("project member added", "project_id", id, "user_id", user.ID, "role", req.Role, "by", auth.CurrentUser(c).ID)
	a.record(c, id, actMemberAdded, m.Name, map[string]any{"role": m.Role})
	c.JSON(http.StatusCreated, m)
}

type patchMemberRequest struct {
	Role string `json:"role"`
}

// PATCH /projects/:id/members/:userId {role}
func (a *API) patchMember(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	userID, ok := memberUserID(c)
	if !ok {
		return
	}
	var req patchMemberRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	fields := httpx.FieldErrors{}
	checkProjectRole(fields, req.Role)
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}
	ctx := c.Request.Context()
	if err := a.store.SetMemberRole(ctx, id, userID, req.Role); err != nil {
		httpx.FromErr(c, err)
		return
	}
	m, err := a.store.GetMember(ctx, id, userID)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	a.log.Info("project member role changed", "project_id", id, "user_id", userID, "role", req.Role, "by", auth.CurrentUser(c).ID)
	a.record(c, id, actMemberRole, m.Name, map[string]any{"role": m.Role})
	c.JSON(http.StatusOK, m)
}

// DELETE /projects/:id/members/:userId
func (a *API) removeMember(c *gin.Context) {
	id, ok := projectID(c)
	if !ok {
		return
	}
	userID, ok := memberUserID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	m, err := a.store.GetMember(ctx, id, userID)
	if err == nil {
		err = a.store.RemoveMember(ctx, id, userID)
	}
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	a.record(c, id, actMemberRemoved, m.Name, nil)
	a.log.Info("project member removed", "project_id", id, "user_id", userID, "by", auth.CurrentUser(c).ID)
	c.Status(http.StatusNoContent)
}
