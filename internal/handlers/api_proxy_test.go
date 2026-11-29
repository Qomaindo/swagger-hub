package handlers

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/config"
	"swagger-hub/internal/proxy"
	"swagger-hub/internal/store"
)

func TestProxyEndpoint(t *testing.T) {
	s := newTestServer(t)
	var logs bytes.Buffer
	s.r = NewRouter(Deps{
		Config: config.Config{ProxyTimeout: 5 * time.Second, ProxyAllowPrivate: true},
		Log:    slog.New(slog.NewTextHandler(&logs, nil)), Store: s.store,
		Auth: auth.New(testJWTSecret, s.store, false),
	})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"got":` + quote(string(body)) + `,"auth":` + quote(r.Header.Get("Authorization")) + `}`))
	}))
	defer upstream.Close()

	s.createUser("viewer@example.com", "s3cret-pass", store.RoleViewer, store.StatusActive)
	c := s.client()

	req := map[string]any{
		"method":  "POST",
		"url":     upstream.URL + "/v1/charges?api_key=QUERY-SECRET",
		"headers": []proxy.Header{{Key: "Authorization", Value: "Bearer HEADER-SECRET"}},
		"body":    `{"amount":1}`,
	}
	if res := c.do(http.MethodPost, "/api/v1/proxy", req); res.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d", res.Code)
	}

	// Any role may use the proxy.
	c.login("viewer@example.com", "s3cret-pass")
	var out proxy.Result
	res := c.do(http.MethodPost, "/api/v1/proxy", req)
	res.decode(t, &out)
	if res.Code != 200 || out.Status != 200 || !out.BodyIsJSON || !strings.Contains(out.Body, `"auth":"Bearer HEADER-SECRET"`) {
		t.Fatalf("proxy = %d %s", res.Code, res.Body.String())
	}
	if strings.Contains(logs.String(), "SECRET") {
		t.Fatalf("secrets logged: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "/v1/charges") {
		t.Fatalf("target not logged: %s", logs.String())
	}

	res = c.do(http.MethodPost, "/api/v1/proxy", map[string]any{"method": "GET", "url": "http://169.254.169.254/latest/meta-data/"})
	if res.Code != http.StatusBadGateway || res.apiError(t).Code != proxy.CodeBlocked {
		t.Fatalf("metadata = %d %s", res.Code, res.Body.String())
	}

	res = c.do(http.MethodPost, "/api/v1/proxy", map[string]any{"method": "GET", "url": "ftp://example.com"})
	if res.Code != http.StatusBadRequest || res.apiError(t).Fields["url"] == "" {
		t.Fatalf("invalid = %d %s", res.Code, res.Body.String())
	}

	// State-changing calls still need the XHR header.
	c.noXHR = true
	if res := c.do(http.MethodPost, "/api/v1/proxy", req); res.Code != http.StatusForbidden {
		t.Fatalf("no XHR = %d", res.Code)
	}
}
