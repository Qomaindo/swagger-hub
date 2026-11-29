package handlers

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/config"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/store"
)

// testRouter builds a router without a database, for routes that never touch it.
func testRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	return NewRouter(Deps{
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth: auth.New(testJWTSecret, (*store.Store)(nil), false),
	})
}

func TestHealthz(t *testing.T) {
	w := httptest.NewRecorder()
	testRouter().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if got := w.Body.String(); got != `{"ok":true}` {
		t.Errorf("body = %s", got)
	}
	if w.Header().Get(httpx.RequestIDHeader) == "" {
		t.Error("missing request ID header")
	}
}

func TestRequestIDReuseAndSanitize(t *testing.T) {
	r := testRouter()

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set(httpx.RequestIDHeader, "abc-123")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if got := w.Header().Get(httpx.RequestIDHeader); got != "abc-123" {
		t.Errorf("valid incoming ID not reused: %q", got)
	}

	req = httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set(httpx.RequestIDHeader, "bad id\nwith newline")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if got := w.Header().Get(httpx.RequestIDHeader); got == "" || got == "bad id\nwith newline" {
		t.Errorf("unsafe incoming ID not replaced: %q", got)
	}
}

func TestUnknownRouteIs404(t *testing.T) {
	w := httptest.NewRecorder()
	testRouter().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d", w.Code)
	}

	w = httptest.NewRecorder()
	testRouter().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/nope", nil))
	if w.Code != http.StatusNotFound || w.Body.String() != `{"error":{"code":"not_found","message":"Not found."}}` {
		t.Fatalf("api 404 = %d %s", w.Code, w.Body.String())
	}
}

// clientIPOf returns what the router sees as the client address for one request.
func clientIPOf(t *testing.T, trusted []string, remoteAddr, xff string) string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := NewRouter(Deps{
		Config: config.Config{TrustedProxies: trusted},
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:   auth.New(testJWTSecret, (*store.Store)(nil), false),
	})
	r.GET("/__client-ip", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
	req := httptest.NewRequest(http.MethodGet, "/__client-ip", nil)
	req.RemoteAddr = remoteAddr
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Body.String()
}

func TestClientIPWithoutTrustedProxyIgnoresForwardedFor(t *testing.T) {
	if got := clientIPOf(t, nil, "203.0.113.9:5000", "198.51.100.1"); got != "203.0.113.9" {
		t.Errorf("client ip = %q, want the socket address", got)
	}
}

func TestClientIPBehindTrustedProxy(t *testing.T) {
	// nginx on the same host appends the real client to X-Forwarded-For.
	if got := clientIPOf(t, []string{"127.0.0.1"}, "127.0.0.1:40000", "198.51.100.7"); got != "198.51.100.7" {
		t.Errorf("client ip = %q, want the forwarded client", got)
	}
	// A client that sends its own X-Forwarded-For only adds entries to the left; nginx's
	// rightmost entry (the real socket address) still wins.
	if got := clientIPOf(t, []string{"127.0.0.1"}, "127.0.0.1:40000", "10.9.9.9, 198.51.100.7"); got != "198.51.100.7" {
		t.Errorf("spoofed header: client ip = %q, want 198.51.100.7", got)
	}
	// A request that does not come from the trusted proxy cannot pick its address.
	if got := clientIPOf(t, []string{"127.0.0.1"}, "203.0.113.9:5000", "198.51.100.1"); got != "203.0.113.9" {
		t.Errorf("untrusted hop: client ip = %q, want the socket address", got)
	}
}
