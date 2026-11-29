package handlers

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/store"
)

// pageData is what every page template receives.
type pageData struct {
	Title  string // <title> and header heading
	Active string // sidebar item: dashboard, projects, users, settings
	Page   string // JS module under /static/js/pages/ (without .js); empty for none
	User   *store.User
	// Crumbs is the header breadcrumb; the last one is the current page.
	Crumbs []crumb
	// Boot is serialized into <script id="boot" type="application/json"> for the page JS.
	Boot map[string]any
	// SidebarCollapsed renders the sidebar as an icon rail on large screens. It comes from the
	// sidebarCookie that shell.js sets, so the page arrives already collapsed (no flash).
	SidebarCollapsed bool
	// ProjectRole is the user's role on a project page ("viewer" or "editor"); empty elsewhere.
	ProjectRole string
	// Share is the shared response a /s/ page shows.
	Share *store.ResponseShare
	// ResetEnabled shows "Forgot password?" on the sign-in page (SMTP and PUBLIC_BASE_URL are set).
	ResetEnabled bool
}

// sidebarCookie holds "collapsed" when the user minimized the sidebar. It is a UI preference
// only, readable by JS on purpose.
const sidebarCookie = "sh_sidebar"

type crumb struct {
	Label, Href string
}

func (d pageData) CanEdit() bool {
	return d.User != nil && (d.User.Role == store.RoleAdmin || d.User.Role == store.RoleDeveloper)
}

func (d pageData) IsAdmin() bool { return d.User != nil && d.User.Role == store.RoleAdmin }

// CanEditProject reports whether the user is an editor of the project this page shows.
func (d pageData) CanEditProject() bool { return d.ProjectRole == store.ProjectRoleEditor }

// ShowImport reports whether the page needs the import dialog, to create projects or re-import this one.
func (d pageData) ShowImport() bool { return d.CanEdit() || d.CanEditProject() }

// metric is a dashboard summary card; Key matches the dashboard API's counts.
type metric struct {
	Key, Label, Icon, Tint, Hint string
}

var dashboardMetrics = []metric{
	{"projects", "Projects", "folder_open", "bg-indigo-50 text-indigo-600", "API collections in the hub"},
	{"endpoints", "Endpoints", "route", "bg-emerald-50 text-emerald-600", "Documented across all projects"},
	{"recent_imports", "Imports", "upload_file", "bg-violet-50 text-violet-600", "In the last 7 days"},
	{"active_environments", "Active environments", "dns", "bg-sky-50 text-sky-600", "One active per project"},
}

var templateFuncs = template.FuncMap{
	"initials":         initials,
	"dashboardMetrics": func() []metric { return dashboardMetrics },
	"firstName": func(name string) string {
		if f := strings.Fields(name); len(f) > 0 {
			return f[0]
		}
		return name
	},
	"methodClass": func(m string) string {
		switch m = strings.ToLower(m); m {
		case "get", "post", "put", "patch", "delete", "head", "options":
			return "m-" + m
		}
		return "m-other"
	},
	"statusTone": func(status int) string {
		switch {
		case status >= 200 && status < 300:
			return "border-emerald-200 bg-emerald-50 text-emerald-700"
		case status >= 300 && status < 400:
			return "border-sky-200 bg-sky-50 text-sky-700"
		}
		return "border-rose-200 bg-rose-50 text-rose-700"
	},
	"datetime": func(t time.Time) string { return t.UTC().Format("2 Jan 2006, 15:04 UTC") },
	"isoTime":  func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
	"bytes": func(n int) string {
		switch {
		case n < 1024:
			return fmt.Sprintf("%d B", n)
		case n < 1<<20:
			return fmt.Sprintf("%.1f KB", float64(n)/1024)
		}
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	},
	"roleLabel": func(r string) string {
		if r == "" {
			return ""
		}
		return strings.ToUpper(r[:1]) + r[1:]
	},
}

// initials returns up to two letters for an avatar placeholder.
func initials(name string) string {
	var out []rune
	for _, f := range strings.Fields(name) {
		r := []rune(f)
		if len(r) > 0 && unicode.IsLetter(r[0]) {
			out = append(out, unicode.ToUpper(r[0]))
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "?"
	}
	return string(out)
}

// pages parses each page together with its layout and partials. With reload set (development)
// templates are parsed on every request; otherwise once and cached.
type pages struct {
	fsys   fs.FS
	reload bool
	log    *slog.Logger
	store  *store.Store
	// set when SMTP and PUBLIC_BASE_URL are configured
	resetEnabled bool

	mu    sync.Mutex
	cache map[string]*template.Template
}

func newPages(fsys fs.FS, reload bool, log *slog.Logger, st *store.Store) *pages {
	return &pages{fsys: fsys, reload: reload, log: log, store: st, cache: map[string]*template.Template{}}
}

// layoutFor returns the layout a page renders into. The login page has no app shell.
func layoutFor(page string) string {
	switch page {
	case "login", "forgot_password", "reset_password":
		return "auth_layout.html"
	case "share", "share_missing":
		return "share_layout.html" // public pages: no app shell, no user
	}
	return "layout.html"
}

func (p *pages) template(page string) (*template.Template, error) {
	if !p.reload {
		p.mu.Lock()
		defer p.mu.Unlock()
		if t, ok := p.cache[page]; ok {
			return t, nil
		}
	}
	layout := layoutFor(page)
	t, err := template.New(layout).Funcs(templateFuncs).ParseFS(p.fsys, layout, "partials/*.html", "pages/"+page+".html")
	if err != nil {
		return nil, fmt.Errorf("parse page %s: %w", page, err)
	}
	if !p.reload {
		p.cache[page] = t
	}
	return t, nil
}

// render writes a full HTML page. Rendering goes to a buffer first so a template error becomes a
// clean 500 instead of half a page.
func (p *pages) render(c *gin.Context, status int, page string, data pageData) {
	if data.User == nil {
		data.User = auth.CurrentUser(c)
	}
	boot := map[string]any{}
	for k, v := range data.Boot {
		boot[k] = v
	}
	if u := data.User; u != nil {
		boot["user"] = map[string]any{
			"id": u.ID, "name": u.Name, "email": u.Email, "role": u.Role,
			"avatar_url": u.AvatarURL, "preferences": u.Preferences,
		}
	}
	data.Boot = boot
	if v, err := c.Cookie(sidebarCookie); err == nil && v == "collapsed" {
		data.SidebarCollapsed = true
	}

	t, err := p.template(page)
	var buf bytes.Buffer
	if err == nil {
		err = t.ExecuteTemplate(&buf, layoutFor(page), data)
	}
	if err != nil {
		p.log.Error("render page", "page", page, "err", err)
		c.String(http.StatusInternalServerError, "Something went wrong rendering this page.")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(status, "text/html; charset=utf-8", buf.Bytes())
}

// GET /login. A signed-in user goes straight to ?next= (same-origin paths only) or the dashboard.
func (p *pages) loginPage(c *gin.Context) {
	next := auth.SafeNext(c.Query("next"), "/dashboard")
	if auth.CurrentUser(c) != nil {
		c.Redirect(http.StatusFound, next)
		return
	}
	p.render(c, http.StatusOK, "login", pageData{
		Title: "Sign in", Page: "login",
		ResetEnabled: p.resetEnabled,
		Boot:         map[string]any{"next": next},
	})
}

// GET /forgot-password. Without mail set up it says to ask an admin instead.
func (p *pages) forgotPage(c *gin.Context) {
	if auth.CurrentUser(c) != nil {
		c.Redirect(http.StatusFound, "/settings/profile")
		return
	}
	p.render(c, http.StatusOK, "forgot_password", pageData{Title: "Forgot password", Page: "forgot-password", ResetEnabled: p.resetEnabled})
}

// GET /reset-password#token=... The token is in the fragment, so the server never sees it here.
// The page posts it to /api/v1/auth/reset.
func (p *pages) resetPage(c *gin.Context) {
	c.Header("Referrer-Policy", "no-referrer")
	p.render(c, http.StatusOK, "reset_password", pageData{Title: "Choose a new password", Page: "reset-password", ResetEnabled: p.resetEnabled})
}

// GET / goes to the dashboard, which sends anonymous visitors to /login.
func rootPage(c *gin.Context) {
	c.Redirect(http.StatusFound, "/dashboard")
}

// GET /dashboard
func (p *pages) dashboardPage(c *gin.Context) {
	p.render(c, http.StatusOK, "dashboard", pageData{
		Title: "Dashboard", Active: "dashboard", Page: "dashboard",
		Crumbs: []crumb{{Label: "Dashboard"}},
	})
}

// GET /projects
func (p *pages) projectsPage(c *gin.Context) {
	p.render(c, http.StatusOK, "projects", pageData{
		Title: "Project List", Active: "projects", Page: "projects",
		Crumbs: []crumb{{Label: "Project List"}},
	})
}

// GET /users. Everyone signed in sees the list, only admins see the actions.
func (p *pages) usersPage(c *gin.Context) {
	p.render(c, http.StatusOK, "users", pageData{
		Title: "User List", Active: "users", Page: "users",
		Crumbs: []crumb{{Label: "User List"}},
	})
}

// GET /settings/profile. The forms are filled in on the server so they never flash empty.
func (p *pages) profilePage(c *gin.Context) {
	p.render(c, http.StatusOK, "profile", pageData{
		Title: "Setting Profile", Active: "settings", Page: "profile",
		Crumbs: []crumb{{Label: "Settings"}, {Label: "Profile"}},
	})
}

// GET /projects/:id. The page JS loads the data. A user who may not see the project gets the
// same 404 as for a missing one.
func (p *pages) projectPage(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		p.notFound(c)
		return
	}
	u := auth.CurrentUser(c)
	role, err := effectiveProjectRole(c.Request.Context(), p.store, u, id)
	if err == nil && role == "" {
		p.notFound(c)
		return
	}
	var proj *store.Project
	if err == nil {
		proj, err = p.store.GetProject(c.Request.Context(), id)
	}
	if errors.Is(err, store.ErrNotFound) {
		p.notFound(c)
		return
	}
	if err != nil {
		p.log.Error("load project page", "project_id", id, "err", err)
		c.String(http.StatusInternalServerError, "Something went wrong loading this project.")
		return
	}
	p.render(c, http.StatusOK, "project_detail", pageData{
		Title: proj.Name, Active: "projects", Page: "project-detail",
		Crumbs: []crumb{{Label: "Project List", Href: "/projects"}, {Label: proj.Name}},
		Boot: map[string]any{
			"project_id": proj.ID, "project_role": role, "can_manage": u.Role == store.RoleAdmin,
		},
		ProjectRole: role,
	})
}

// notFound renders the 404 page inside the app shell for signed-in users, plain text otherwise.
func (p *pages) notFound(c *gin.Context) {
	if auth.CurrentUser(c) == nil {
		c.String(http.StatusNotFound, "404 page not found")
		return
	}
	p.render(c, http.StatusNotFound, "not_found", pageData{Title: "Page not found", Crumbs: []crumb{{Label: "Not found"}}})
}

// securityHeaders applies to every response. The CSP allows only same-origin scripts (no inline
// script), styles and fonts (self-hosted in /static), and https avatars.
func securityHeaders() gin.HandlerFunc {
	csp := strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self'",
		"font-src 'self'",
		"img-src 'self' data: https:",
		"connect-src 'self'",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; ")
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		c.Next()
	}
}

// staticCache lets browsers reuse assets briefly; in development they always revalidate.
func staticCache(dev bool) gin.HandlerFunc {
	value := "public, max-age=300"
	if dev {
		value = "no-cache"
	}
	return func(c *gin.Context) {
		c.Header("Cache-Control", value)
		c.Next()
	}
}
