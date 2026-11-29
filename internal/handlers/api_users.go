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

func validRole(r string) bool {
	return r == store.RoleAdmin || r == store.RoleDeveloper || r == store.RoleViewer
}

func validStatus(s string) bool {
	return s == store.StatusActive || s == store.StatusInactive
}

// GET /users
func (a *API) listUsers(c *gin.Context) {
	users, err := a.store.ListUsers(c.Request.Context())
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, users)
}

type userCreate struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	Password string `json:"password"`
}

// POST /users. The password is a temporary one the admin shares.
func (a *API) createUser(c *gin.Context) {
	var req userCreate
	if !httpx.BindJSON(c, &req) {
		return
	}
	fields := httpx.FieldErrors{}
	checkName(fields, "name", req.Name)
	checkEmail(fields, "email", req.Email)
	if !validRole(req.Role) {
		fields.Add("role", "Choose admin, developer or viewer.")
	}
	checkNewPassword(fields, "password", req.Password)
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	u, err := a.store.CreateUser(c.Request.Context(), store.User{
		Name: req.Name, Email: req.Email, Role: req.Role, PasswordHash: hash,
	})
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, u)
}

type userPatch struct {
	Name   *string `json:"name"`
	Role   *string `json:"role"`
	Status *string `json:"status"`
}

// PATCH /users/:id. Admins cannot demote or deactivate themselves, and neither can happen to the
// last active admin, so the instance is never locked out.
func (a *API) patchUser(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Not found.", nil)
		return
	}
	var req userPatch
	if !httpx.BindJSON(c, &req) {
		return
	}
	fields := httpx.FieldErrors{}
	if req.Name != nil {
		checkName(fields, "name", *req.Name)
	}
	if req.Role != nil && !validRole(*req.Role) {
		fields.Add("role", "Choose admin, developer or viewer.")
	}
	if req.Status != nil && !validStatus(*req.Status) {
		fields.Add("status", "Choose active or inactive.")
	}
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	ctx := c.Request.Context()
	me := auth.CurrentUser(c)
	var updated *store.User
	err = a.store.WithTx(ctx, func(tx *store.Store) error {
		target, err := tx.GetUserByID(ctx, id)
		if err != nil {
			return err
		}
		losesAdmin := target.Role == store.RoleAdmin && target.Status == store.StatusActive &&
			((req.Role != nil && *req.Role != store.RoleAdmin) || (req.Status != nil && *req.Status != store.StatusActive))
		if losesAdmin && target.ID == me.ID {
			return errSelfDemote
		}
		if losesAdmin {
			n, err := tx.CountActiveAdmins(ctx)
			if err != nil {
				return err
			}
			if n <= 1 {
				return errLastAdmin
			}
		}
		updated, err = tx.UpdateUser(ctx, id, store.UserUpdate{Name: req.Name, Role: req.Role, Status: req.Status})
		return err
	})
	switch {
	case errors.Is(err, errSelfDemote):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeValidation, "You can't demote or deactivate your own account.", nil)
	case errors.Is(err, errLastAdmin):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeValidation, "Swagger Hub needs at least one active admin.", nil)
	case err != nil:
		httpx.FromErr(c, err)
	default:
		c.JSON(http.StatusOK, updated)
	}
}

var (
	errSelfDemote = errors.New("self demote")
	errLastAdmin  = errors.New("last admin")
)

func checkNewPassword(f httpx.FieldErrors, field, pw string) {
	switch err := auth.ValidatePassword(pw); {
	case errors.Is(err, auth.ErrPasswordTooShort):
		f.Add(field, "Use at least 8 characters.")
	case errors.Is(err, auth.ErrPasswordTooLong):
		f.Add(field, "Use at most 72 bytes.")
	}
}
