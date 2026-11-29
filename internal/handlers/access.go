package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/store"
)

// Project access works like private repositories on GitHub: a user sees a project only after an
// admin adds them to it, as a viewer (read, Try It Out, export) or an editor (also change it).
// Admins see and edit every project, and are the only ones who delete projects or manage members.

const ctxProjectRole = "project_role"

// accessFor is the project scope of a user's list, search and dashboard queries.
func accessFor(u *store.User) store.Access {
	return store.Access{UserID: u.ID, All: u.Role == store.RoleAdmin}
}

// effectiveProjectRole is editor for admins, the membership role otherwise, or "" when the user
// may not see the project.
func effectiveProjectRole(ctx context.Context, st *store.Store, u *store.User, projectID int64) (string, error) {
	if u.Role == store.RoleAdmin {
		return store.ProjectRoleEditor, nil
	}
	role, err := st.ProjectRole(ctx, projectID, u.ID)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return role, err
}

func (a *API) projectRole(ctx context.Context, u *store.User, projectID int64) (string, error) {
	return effectiveProjectRole(ctx, a.store, u, projectID)
}

// requireProject guards every route under /projects/:id. Someone who is not a member gets 404,
// the same answer as for a project that does not exist, so IDs reveal nothing. With edit set,
// members with the viewer role get 403.
func (a *API) requireProject(edit bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := projectID(c)
		if !ok {
			c.Abort()
			return
		}
		role, err := a.projectRole(c.Request.Context(), auth.CurrentUser(c), id)
		if err != nil {
			httpx.FromErr(c, err)
			c.Abort()
			return
		}
		if role == "" {
			httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Not found.", nil)
			c.Abort()
			return
		}
		if edit && role != store.ProjectRoleEditor {
			httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "You need the Editor role in this project to do that.", nil)
			c.Abort()
			return
		}
		c.Set(ctxProjectRole, role)
		c.Next()
	}
}

// projectRoleOf returns the role requireProject stored for this request.
func projectRoleOf(c *gin.Context) string {
	return c.GetString(ctxProjectRole)
}

// Developers and admins may create projects, and become editors of the ones they create.
func canCreateProjects(u *store.User) bool {
	return u != nil && (u.Role == store.RoleAdmin || u.Role == store.RoleDeveloper)
}
