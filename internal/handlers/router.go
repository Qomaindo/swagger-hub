// Package handlers wires HTTP routes: HTML pages and the /api/v1 JSON API.
package handlers

import (
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/config"
	"swagger-hub/internal/httpx"
	mailer "swagger-hub/internal/mail"
	"swagger-hub/internal/proxy"
	"swagger-hub/internal/service"
	"swagger-hub/internal/store"
	"swagger-hub/internal/tunnel"
	"swagger-hub/web"
)

// Deps are the shared dependencies handlers need.
type Deps struct {
	Config       config.Config
	Log          *slog.Logger
	Store        *store.Store
	Auth         *auth.Auth
	LoginLimiter *auth.Limiter
	// ProxyLimiter limits Try It Out requests per user. Nil builds one from Config.ProxyRateLimit.
	ProxyLimiter *auth.Limiter
	// Mailer sends password reset emails. Nil builds an SMTP sender when SMTP_HOST is set.
	Mailer mailer.Sender
	// Samples holds downloadable sample documents served at /samples/:file.
	Samples fs.FS
	// Templates and Static default to the embedded web files (read from disk in development).
	Templates fs.FS
	Static    fs.FS
	// Tunnel is the ngrok plugin. Nil gets a manager that opens real ngrok tunnels.
	Tunnel *tunnel.Manager
}

// API holds the JSON API handlers.
type API struct {
	store    *store.Store
	auth     *auth.Auth
	importer *service.Importer
	proxy    *proxy.Proxy
	log      *slog.Logger
	// results keeps recent proxy responses so their caller can share them.
	results *resultCache
	// proxyLimiter limits Try It Out requests per user (nil: no limit).
	proxyLimiter *auth.Limiter
	// mailer sends password reset links (nil: reset by email is off).
	mailer        mailer.Sender
	tunnel        *tunnel.Manager
	publicBaseURL string
	jwtSecret     string
}

// NewRouter builds the Gin engine with middleware and all routes.
func NewRouter(d Deps) *gin.Engine {
	if d.Config.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	}
	if d.LoginLimiter == nil {
		d.LoginLimiter = auth.NewLimiter(5)
	}
	if d.ProxyLimiter == nil && d.Config.ProxyRateLimit > 0 {
		d.ProxyLimiter = auth.NewLimiter(d.Config.ProxyRateLimit)
	}
	if d.Mailer == nil && d.Config.MailEnabled() {
		if s, err := mailer.NewSMTP(d.Config.SMTP); err != nil {
			d.Log.Error("password reset email is off", "err", err)
		} else {
			d.Mailer = s
		}
	}
	if d.Mailer != nil && d.Config.PublicBaseURL == "" {
		d.Log.Warn("SMTP is set but PUBLIC_BASE_URL is not: password reset emails stay off, because their links need the server's public address")
	}

	if d.Log == nil {
		d.Log = slog.Default()
	}
	dev := d.Config.AppEnv == config.EnvDevelopment
	if d.Templates == nil {
		d.Templates = web.Templates(dev)
	}
	if d.Static == nil {
		d.Static = web.Static(dev)
	}
	if d.Tunnel == nil {
		d.Tunnel = tunnel.New(tunnel.Ngrok, d.Log)
	}

	r := gin.New()
	r.Use(httpx.RequestID(), httpx.Logger(d.Log), gin.Recovery(), securityHeaders())
	// X-Forwarded-For is only believed from TRUSTED_PROXIES and read right to left, so clients cannot
	// spoof their address. Without it every client behind nginx would share one login limit.
	var trusted []string
	if len(d.Config.TrustedProxies) > 0 {
		trusted = d.Config.TrustedProxies
	}
	if err := r.SetTrustedProxies(trusted); err != nil {
		d.Log.Error("invalid trusted proxies; trusting none", slog.Any("err", err))
		_ = r.SetTrustedProxies(nil)
	}

	r.GET("/samples/:file", sampleFile(d.Samples))
	r.GET("/static/*filepath", staticCache(dev), staticFile(d.Static))
	r.GET("/healthz", healthz(d.Store, d.Log))

	api := &API{
		store:         d.Store,
		auth:          d.Auth,
		importer:      service.NewImporter(d.Store),
		proxy:         proxy.New(proxy.Options{Timeout: d.Config.ProxyTimeout, AllowPrivate: d.Config.ProxyAllowPrivate}),
		log:           d.Log,
		results:       newResultCache(),
		proxyLimiter:  d.ProxyLimiter,
		mailer:        d.Mailer,
		tunnel:        d.Tunnel,
		publicBaseURL: d.Config.PublicBaseURL,
		jwtSecret:     d.Config.JWTSecret,
	}

	v1 := r.Group("/api/v1", d.Auth.LoadUser(), auth.RequireXHR(), noStore())
	v1.POST("/auth/login", d.LoginLimiter.Middleware(), api.login)
	v1.POST("/auth/logout", api.logout)
	// Password reset by email (when SMTP and PUBLIC_BASE_URL are set). Limited per client address.
	v1.POST("/auth/forgot", auth.NewLimiter(5).MiddlewareWith("Too many reset requests. Please wait a minute and try again."), api.forgotPassword)
	v1.POST("/auth/reset", auth.NewLimiter(10).MiddlewareWith("Too many attempts. Please wait a minute and try again."), api.resetPassword)

	authed := v1.Group("", auth.RequireAPI())
	authed.GET("/me", api.getMe)
	authed.PATCH("/me", api.patchMe)
	authed.POST("/me/password", api.changePassword)

	// Project routes check membership (see access.go): member = any role in the project,
	// editor = the editor role. Admins pass both. Import checks inside, since the project
	// comes from the body.
	admins := auth.RequireRole(store.RoleAdmin)
	member := api.requireProject(false)
	editor := api.requireProject(true)
	authed.GET("/projects", api.listProjects)
	authed.GET("/projects/:id", member, api.getProject)
	authed.PATCH("/projects/:id", editor, api.patchProject)
	authed.DELETE("/projects/:id", admins, api.deleteProject)
	authed.GET("/projects/:id/endpoints", member, api.listEndpoints)
	authed.POST("/projects/:id/endpoints", editor, api.createEndpoint)
	authed.PUT("/projects/:id/endpoints/:epId", editor, api.updateEndpoint)
	authed.DELETE("/projects/:id/endpoints/:epId", editor, api.deleteEndpoint)
	authed.GET("/projects/:id/endpoints/:epId/history", member, api.listHistory)
	authed.DELETE("/projects/:id/endpoints/:epId/history", member, api.clearHistory)
	authed.GET("/history/:historyId", api.getHistory)
	authed.GET("/projects/:id/export", member, api.exportProject)
	authed.POST("/projects/import/preview", api.previewImport)
	authed.POST("/projects/import", api.importProject)

	authed.GET("/projects/:id/environments", member, api.listEnvs)
	authed.POST("/projects/:id/environments", editor, api.createEnv)
	authed.POST("/projects/:id/environments/import", editor, api.importEnv)
	authed.PUT("/projects/:id/environments/:envId", editor, api.updateEnv)
	authed.DELETE("/projects/:id/environments/:envId", editor, api.deleteEnv)
	// The active environment is shared by everyone on the project, so only editors switch it.
	authed.POST("/projects/:id/environments/:envId/activate", editor, api.activateEnv)

	authed.GET("/projects/:id/members", member, api.listMembers)
	authed.GET("/projects/:id/changes", member, api.listChanges)
	authed.GET("/projects/:id/activity", member, api.listActivity)
	authed.POST("/projects/:id/members", admins, api.addMember)
	authed.PATCH("/projects/:id/members/:userId", admins, api.patchMember)
	authed.DELETE("/projects/:id/members/:userId", admins, api.removeMember)

	authed.GET("/users", api.listUsers)
	authed.POST("/users", admins, api.createUser)
	authed.PATCH("/users/:id", admins, api.patchUser)

	authed.GET("/dashboard/summary", api.dashboardSummary)
	authed.GET("/search", api.search)
	authed.POST("/proxy", api.proxyRequest)

	// Shared responses and plugins (see shares.go, plugins.go).
	authed.POST("/projects/:id/shares", member, api.createShare)
	authed.GET("/shares", api.listShares)
	authed.DELETE("/shares/:shareId", api.revokeShare)
	authed.GET("/plugins", api.getPlugins)
	authed.PUT("/plugins/ngrok", admins, api.putNgrok)
	authed.DELETE("/plugins/ngrok", admins, api.deleteNgrok)
	authed.POST("/plugins/ngrok/connect", admins, api.connectNgrokRoute)
	authed.POST("/plugins/ngrok/disconnect", admins, api.disconnectNgrok)

	pg := newPages(d.Templates, dev, d.Log, d.Store)
	pg.resetEnabled = api.resetEnabled()
	// Shared links open without signing in, here and through the ngrok tunnel.
	r.GET("/s/:token", pg.sharePage)
	d.Tunnel.SetHandler(publicRouter(d, pg, dev))
	r.GET("/", rootPage)
	r.GET("/login", d.Auth.LoadUser(), pg.loginPage)
	r.GET("/forgot-password", d.Auth.LoadUser(), pg.forgotPage)
	r.GET("/reset-password", pg.resetPage)
	html := r.Group("", d.Auth.LoadUser(), auth.RequirePage())
	html.GET("/dashboard", pg.dashboardPage)
	html.GET("/projects", pg.projectsPage)
	html.GET("/projects/:id", pg.projectPage)
	html.GET("/users", pg.usersPage)
	html.GET("/plugins", pg.pluginsPage)
	html.GET("/settings", func(c *gin.Context) { c.Redirect(http.StatusFound, "/settings/profile") })
	html.GET("/settings/profile", pg.profilePage)

	r.NoRoute(d.Auth.LoadUser(), func(c *gin.Context) {
		path := c.Request.URL.Path
		switch {
		case path == "/api" || strings.HasPrefix(path, "/api/"):
			httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Not found.", nil)
		case c.Request.Method == http.MethodGet && !strings.HasPrefix(path, "/static/"):
			pg.notFound(c)
		default:
			c.String(http.StatusNotFound, "404 page not found")
		}
	})

	return r
}

// noStore stops browsers and proxies caching API responses (they contain user data and secrets).
func noStore() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	}
}

// staticFile serves /static/* from fsys. Directories are not listed.
func staticFile(fsys fs.FS) gin.HandlerFunc {
	return func(c *gin.Context) {
		name := strings.TrimPrefix(c.Param("filepath"), "/")
		if info, err := fs.Stat(fsys, name); name == "" || !fs.ValidPath(name) || err != nil || info.IsDir() {
			c.String(http.StatusNotFound, "404 page not found")
			return
		}
		http.ServeFileFS(c.Writer, c.Request, fsys, name)
	}
}

// publicRouter is all the ngrok tunnel serves: shared response links and the static files their
// page uses. Sign-in, the API and every other page answer 404 there, so connecting the tunnel
// never exposes the rest of Swagger Hub.
func publicRouter(d Deps, pg *pages, dev bool) http.Handler {
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.Logger(d.Log.With("via", "tunnel")), gin.Recovery(), securityHeaders())
	_ = r.SetTrustedProxies(nil)
	r.GET("/s/:token", pg.sharePage)
	r.GET("/static/*filepath", staticCache(dev), staticFile(d.Static))
	r.NoRoute(func(c *gin.Context) {
		c.String(http.StatusNotFound, "404 page not found")
	})
	return r
}
