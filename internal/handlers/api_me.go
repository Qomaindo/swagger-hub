package handlers

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/store"
)

func (a *API) getMe(c *gin.Context) {
	c.JSON(http.StatusOK, auth.CurrentUser(c))
}

type preferencesPatch struct {
	DefaultEnv *string `json:"default_env"`
	JSONIndent *int    `json:"json_indent"`
}

// mePatch is what a user may change about themselves. Role and status are not here on purpose.
type mePatch struct {
	Name        *string           `json:"name"`
	Email       *string           `json:"email"`
	AvatarURL   *string           `json:"avatar_url"`
	Preferences *preferencesPatch `json:"preferences"`
}

func (a *API) patchMe(c *gin.Context) {
	me := auth.CurrentUser(c)
	var req mePatch
	if !httpx.BindJSON(c, &req) {
		return
	}

	fields := httpx.FieldErrors{}
	if req.Name != nil {
		checkName(fields, "name", *req.Name)
	}
	if req.Email != nil {
		checkEmail(fields, "email", *req.Email)
	}
	if req.AvatarURL != nil {
		checkOptionalURL(fields, "avatar_url", *req.AvatarURL)
	}

	var prefs *store.Preferences
	if p := req.Preferences; p != nil {
		merged := me.Preferences
		if p.DefaultEnv != nil {
			env := strings.TrimSpace(*p.DefaultEnv)
			if utf8.RuneCountInString(env) > maxEnvName {
				fields.Add("preferences.default_env", "Environment name must be at most 50 characters.")
			}
			merged.DefaultEnv = env
		}
		if p.JSONIndent != nil {
			if *p.JSONIndent != 2 && *p.JSONIndent != 4 {
				fields.Add("preferences.json_indent", "JSON indentation must be 2 or 4.")
			}
			merged.JSONIndent = *p.JSONIndent
		}
		prefs = &merged
	}
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	var avatar *string
	if req.AvatarURL != nil {
		v := strings.TrimSpace(*req.AvatarURL)
		avatar = &v
	}
	user, err := a.store.UpdateUser(c.Request.Context(), me.ID, store.UserUpdate{
		Name: req.Name, Email: req.Email, AvatarURL: avatar, Preferences: prefs,
	})
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, user)
}

type passwordChange struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (a *API) changePassword(c *gin.Context) {
	me := auth.CurrentUser(c)
	var req passwordChange
	if !httpx.BindJSON(c, &req) {
		return
	}

	fields := httpx.FieldErrors{}
	if req.CurrentPassword == "" {
		fields.Add("current_password", "Enter your current password.")
	} else if !auth.CheckPassword(me.PasswordHash, req.CurrentPassword) {
		fields.Add("current_password", "Current password is incorrect.")
	}
	switch err := auth.ValidatePassword(req.NewPassword); {
	case errors.Is(err, auth.ErrPasswordTooShort):
		fields.Add("new_password", "Use at least 8 characters.")
	case errors.Is(err, auth.ErrPasswordTooLong):
		fields.Add("new_password", "Use at most 72 bytes.")
	}
	if len(fields) == 0 && req.NewPassword == req.CurrentPassword {
		fields.Add("new_password", "Choose a password different from the current one.")
	}
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	if err := a.store.UpdatePassword(c.Request.Context(), me.ID, hash); err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
