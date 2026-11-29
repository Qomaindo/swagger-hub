package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/store"
)

type fakeUsers map[int64]*store.User

func (f fakeUsers) GetUserByID(_ context.Context, id int64) (*store.User, error) {
	if id == 500 {
		return nil, errors.New("db down")
	}
	if u, ok := f[id]; ok {
		return u, nil
	}
	return nil, store.ErrNotFound
}

func setup() (*Auth, *gin.Engine) {
	gin.SetMode(gin.TestMode)
	users := fakeUsers{
		1: {ID: 1, Name: "Admin", Role: store.RoleAdmin, Status: store.StatusActive},
		2: {ID: 2, Name: "Viewer", Role: store.RoleViewer, Status: store.StatusActive},
		3: {ID: 3, Name: "Gone", Role: store.RoleAdmin, Status: store.StatusInactive},
	}
	a := New(testSecret, users, false)

	r := gin.New()
	r.Use(a.LoadUser())
	r.POST("/login/:id", func(c *gin.Context) {
		var id int64
		for _, ch := range c.Param("id") {
			id = id*10 + int64(ch-'0')
		}
		if err := a.StartSession(c, id); err != nil {
			c.Status(500)
			return
		}
		c.Status(204)
	})
	r.GET("/page", RequirePage(), func(c *gin.Context) { c.String(200, CurrentUser(c).Name) })
	api := r.Group("/api", RequireAPI(), RequireXHR())
	api.GET("/me", func(c *gin.Context) { c.String(200, CurrentUser(c).Name) })
	api.POST("/thing", func(c *gin.Context) { c.Status(201) })
	api.DELETE("/admin", RequireRole(store.RoleAdmin), func(c *gin.Context) { c.Status(204) })
	return a, r
}

func sessionCookie(t *testing.T, r *gin.Engine, id string) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/login/"+id, nil))
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName {
			return c
		}
	}
	t.Fatal("no session cookie set")
	return nil
}

func do(r *gin.Engine, method, path string, cookie *http.Cookie, xhr bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if xhr {
		req.Header.Set("X-Requested-With", XHRHeaderValue)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func clearedCookie(w *httptest.ResponseRecorder) bool {
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName && c.MaxAge < 0 {
			return true
		}
	}
	return false
}

func TestSessionCookieAttributes(t *testing.T) {
	_, r := setup()
	c := sessionCookie(t, r, "1")
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Secure || c.MaxAge <= 0 {
		t.Errorf("cookie = %+v", c)
	}

	secure := New(testSecret, fakeUsers{}, true)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	if err := secure.StartSession(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if !w.Result().Cookies()[0].Secure {
		t.Error("production cookie must be Secure")
	}
}

func TestRequirePageAndAPI(t *testing.T) {
	_, r := setup()

	w := do(r, http.MethodGet, "/page?tab=env", nil, false)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/login?next=%2Fpage%3Ftab%3Denv" {
		t.Errorf("anonymous page = %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := do(r, http.MethodGet, "/api/me", nil, true); w.Code != http.StatusUnauthorized ||
		!strings.Contains(w.Body.String(), `"code":"unauthorized"`) {
		t.Errorf("anonymous api = %d %s", w.Code, w.Body.String())
	}

	admin := sessionCookie(t, r, "1")
	if w := do(r, http.MethodGet, "/page", admin, false); w.Code != 200 || w.Body.String() != "Admin" {
		t.Errorf("logged-in page = %d %s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodGet, "/api/me", admin, false); w.Code != 200 {
		t.Errorf("GET without XHR header should pass: %d", w.Code)
	}
}

func TestInvalidSessionsAreCleared(t *testing.T) {
	_, r := setup()

	inactive := sessionCookie(t, r, "3")
	w := do(r, http.MethodGet, "/api/me", inactive, true)
	if w.Code != http.StatusUnauthorized || !clearedCookie(w) {
		t.Errorf("inactive user = %d cleared=%v", w.Code, clearedCookie(w))
	}

	deleted := sessionCookie(t, r, "99")
	if w := do(r, http.MethodGet, "/api/me", deleted, true); w.Code != 401 || !clearedCookie(w) {
		t.Errorf("deleted user = %d cleared=%v", w.Code, clearedCookie(w))
	}

	garbage := &http.Cookie{Name: CookieName, Value: "not-a-jwt"}
	if w := do(r, http.MethodGet, "/api/me", garbage, true); w.Code != 401 || !clearedCookie(w) {
		t.Errorf("garbage token = %d cleared=%v", w.Code, clearedCookie(w))
	}

	dbDown := sessionCookie(t, r, "500")
	if w := do(r, http.MethodGet, "/api/me", dbDown, true); w.Code != 401 || clearedCookie(w) {
		t.Errorf("db error should not clear cookie: %d cleared=%v", w.Code, clearedCookie(w))
	}
}

func TestRequireRoleAndXHR(t *testing.T) {
	_, r := setup()
	admin, viewer := sessionCookie(t, r, "1"), sessionCookie(t, r, "2")

	if w := do(r, http.MethodPost, "/api/thing", admin, false); w.Code != http.StatusForbidden {
		t.Errorf("POST without XHR header = %d", w.Code)
	}
	if w := do(r, http.MethodPost, "/api/thing", admin, true); w.Code != http.StatusCreated {
		t.Errorf("POST with XHR header = %d", w.Code)
	}
	if w := do(r, http.MethodDelete, "/api/admin", viewer, true); w.Code != http.StatusForbidden ||
		!strings.Contains(w.Body.String(), `"code":"forbidden"`) {
		t.Errorf("viewer on admin route = %d %s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodDelete, "/api/admin", admin, true); w.Code != http.StatusNoContent {
		t.Errorf("admin on admin route = %d", w.Code)
	}
}

func TestSafeNext(t *testing.T) {
	cases := map[string]string{
		"":                       "/dashboard",
		"/projects/1#env":        "/projects/1#env",
		"/projects?q=a":          "/projects?q=a",
		"//evil.com":             "/dashboard",
		"/\\evil.com":            "/dashboard",
		"https://evil.com":       "/dashboard",
		"javascript:alert(1)":    "/dashboard",
		"projects":               "/dashboard",
		"/%2F%2Fevil.com/x":      "/%2F%2Fevil.com/x",
		"http://localhost/x?y=z": "/dashboard",
	}
	for in, want := range cases {
		if got := SafeNext(in, "/dashboard"); got != want {
			t.Errorf("SafeNext(%q) = %q, want %q", in, got, want)
		}
	}
}
