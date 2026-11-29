package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"swagger-hub/internal/store"
)

func TestProjectsPageShell(t *testing.T) {
	s := newTestServer(t)
	s.createUser("dev@example.com", "s3cret-pass", store.RoleDeveloper, store.StatusActive)
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)

	anon := s.client()
	res := anon.do(http.MethodGet, "/projects?view=list", nil)
	if res.Code != http.StatusFound || res.Header().Get("Location") != "/login?next=%2Fprojects%3Fview%3Dlist" {
		t.Fatalf("anonymous = %d %s", res.Code, res.Header().Get("Location"))
	}

	dev := s.client()
	dev.login("dev@example.com", "s3cret-pass")
	res = dev.do(http.MethodGet, "/projects", nil)
	body := res.Body.String()
	if res.Code != 200 || !strings.HasPrefix(res.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("projects = %d %s", res.Code, res.Header().Get("Content-Type"))
	}
	for _, want := range []string{
		"<title>Project List · Swagger Hub</title>",
		`class="nav-item aurora-ring is-active" aria-current="page"`,
		`id="import-modal"`, `data-action="import"`, `id="cmdk"`, "/static/js/shell.js",
		"/static/js/pages/projects.js", `id="projects-root"`,
		`<span class="sidebar-label">Project List</span>`, `md:pl-16 lg:pl-sidebar`, `aria-label="Import API (JSON)"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
	csp := res.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-inline") ||
		!strings.Contains(csp, "font-src 'self';") || !strings.Contains(csp, "style-src 'self';") {
		t.Errorf("CSP = %q", csp)
	}
	// Fonts and icons are self-hosted: no page loads anything from Google.
	if strings.Contains(body, "googleapis") || strings.Contains(body, "gstatic") || strings.Contains(csp, "google") {
		t.Error("page still loads Google Fonts")
	}
	if res.Header().Get("X-Frame-Options") != "DENY" || res.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing security headers")
	}

	// Boot data is valid JSON carrying the user, without secrets.
	m := regexp.MustCompile(`(?s)<script id="boot" type="application/json">(.*?)</script>`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no boot script")
	}
	var boot struct {
		User struct {
			Name, Role string
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(m[1]), &boot); err != nil {
		t.Fatalf("boot JSON %q: %v", m[1], err)
	}
	if boot.User.Role != store.RoleDeveloper || boot.User.Name == "" || strings.Contains(m[1], "password") {
		t.Fatalf("boot = %s", m[1])
	}

	// Viewers get the shell without import controls.
	viewer := s.client()
	viewer.login("viewer@example.com", "s3cret-pass")
	body = viewer.do(http.MethodGet, "/projects", nil).Body.String()
	if strings.Contains(body, `id="import-modal"`) || strings.Contains(body, `data-action="import"`) {
		t.Error("viewer sees import controls")
	}
}

func TestBootEscapesUserData(t *testing.T) {
	s := newTestServer(t)
	u := s.createUser("dev@example.com", "s3cret-pass", store.RoleDeveloper, store.StatusActive)
	evil := `</script><script>alert(1)</script>`
	if _, err := s.store.UpdateUser(t.Context(), u.ID, store.UserUpdate{Name: &evil}); err != nil {
		t.Fatal(err)
	}
	c := s.client()
	c.login("dev@example.com", "s3cret-pass")
	body := c.do(http.MethodGet, "/projects", nil).Body.String()
	if strings.Contains(body, "<script>alert(1)") {
		t.Fatal("user name not escaped")
	}
}

func TestStaticFiles(t *testing.T) {
	s := newTestServer(t)
	c := s.client()
	res := c.do(http.MethodGet, "/static/js/api.js", nil)
	if res.Code != 200 || !strings.Contains(res.Header().Get("Content-Type"), "javascript") || res.Header().Get("Cache-Control") == "" {
		t.Fatalf("api.js = %d %q", res.Code, res.Header().Get("Content-Type"))
	}
	for _, f := range []string{"inter-latin", "inter-latin-ext", "jetbrains-mono-latin", "jetbrains-mono-latin-ext", "material-symbols-outlined"} {
		if res := c.do(http.MethodGet, "/static/fonts/"+f+".woff2", nil); res.Code != 200 || res.Header().Get("Content-Type") != "font/woff2" {
			t.Errorf("%s = %d %q", f, res.Code, res.Header().Get("Content-Type"))
		}
	}
	for _, path := range []string{"/static/", "/static/js", "/static/../embed.go", "/static/js/missing.js", "/static/%2e%2e/embed.go"} {
		if res := c.do(http.MethodGet, path, nil); res.Code != http.StatusNotFound {
			t.Errorf("%s = %d", path, res.Code)
		}
	}
}

func TestLoginPage(t *testing.T) {
	s := newTestServer(t)
	s.createUser("dev@example.com", "s3cret-pass", store.RoleDeveloper, store.StatusActive)
	c := s.client()

	if res := c.do(http.MethodGet, "/", nil); res.Code != http.StatusFound || res.Header().Get("Location") != "/dashboard" {
		t.Fatalf("/ = %d %s", res.Code, res.Header().Get("Location"))
	}

	res := c.do(http.MethodGet, "/login?next=%2Fprojects%3Fview%3Dlist", nil)
	body := res.Body.String()
	if res.Code != 200 || !strings.Contains(body, `id="login-form"`) || !strings.Contains(body, "/static/js/pages/login.js") {
		t.Fatalf("login = %d", res.Code)
	}
	if strings.Contains(body, `id="sidebar"`) || strings.Contains(body, "shell.js") {
		t.Error("login page renders the app shell")
	}
	if !strings.Contains(body, `"next":"/projects?view=list"`) {
		t.Errorf("boot next missing in %s", body)
	}

	// Off-site next values fall back to the dashboard.
	for _, next := range []string{"https://evil.example", "//evil.example", `/\evil.example`} {
		body := c.do(http.MethodGet, "/login?next="+url.QueryEscape(next), nil).Body.String()
		if !strings.Contains(body, `"next":"/dashboard"`) {
			t.Errorf("next %q not sanitized", next)
		}
	}

	// Signed-in users skip the form.
	c.login("dev@example.com", "s3cret-pass")
	res = c.do(http.MethodGet, "/login?next=%2Fprojects", nil)
	if res.Code != http.StatusFound || res.Header().Get("Location") != "/projects" {
		t.Fatalf("signed-in login = %d %s", res.Code, res.Header().Get("Location"))
	}
	res = c.do(http.MethodGet, "/login?next=//evil.example", nil)
	if res.Header().Get("Location") != "/dashboard" {
		t.Fatalf("signed-in off-site next = %s", res.Header().Get("Location"))
	}
}

func TestDashboardPage(t *testing.T) {
	s := newTestServer(t)
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	c := s.client()
	if res := c.do(http.MethodGet, "/dashboard", nil); res.Code != http.StatusFound {
		t.Fatalf("anonymous dashboard = %d", res.Code)
	}
	c.login("viewer@example.com", "s3cret-pass")
	res := c.do(http.MethodGet, "/dashboard", nil)
	body := res.Body.String()
	if res.Code != 200 || !strings.Contains(body, "/static/js/pages/dashboard.js") {
		t.Fatalf("dashboard = %d", res.Code)
	}
	for _, key := range []string{"projects", "endpoints", "recent_imports", "active_environments"} {
		if !strings.Contains(body, `data-metric="`+key+`"`) {
			t.Errorf("missing metric card %s", key)
		}
	}
	if !strings.Contains(body, "Welcome back, User") {
		t.Error("missing greeting with first name")
	}
	if strings.Contains(body, `data-action="import"`) {
		t.Error("viewer sees import button")
	}
}

func TestProjectDetailPage(t *testing.T) {
	s := newTestServer(t)
	p := s.seedProject("Core Payment API", "postman_basic.json", "postman")
	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	c := s.client()
	path := "/projects/" + itoa(p.ID)
	if res := c.do(http.MethodGet, path, nil); res.Code != http.StatusFound {
		t.Fatalf("anonymous = %d", res.Code)
	}
	// Signed-out visitors go to login first, so project IDs are not revealed.
	if res := c.do(http.MethodGet, "/projects/999999", nil); res.Code != http.StatusFound {
		t.Fatalf("anonymous missing = %d", res.Code)
	}

	c.login("viewer@example.com", "s3cret-pass")
	res := c.do(http.MethodGet, path, nil)
	body := res.Body.String()
	if res.Code != 200 {
		t.Fatalf("detail = %d", res.Code)
	}
	for _, want := range []string{
		"<title>Core Payment API · Swagger Hub</title>", "/static/js/pages/project-detail.js",
		`"project_id":` + itoa(p.ID), `href="/projects"`, `id="panel-api"`, `id="panel-env"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("detail page missing %q", want)
		}
	}
	if strings.Contains(body, `data-action="import"`) {
		t.Error("viewer sees re-import")
	}

	for _, missing := range []string{"/projects/999999", "/projects/abc", "/no-such-page"} {
		res := c.do(http.MethodGet, missing, nil)
		if res.Code != http.StatusNotFound || !strings.Contains(res.Body.String(), "This page doesn’t exist") {
			t.Errorf("%s = %d", missing, res.Code)
		}
	}
	if res := c.do(http.MethodGet, "/api/v1/nope", nil); res.Code != http.StatusNotFound || !strings.Contains(res.Body.String(), `"not_found"`) {
		t.Errorf("api 404 = %d %s", res.Code, res.Body.String())
	}
}

func TestUsersPage(t *testing.T) {
	s := newTestServer(t)
	s.createUser("admin@example.com", "s3cret-pass", store.RoleAdmin, store.StatusActive)
	dev := s.createUser("dev@example.com", "s3cret-pass", store.RoleDeveloper, store.StatusActive)

	if res := s.client().do(http.MethodGet, "/users", nil); res.Code != http.StatusFound {
		t.Fatalf("anonymous = %d", res.Code)
	}

	admin := s.client()
	admin.login("admin@example.com", "s3cret-pass")
	res := admin.do(http.MethodGet, "/users", nil)
	body := res.Body.String()
	if res.Code != 200 {
		t.Fatalf("users = %d", res.Code)
	}
	for _, want := range []string{
		"<title>User List · Swagger Hub</title>", "/static/js/pages/users.js", `id="users-root"`,
		`id="user-search"`, `data-action="add-user"`, `href="/users" title="User List" class="nav-item aurora-ring is-active"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("admin page missing %q", want)
		}
	}

	devClient := s.client()
	devClient.login("dev@example.com", "s3cret-pass")
	res = devClient.do(http.MethodGet, "/users", nil)
	if res.Code != 200 || strings.Contains(res.Body.String(), `data-action="add-user"`) {
		t.Errorf("developer page = %d, add button shown = %v", res.Code, strings.Contains(res.Body.String(), `data-action="add-user"`))
	}

	// A deactivated user's next page request sends them back to login.
	if r := admin.do(http.MethodPatch, "/api/v1/users/"+itoa(dev.ID), map[string]string{"status": store.StatusInactive}); r.Code != 200 {
		t.Fatalf("deactivate = %d %s", r.Code, r.Body.String())
	}
	if res := devClient.do(http.MethodGet, "/users", nil); res.Code != http.StatusFound {
		t.Errorf("deactivated page request = %d", res.Code)
	}
}

func TestProfilePage(t *testing.T) {
	s := newTestServer(t)
	s.createUser("dev@example.com", "s3cret-pass", store.RoleDeveloper, store.StatusActive)

	if res := s.client().do(http.MethodGet, "/settings/profile", nil); res.Code != http.StatusFound {
		t.Fatalf("anonymous = %d", res.Code)
	}

	c := s.client()
	c.login("dev@example.com", "s3cret-pass")
	if res := c.do(http.MethodGet, "/settings", nil); res.Code != http.StatusFound || res.Header().Get("Location") != "/settings/profile" {
		t.Errorf("/settings = %d %s", res.Code, res.Header().Get("Location"))
	}
	if r := c.do(http.MethodPatch, "/api/v1/me", map[string]any{
		"name": `Dev <b>"Q"</b>`, "avatar_url": "https://example.com/a.png",
		"preferences": map[string]any{"default_env": "Staging", "json_indent": 4},
	}); r.Code != 200 {
		t.Fatalf("patch me = %d %s", r.Code, r.Body.String())
	}

	res := c.do(http.MethodGet, "/settings/profile", nil)
	body := res.Body.String()
	if res.Code != 200 {
		t.Fatalf("profile = %d", res.Code)
	}
	for _, want := range []string{
		"<title>Setting Profile · Swagger Hub</title>", "/static/js/pages/profile.js",
		`href="/settings/profile" title="Setting Profile" class="nav-item aurora-ring is-active"`,
		`id="profile-form"`, `id="password-form"`, `id="prefs-form"`,
		`value="Dev &lt;b&gt;&#34;Q&#34;&lt;/b&gt;"`, `value="dev@example.com"`,
		`src="https://example.com/a.png"`, `value="Staging"`,
		`name="json_indent" value="4" class="mt-1 accent-indigo-600" checked`,
		`data-user-avatar`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("profile page missing %q", want)
		}
	}
	if strings.Contains(body, `<b>"Q"</b>`) {
		t.Error("name is not escaped")
	}
}

func TestSidebarCollapsedFromCookie(t *testing.T) {
	s := newTestServer(t)
	s.createUser("dev@example.com", "s3cret-pass", store.RoleDeveloper, store.StatusActive)
	c := s.client()
	c.login("dev@example.com", "s3cret-pass")

	body := c.do(http.MethodGet, "/projects", nil).Body.String()
	if strings.Contains(body, `class="sidebar-collapsed"`) || !strings.Contains(body, `aria-label="Collapse sidebar"`) {
		t.Error("sidebar should render open without the cookie")
	}

	c.extra = []*http.Cookie{{Name: sidebarCookie, Value: "collapsed"}}
	body = c.do(http.MethodGet, "/projects", nil).Body.String()
	for _, want := range []string{`<html lang="en" class="sidebar-collapsed">`, `aria-label="Expand sidebar"`, `aria-expanded="false"`, ">left_panel_open<"} {
		if !strings.Contains(body, want) {
			t.Errorf("collapsed page missing %q", want)
		}
	}

	// Any other value is ignored.
	c.extra = []*http.Cookie{{Name: sidebarCookie, Value: `"><script>`}}
	if body = c.do(http.MethodGet, "/projects", nil).Body.String(); strings.Contains(body, "sidebar-collapsed") {
		t.Error("unexpected cookie value should not collapse the sidebar")
	}
}
