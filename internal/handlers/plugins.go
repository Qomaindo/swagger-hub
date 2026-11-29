package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/secretbox"
	"swagger-hub/internal/store"
	"swagger-hub/internal/tunnel"
)

// Plugins are integrations an admin switches on. ngrok makes shared response links reachable
// from outside a laptop or private network. Only shared links go through it (see publicRouter).

const ngrokSettingKey = "plugin.ngrok"

// ngrokSetting is stored in app_settings. Authtoken is sealed with secretbox, never plain.
type ngrokSetting struct {
	Authtoken   string `json:"authtoken,omitempty"`
	Domain      string `json:"domain"`
	AutoConnect bool   `json:"auto_connect"`
	// Enabled is whether the tunnel should be up: set by a successful connect, cleared by a
	// disconnect. With AutoConnect it reconnects when the server starts.
	Enabled bool `json:"enabled"`
}

var ngrokDomainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

func ngrokBox(jwtSecret string) *secretbox.Box { return secretbox.New(jwtSecret, ngrokSettingKey) }

func (a *API) ngrokSetting(ctx context.Context) (ngrokSetting, error) {
	var s ngrokSetting
	err := a.store.GetSetting(ctx, ngrokSettingKey, &s)
	if errors.Is(err, store.ErrNotFound) {
		return ngrokSetting{AutoConnect: true}, nil
	}
	return s, err
}

type ngrokInfo struct {
	tunnel.Status
	Configured  bool   `json:"configured"` // an authtoken is saved
	Domain      string `json:"domain"`
	AutoConnect bool   `json:"auto_connect"`
}

type pluginsResponse struct {
	PublicBaseURL string    `json:"public_base_url"`
	Ngrok         ngrokInfo `json:"ngrok"`
}

func (a *API) pluginsState(ctx context.Context) (pluginsResponse, error) {
	s, err := a.ngrokSetting(ctx)
	if err != nil {
		return pluginsResponse{}, err
	}
	return pluginsResponse{
		PublicBaseURL: a.publicBaseURL,
		Ngrok: ngrokInfo{
			Status: a.tunnel.Status(), Configured: s.Authtoken != "", Domain: s.Domain, AutoConnect: s.AutoConnect,
		},
	}, nil
}

func (a *API) respondPlugins(c *gin.Context, status int) {
	state, err := a.pluginsState(c.Request.Context())
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(status, state)
}

// GET /plugins shows every signed-in user what share links can use. The authtoken never leaves
// the server.
func (a *API) getPlugins(c *gin.Context) { a.respondPlugins(c, http.StatusOK) }

type putNgrokRequest struct {
	Authtoken   string `json:"authtoken"` // empty keeps the saved one
	Domain      string `json:"domain"`
	AutoConnect *bool  `json:"auto_connect"`
}

// PUT /plugins/ngrok {authtoken, domain, auto_connect} saves the settings and connects.
func (a *API) putNgrok(c *gin.Context) {
	var req putNgrokRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	s, err := a.ngrokSetting(ctx)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}

	fields := httpx.FieldErrors{}
	token := strings.TrimSpace(req.Authtoken)
	switch {
	case token == "" && s.Authtoken == "":
		fields["authtoken"] = "Paste your ngrok authtoken."
	case len(token) > 200 || strings.ContainsAny(token, " \t\r\n"):
		fields["authtoken"] = "That does not look like an ngrok authtoken."
	}
	domain := strings.ToLower(strings.TrimSpace(req.Domain))
	domain = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(domain, "https://"), "http://"), "/")
	if domain != "" && (len(domain) > 253 || !ngrokDomainRe.MatchString(domain)) {
		fields["domain"] = "Use a domain name only, such as my-team.ngrok-free.app."
	}
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	if token != "" {
		s.Authtoken = ngrokBox(a.jwtSecret).Seal(token)
	}
	s.Domain = domain
	if req.AutoConnect != nil {
		s.AutoConnect = *req.AutoConnect
	}
	a.connectNgrok(c, s)
}

// POST /plugins/ngrok/connect reconnects with the saved settings.
func (a *API) connectNgrokRoute(c *gin.Context) {
	s, err := a.ngrokSetting(c.Request.Context())
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	if s.Authtoken == "" {
		httpx.Validation(c, httpx.FieldErrors{"authtoken": "Paste your ngrok authtoken."})
		return
	}
	a.connectNgrok(c, s)
}

// connectNgrok opens the tunnel and saves s with Enabled set to whether it came up. A failed
// connection is not an API error: the response shows the tunnel's error state.
func (a *API) connectNgrok(c *gin.Context, s ngrokSetting) {
	ctx := c.Request.Context()
	u := auth.CurrentUser(c)
	token, err := ngrokBox(a.jwtSecret).Open(s.Authtoken)
	if err != nil {
		httpx.Validation(c, httpx.FieldErrors{"authtoken": "The saved authtoken can no longer be read (JWT_SECRET changed). Paste it again."})
		return
	}
	status := a.tunnel.Connect(context.WithoutCancel(ctx), tunnel.Options{Authtoken: token, Domain: s.Domain})
	s.Enabled = status.State == tunnel.StateConnected
	if err := a.store.PutSetting(ctx, ngrokSettingKey, s, u.ID); err != nil {
		httpx.FromErr(c, err)
		return
	}
	a.log.Info("ngrok connect", "by", u.ID, "state", status.State)
	a.respondPlugins(c, http.StatusOK)
}

// POST /plugins/ngrok/disconnect. Links through the tunnel stop working until it reconnects.
func (a *API) disconnectNgrok(c *gin.Context) {
	ctx := c.Request.Context()
	s, err := a.ngrokSetting(ctx)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	a.tunnel.Disconnect()
	s.Enabled = false
	if err := a.store.PutSetting(ctx, ngrokSettingKey, s, auth.CurrentUser(c).ID); err != nil {
		httpx.FromErr(c, err)
		return
	}
	a.log.Info("ngrok disconnected", "by", auth.CurrentUser(c).ID)
	a.respondPlugins(c, http.StatusOK)
}

// DELETE /plugins/ngrok disconnects and forgets the authtoken.
func (a *API) deleteNgrok(c *gin.Context) {
	ctx := c.Request.Context()
	a.tunnel.Disconnect()
	if err := a.store.PutSetting(ctx, ngrokSettingKey, ngrokSetting{AutoConnect: true}, auth.CurrentUser(c).ID); err != nil {
		httpx.FromErr(c, err)
		return
	}
	a.log.Info("ngrok authtoken removed", "by", auth.CurrentUser(c).ID)
	a.respondPlugins(c, http.StatusOK)
}

// StartPlugins reconnects ngrok when the server starts, if it was connected before and set to
// connect on start. It blocks while connecting, so call it in a goroutine.
func StartPlugins(ctx context.Context, d Deps) {
	if d.Tunnel == nil || d.Store == nil {
		return
	}
	log := d.Log
	if log == nil {
		log = slog.Default()
	}
	var s ngrokSetting
	if err := d.Store.GetSetting(ctx, ngrokSettingKey, &s); err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			log.Warn("reading ngrok settings", "err", err)
		}
		return
	}
	if !s.Enabled || !s.AutoConnect || s.Authtoken == "" {
		return
	}
	token, err := ngrokBox(d.Config.JWTSecret).Open(s.Authtoken)
	if err != nil {
		log.Warn("ngrok authtoken cannot be decrypted (JWT_SECRET changed?); paste it again on the Plugin page")
		return
	}
	log.Info("connecting ngrok")
	d.Tunnel.Connect(ctx, tunnel.Options{Authtoken: token, Domain: s.Domain})
}

// GET /plugins
func (p *pages) pluginsPage(c *gin.Context) {
	p.render(c, http.StatusOK, "plugins", pageData{
		Title: "Plugin", Active: "plugins", Page: "plugins",
		Crumbs: []crumb{{Label: "Plugin"}},
	})
}
