package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	mailer "swagger-hub/internal/mail"
	"swagger-hub/internal/store"
)

// Reset links use PUBLIC_BASE_URL, never the request's Host header, which would let anyone mail a
// victim a link to their own site. Emails go out in the background so neither the answer nor its
// timing reveals whether an address has an account.

const (
	resetTTL      = 30 * time.Minute
	resetCooldown = 2 * time.Minute // at most one email per user per cooldown
	resetMaxToken = 100
)

// resetEnabled reports whether "Forgot password" is offered.
func (a *API) resetEnabled() bool { return a.mailer != nil && a.publicBaseURL != "" }

func hashResetToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

type forgotRequest struct {
	Email string `json:"email"`
}

// POST /auth/forgot {email}. The response is the same whether or not the address has an account.
func (a *API) forgotPassword(c *gin.Context) {
	if !a.resetEnabled() {
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Password reset by email is not set up. Ask an admin to reset your password.", nil)
		return
	}
	var req forgotRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	email := strings.TrimSpace(req.Email)
	if _, err := mail.ParseAddress(email); err != nil || len(email) > 254 || strings.ContainsAny(email, "\r\n<>") {
		httpx.Validation(c, httpx.FieldErrors{"email": "Enter a valid email address."})
		return
	}
	go a.sendResetLink(email, httpx.GetRequestID(c))
	c.JSON(http.StatusAccepted, gin.H{"message": "If that email belongs to an active account, a reset link is on its way. It works for 30 minutes."})
}

// sendResetLink runs in the background, after the response.
func (a *API) sendResetLink(email, requestID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	log := a.log.With("request_id", requestID)

	u, err := a.store.GetUserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) || (err == nil && u.Status != store.StatusActive) {
		log.Info("password reset requested for an address with no active account")
		return
	}
	if err != nil {
		log.Error("password reset: load user", "err", err)
		return
	}
	if last, err := a.store.LastPasswordReset(ctx, u.ID); err != nil {
		log.Error("password reset: last link", "err", err)
		return
	} else if time.Since(last) < resetCooldown {
		log.Info("password reset: link sent recently, not sending another", "user_id", u.ID)
		return
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		log.Error("password reset: token", "err", err)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if err := a.store.CreatePasswordReset(ctx, u.ID, hashResetToken(token), time.Now().Add(resetTTL)); err != nil {
		log.Error("password reset: save link", "err", err)
		return
	}
	// The token travels in the fragment: browsers never send it to the server, so it stays out
	// of access logs and Referer headers.
	link := a.publicBaseURL + "/reset-password#token=" + token
	text := "Hi " + u.Name + ",\n\n" +
		"Someone (hopefully you) asked to reset the password of your Swagger Hub account " + u.Email + ".\n\n" +
		"Choose a new password here (the link works once, for 30 minutes):\n" + link + "\n\n" +
		"After the reset, every device signed in to your account is signed out.\n\n" +
		"If you did not ask for this, ignore this email: your password stays the same.\n"
	if err := a.mailer.Send(ctx, mailer.Message{To: u.Email, Subject: "Reset your Swagger Hub password", Text: text}); err != nil {
		log.Error("password reset: send email", "user_id", u.ID, "err", err)
		return
	}
	log.Info("password reset link sent", "user_id", u.ID)
}

type resetRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// POST /auth/reset {token, password} sets the new password and signs the user out everywhere.
func (a *API) resetPassword(c *gin.Context) {
	if !a.resetEnabled() {
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Password reset by email is not set up.", nil)
		return
	}
	var req resetRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	fields := httpx.FieldErrors{}
	switch err := auth.ValidatePassword(req.Password); {
	case errors.Is(err, auth.ErrPasswordTooShort):
		fields.Add("password", "Use at least 8 characters.")
	case errors.Is(err, auth.ErrPasswordTooLong):
		fields.Add("password", "Use at most 72 bytes.")
	}
	invalidLink := "This link has expired or was already used. Ask for a new one."
	if req.Token == "" || len(req.Token) > resetMaxToken {
		fields.Add("token", invalidLink)
	}
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	u, err := a.store.ResetPassword(c.Request.Context(), hashResetToken(req.Token), hash)
	if errors.Is(err, store.ErrNotFound) {
		httpx.Validation(c, httpx.FieldErrors{"token": invalidLink})
		return
	}
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	a.log.Info("password reset", "request_id", httpx.GetRequestID(c), "user_id", u.ID)
	a.auth.EndSession(c)
	c.Status(http.StatusNoContent)
}
