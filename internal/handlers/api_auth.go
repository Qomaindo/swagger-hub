package handlers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/store"
)

const badCredentials = "Incorrect email or password."

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// POST /auth/login. Unknown emails and wrong passwords get the same message and take the same
// time, so the endpoint does not reveal which accounts exist.
func (a *API) login(c *gin.Context) {
	var req loginRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	fields := httpx.FieldErrors{}
	if strings.TrimSpace(req.Email) == "" {
		fields.Add("email", "Email is required.")
	}
	if req.Password == "" {
		fields.Add("password", "Password is required.")
	}
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	ctx := c.Request.Context()
	user, err := a.store.GetUserByEmail(ctx, req.Email)
	if errors.Is(err, store.ErrNotFound) {
		auth.DummyCheck(req.Password)
		httpx.Error(c, http.StatusUnauthorized, httpx.CodeUnauthorized, badCredentials, nil)
		return
	}
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	if !auth.CheckPassword(user.PasswordHash, req.Password) {
		httpx.Error(c, http.StatusUnauthorized, httpx.CodeUnauthorized, badCredentials, nil)
		return
	}
	// Only revealed after a correct password, so it does not help guessing.
	if user.Status != store.StatusActive {
		httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "This account has been deactivated. Ask an admin to reactivate it.", nil)
		return
	}

	if err := a.store.TouchLastLogin(ctx, user.ID); err != nil {
		httpx.FromErr(c, err)
		return
	}
	if err := a.auth.StartUserSession(c, user); err != nil {
		httpx.FromErr(c, err)
		return
	}
	user, err = a.store.GetUserByID(ctx, user.ID)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, user)
}

// POST /auth/logout succeeds even without a session.
func (a *API) logout(c *gin.Context) {
	a.auth.EndSession(c)
	c.Status(http.StatusNoContent)
}
