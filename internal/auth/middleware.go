package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/httpx"
	"swagger-hub/internal/store"
)

const (
	// CookieName is the session cookie.
	CookieName = "sh_session"
	userKey    = "auth_user"
	// XHRHeaderValue must be sent as X-Requested-With on state-changing API requests.
	XHRHeaderValue = "fetch"
)

// UserLoader loads the user behind a session. *store.Store satisfies it.
type UserLoader interface {
	GetUserByID(ctx context.Context, id int64) (*store.User, error)
}

// Auth issues sessions and provides the auth middleware.
type Auth struct {
	tokens *Tokens
	users  UserLoader
	secure bool
}

// New returns an Auth. secure sets the cookie's Secure flag (production over HTTPS).
func New(secret string, users UserLoader, secure bool) *Auth {
	return &Auth{tokens: NewTokens(secret), users: users, secure: secure}
}

// StartSession sets the session cookie for the user.
func (a *Auth) StartSession(c *gin.Context, userID int64) error {
	return a.StartUserSession(c, &store.User{ID: userID})
}

// StartUserSession sets the session cookie for the user's current session version.
func (a *Auth) StartUserSession(c *gin.Context, u *store.User) error {
	token, exp, err := a.tokens.IssueVersion(u.ID, u.SessionVersion)
	if err != nil {
		return err
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		Expires:  exp,
		MaxAge:   int(time.Until(exp).Seconds()),
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// EndSession clears the session cookie.
func (a *Auth) EndSession(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// LoadUser reads the session cookie and stores the current user in the context. It never aborts:
// invalid sessions and inactive or deleted users are treated as logged out and the cookie is cleared.
func (a *Auth) LoadUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		cookie, err := c.Cookie(CookieName)
		if err != nil || cookie == "" {
			c.Next()
			return
		}
		id, version, err := a.tokens.ParseSession(cookie)
		if err != nil {
			a.EndSession(c)
			c.Next()
			return
		}
		user, err := a.users.GetUserByID(c.Request.Context(), id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			a.EndSession(c)
		case err != nil:
			// Database trouble: treat as logged out for this request but keep the cookie.
			slog.Default().ErrorContext(c.Request.Context(), "loading session user",
				"id", httpx.GetRequestID(c), "err", err)
		case user.Status != store.StatusActive:
			a.EndSession(c)
		case version != user.SessionVersion:
			// Issued before the password was reset: whoever knew the old password is out.
			a.EndSession(c)
		default:
			c.Set(userKey, user)
		}
		c.Next()
	}
}

// CurrentUser returns the logged-in user, or nil.
func CurrentUser(c *gin.Context) *store.User {
	if v, ok := c.Get(userKey); ok {
		if u, ok := v.(*store.User); ok {
			return u
		}
	}
	return nil
}

// RequirePage redirects anonymous visitors to /login?next=<current path>.
func RequirePage() gin.HandlerFunc {
	return func(c *gin.Context) {
		if CurrentUser(c) == nil {
			c.Redirect(http.StatusFound, "/login?next="+url.QueryEscape(c.Request.URL.RequestURI()))
			c.Abort()
			return
		}
		c.Next()
	}
}

// RequireAPI rejects anonymous API requests with 401.
func RequireAPI() gin.HandlerFunc {
	return func(c *gin.Context) {
		if CurrentUser(c) == nil {
			httpx.Error(c, http.StatusUnauthorized, httpx.CodeUnauthorized, "Please log in.", nil)
			return
		}
		c.Next()
	}
}

// RequireRole rejects users whose role is not in roles with 403. Use after RequireAPI.
func RequireRole(roles ...string) gin.HandlerFunc {
	allowed := make(map[string]bool, len(roles))
	for _, r := range roles {
		allowed[r] = true
	}
	return func(c *gin.Context) {
		u := CurrentUser(c)
		if u == nil || !allowed[u.Role] {
			httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "You don't have permission to do this.", nil)
			return
		}
		c.Next()
	}
}

// RequireXHR requires X-Requested-With: fetch on state-changing requests. Browsers do not let
// cross-site forms set custom headers, so this blocks cross-site request forgery.
func RequireXHR() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if c.GetHeader("X-Requested-With") != XHRHeaderValue {
				httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "Missing X-Requested-With header.", nil)
				return
			}
		}
		c.Next()
	}
}

// SafeNext returns next if it is a same-origin path, otherwise fallback. Used after login.
func SafeNext(next, fallback string) string {
	if next == "" || next[0] != '/' || len(next) > 1 && (next[1] == '/' || next[1] == '\\') {
		return fallback
	}
	u, err := url.Parse(next)
	if err != nil || u.IsAbs() || u.Host != "" {
		return fallback
	}
	return next
}
