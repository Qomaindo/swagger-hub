package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/config"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/store"
	"swagger-hub/internal/testutil"
)

const testJWTSecret = "handlers-test-secret-0123456789abcdef"

// testServer is a router backed by a fresh migrated test schema.
type testServer struct {
	t     *testing.T
	r     *gin.Engine
	store *store.Store
	pool  *pgxpool.Pool // raw access for tests that need to set up the schema
	// legacyAccess makes every non-admin a member of every project before each request, the
	// access model older tests were written for. Access tests turn it off.
	legacyAccess bool
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	gin.SetMode(gin.TestMode)
	pool := testutil.NewTestDB(t)
	st := store.New(pool)
	r := NewRouter(Deps{
		// Proxy tests call httptest servers on 127.0.0.1.
		Config:       config.Config{ProxyTimeout: 5 * time.Second, ProxyAllowPrivate: true},
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		Store:        st,
		Auth:         auth.New(testJWTSecret, st, false),
		LoginLimiter: auth.NewLimiter(5),
	})
	return &testServer{t: t, r: r, store: st, pool: pool, legacyAccess: true}
}

func (s *testServer) createUser(email, password, role, status string) *store.User {
	s.t.Helper()
	hash, err := auth.HashPassword(password)
	if err != nil {
		s.t.Fatal(err)
	}
	u, err := s.store.CreateUser(context.Background(), store.User{
		Name: "User " + email, Email: email, PasswordHash: hash, Role: role, Status: status,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return u
}

type response struct {
	*httptest.ResponseRecorder
}

func (r response) decode(t *testing.T, dst any) {
	t.Helper()
	if err := json.Unmarshal(r.Body.Bytes(), dst); err != nil {
		t.Fatalf("decoding %q: %v", r.Body.String(), err)
	}
}

func (r response) apiError(t *testing.T) httpx.ErrorBody {
	t.Helper()
	var body struct {
		Error httpx.ErrorBody `json:"error"`
	}
	r.decode(t, &body)
	return body.Error
}

func (r response) cookie(name string) *http.Cookie {
	for _, c := range r.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// client sends API requests, carrying the session cookie like a browser would.
type client struct {
	s       *testServer
	session *http.Cookie
	extra   []*http.Cookie // other cookies sent with every request (UI preferences)
	noXHR   bool
}

func (s *testServer) client() *client { return &client{s: s} }

func (c *client) do(method, path string, body any) response {
	c.s.t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		buf, err := json.Marshal(b)
		if err != nil {
			c.s.t.Fatal(err)
		}
		reader = bytes.NewReader(buf)
	}
	contentType := ""
	if reader != nil {
		contentType = "application/json"
	}
	return c.doRaw(method, path, reader, contentType)
}

// doRaw sends a body with an explicit content type (e.g. multipart uploads).
func (c *client) doRaw(method, path string, reader io.Reader, contentType string) response {
	c.s.t.Helper()
	if c.s.legacyAccess {
		c.s.grantLegacyAccess()
	}
	req := httptest.NewRequest(method, path, reader)
	req.RemoteAddr = "10.0.0.1:5000"
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if !c.noXHR {
		req.Header.Set("X-Requested-With", auth.XHRHeaderValue)
	}
	if c.session != nil {
		req.AddCookie(c.session)
	}
	for _, ck := range c.extra {
		req.AddCookie(ck)
	}
	w := httptest.NewRecorder()
	c.s.r.ServeHTTP(w, req)
	res := response{w}
	if ck := res.cookie(auth.CookieName); ck != nil {
		if ck.MaxAge < 0 {
			c.session = nil
		} else {
			c.session = ck
		}
	}
	return res
}

func (c *client) login(email, password string) {
	c.s.t.Helper()
	res := c.do(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": email, "password": password})
	if res.Code != http.StatusOK {
		c.s.t.Fatalf("login %s = %d %s", email, res.Code, res.Body.String())
	}
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }

// grantLegacyAccess adds the memberships legacyAccess promises.
func (s *testServer) grantLegacyAccess() {
	s.t.Helper()
	_, err := s.pool.Exec(context.Background(), `
		INSERT INTO project_members (project_id, user_id, role)
		SELECT p.id, u.id, CASE u.role WHEN 'developer' THEN 'editor' ELSE 'viewer' END
		FROM projects p CROSS JOIN users u
		WHERE u.role <> 'admin'
		ON CONFLICT DO NOTHING`)
	if err != nil {
		s.t.Fatal(err)
	}
}
