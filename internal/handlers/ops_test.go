package handlers

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/config"
	"swagger-hub/internal/store"
	"swagger-hub/internal/testutil"
)

func TestHealthzChecksDatabase(t *testing.T) {
	s := newTestServer(t)
	res := s.client().do(http.MethodGet, "/healthz", nil)
	if res.Code != http.StatusOK || res.Body.String() != `{"database":"ok","ok":true}` {
		t.Fatalf("healthy = %d %s", res.Code, res.Body.String())
	}

	// A database that no longer answers: 503, without the error text.
	pool := testutil.NewTestDB(t)
	pool.Close()
	down := NewRouter(Deps{
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Store: store.New(pool),
		Auth:  auth.New(testJWTSecret, s.store, false),
	})
	w := httptest.NewRecorder()
	down.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if w.Code != http.StatusServiceUnavailable || w.Body.String() != `{"database":"unreachable","ok":false}` {
		t.Fatalf("down = %d %s", w.Code, w.Body.String())
	}
}

func TestProxyRateLimitPerUser(t *testing.T) {
	s := newTestServer(t)
	s.r = NewRouter(Deps{
		Config:       config.Config{ProxyTimeout: 5 * time.Second, ProxyAllowPrivate: true},
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		Store:        s.store,
		Auth:         auth.New(testJWTSecret, s.store, false),
		ProxyLimiter: auth.NewLimiter(2),
	})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()
	s.createUser("a@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	s.createUser("b@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)

	a, b := s.client(), s.client()
	a.login("a@example.com", "s3cret-pass")
	b.login("b@example.com", "s3cret-pass")
	req := map[string]any{"method": "GET", "url": upstream.URL}
	for i := 0; i < 2; i++ {
		if res := a.do(http.MethodPost, "/api/v1/proxy", req); res.Code != http.StatusOK {
			t.Fatalf("request %d = %d %s", i+1, res.Code, res.Body.String())
		}
	}
	res := a.do(http.MethodPost, "/api/v1/proxy", req)
	if res.Code != http.StatusTooManyRequests || res.Header().Get("Retry-After") == "" || !strings.Contains(res.Body.String(), "Too many Try It Out requests") {
		t.Fatalf("over the limit = %d %s", res.Code, res.Body.String())
	}
	// Another user has their own allowance.
	if res := b.do(http.MethodPost, "/api/v1/proxy", req); res.Code != http.StatusOK {
		t.Fatalf("other user = %d", res.Code)
	}
}
