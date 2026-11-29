package handlers

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/config"
	"swagger-hub/internal/model"
	"swagger-hub/internal/proxy"
	"swagger-hub/internal/service"
	"swagger-hub/internal/store"
	"swagger-hub/internal/tunnel"
)

const (
	headerSecret = "HEADER-SECRET-123"
	querySecret  = "QUERY-SECRET-456"
	envSecret    = "env-secret-value-789"
)

// localTunnel opens "tunnels" on 127.0.0.1, so the ngrok plugin can be tested without ngrok.
func localTunnel(t *testing.T) *tunnel.Manager {
	return tunnel.New(func(ctx context.Context, o tunnel.Options) (*tunnel.Endpoint, error) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() { <-ctx.Done(); _ = ln.Close() }() // like the ngrok SDK
		return &tunnel.Endpoint{Listener: ln, URL: "http://" + ln.Addr().String(), Close: ln.Close}, nil
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// shareServer is accessServer with a public address setting, a test tunnel and captured logs.
func shareServer(t *testing.T, publicBaseURL string) (*testServer, map[string]*client, *tunnel.Manager, *bytes.Buffer) {
	t.Helper()
	s, clients := accessServer(t)
	logs := &bytes.Buffer{}
	tun := localTunnel(t)
	t.Cleanup(tun.Disconnect)
	s.r = NewRouter(Deps{
		Config: config.Config{ProxyTimeout: 5 * time.Second, ProxyAllowPrivate: true, PublicBaseURL: publicBaseURL, JWTSecret: testJWTSecret},
		Log:    slog.New(slog.NewTextHandler(logs, nil)), Store: s.store,
		Auth: auth.New(testJWTSecret, s.store, false), Tunnel: tun,
	})
	return s, clients, tun, logs
}

// leakyUpstream answers with the request's secrets in the body and secret-looking headers.
func leakyUpstream(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "sid=cookie-value-abc; HttpOnly")
		w.Header().Set("X-Session-Token", "session-token-xyz")
		w.Header().Set("X-Echo", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"auth":` + quote(r.Header.Get("Authorization")) + `,"key":` + quote(r.URL.Query().Get("api_key")) +
			`,"env":"` + envSecret + `","ok":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// sharedProject imports a project as the creator, adds the viewer and gives it a secret variable.
func sharedProject(t *testing.T, s *testServer, c map[string]*client) (int64, int64) {
	t.Helper()
	res := c["creator"].do(http.MethodPost, "/api/v1/projects/import", map[string]any{"raw": string(fixture(t, "openapi_basic.json")), "name": "Pet Store"})
	var created service.ImportResult
	res.decode(t, &created)
	ctx := context.Background()
	if err := s.store.AddMember(ctx, created.ProjectID, userID(t, s, "viewer@example.com"), store.ProjectRoleViewer, 0); err != nil {
		t.Fatal(err)
	}
	envs, _ := s.store.ListEnvs(ctx, created.ProjectID)
	env := envs[0]
	env.Variables = append(env.Variables, model.Variable{Key: "partnerKey", Value: envSecret, Secret: true})
	if _, err := s.store.UpdateEnv(ctx, env); err != nil {
		t.Fatal(err)
	}
	eps, _ := s.store.ListEndpoints(ctx, created.ProjectID)
	return created.ProjectID, eps[0].ID
}

func sendTryIt(t *testing.T, c *client, upstream string) string {
	t.Helper()
	var out proxyResponse
	res := c.do(http.MethodPost, "/api/v1/proxy", map[string]any{
		"method":  "GET",
		"url":     upstream + "/v1/pets?api_key=" + querySecret + "&page=2",
		"headers": []proxy.Header{{Key: "Authorization", Value: "Bearer " + headerSecret}},
	})
	res.decode(t, &out)
	if res.Code != http.StatusOK || out.ResultID == "" || out.Result == nil || !strings.Contains(out.Body, headerSecret) {
		t.Fatalf("proxy = %d %s", res.Code, res.Body.String())
	}
	return out.ResultID
}

func tokenOf(t *testing.T, link string) string {
	t.Helper()
	i := strings.Index(link, "/s/")
	if i < 0 {
		t.Fatalf("not a share link: %s", link)
	}
	return link[i+3:]
}

func TestShareResponse(t *testing.T) {
	s, c, _, logs := shareServer(t, "https://hub.example.com")
	projectID, endpointID := sharedProject(t, s, c)
	upstream := leakyUpstream(t)
	base := "/api/v1/projects/" + itoa(projectID) + "/shares"

	resultID := sendTryIt(t, c["viewer"], upstream.URL)

	// Only members of the project share, and only their own results.
	if res := c["outsider"].do(http.MethodPost, base, map[string]any{"result_id": resultID, "expires_in": "7d"}); res.Code != http.StatusNotFound {
		t.Errorf("outsider share = %d", res.Code)
	}
	res := c["creator"].do(http.MethodPost, base, map[string]any{"result_id": resultID, "expires_in": "7d"})
	if res.Code != http.StatusBadRequest || res.apiError(t).Fields["result_id"] == "" {
		t.Errorf("someone else's result = %d %s", res.Code, res.Body.String())
	}
	res = c["viewer"].do(http.MethodPost, base, map[string]any{"result_id": resultID, "expires_in": "1y"})
	if res.Code != http.StatusBadRequest || res.apiError(t).Fields["expires_in"] == "" {
		t.Errorf("bad expiry = %d", res.Code)
	}

	// A project viewer may share.
	res = c["viewer"].do(http.MethodPost, base, map[string]any{"result_id": resultID, "endpoint_id": endpointID, "expires_in": "24h"})
	var created shareCreated
	res.decode(t, &created)
	if res.Code != http.StatusCreated || len(created.Links) != 1 || created.Links[0].Kind != "domain" ||
		!strings.HasPrefix(created.Links[0].URL, "https://hub.example.com/s/") {
		t.Fatalf("create = %d %s", res.Code, res.Body.String())
	}
	if created.HiddenHeaders != 2 || created.Redactions < 4 || created.Body != "" {
		t.Errorf("hidden=%d redactions=%d body=%q", created.HiddenHeaders, created.Redactions, created.Body)
	}
	if time.Until(created.ExpiresAt) < 23*time.Hour || time.Until(created.ExpiresAt) > 25*time.Hour {
		t.Errorf("expires at %v", created.ExpiresAt)
	}
	token := tokenOf(t, created.Links[0].URL)

	// Anyone with the link sees the response, without its secrets, and nothing else.
	anon := s.client()
	anon.noXHR = true
	page := anon.do(http.MethodGet, "/s/"+token, nil)
	body := page.Body.String()
	if page.Code != http.StatusOK || !strings.Contains(body, "/v1/pets") || !strings.Contains(body, "[hidden]") ||
		!strings.Contains(body, `\"ok\":true`) {
		t.Fatalf("share page = %d %s", page.Code, body)
	}
	for _, secret := range []string{headerSecret, querySecret, envSecret, "cookie-value-abc", "session-token-xyz", "page=2"} {
		if strings.Contains(body, secret) {
			t.Errorf("share page leaks %q", secret)
		}
	}
	if page.Header().Get("Referrer-Policy") != "no-referrer" || !strings.Contains(page.Header().Get("X-Robots-Tag"), "noindex") ||
		page.Header().Get("Cache-Control") != "no-store" || len(page.Result().Cookies()) > 0 {
		t.Errorf("share page headers = %v", page.Header())
	}
	if strings.Contains(body, `data-action="logout"`) || strings.Contains(body, `"user"`) {
		t.Error("share page shows the app shell or a user")
	}

	// The token is not stored or logged.
	var stored int
	if err := s.pool.QueryRow(context.Background(), `SELECT count(*) FROM response_shares WHERE token_hash = convert_to($1, 'UTF8')`, token).Scan(&stored); err != nil || stored != 0 {
		t.Errorf("token stored in plain text: %d %v", stored, err)
	}
	if strings.Contains(logs.String(), token) {
		t.Error("share token logged")
	}

	// Lists: the creator and admins see the link, others do not.
	var list []store.ResponseShare
	c["viewer"].do(http.MethodGet, "/api/v1/shares", nil).decode(t, &list)
	if len(list) != 1 || list[0].ViewCount != 1 || list[0].Body != "" || list[0].ProjectName != "Pet Store" {
		t.Errorf("viewer list = %+v", list)
	}
	c["creator"].do(http.MethodGet, "/api/v1/shares", nil).decode(t, &list)
	if len(list) != 0 {
		t.Errorf("creator sees others' links: %d", len(list))
	}
	c["admin"].do(http.MethodGet, "/api/v1/shares", nil).decode(t, &list)
	if len(list) != 1 || list[0].CreatedByName != "User viewer@example.com" {
		t.Errorf("admin list = %+v", list)
	}

	// Revoking: not by someone else, yes by the creator; the link then stops opening.
	shareURL := "/api/v1/shares/" + itoa(created.ID)
	if res := c["creator"].do(http.MethodDelete, shareURL, nil); res.Code != http.StatusNotFound {
		t.Errorf("other user revoke = %d", res.Code)
	}
	if res := c["viewer"].do(http.MethodDelete, shareURL, nil); res.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d", res.Code)
	}
	if res := anon.do(http.MethodGet, "/s/"+token, nil); res.Code != http.StatusNotFound || !strings.Contains(res.Body.String(), "not available") {
		t.Errorf("revoked link = %d", res.Code)
	}

	// Expired links and made-up tokens look the same as revoked ones.
	res = c["viewer"].do(http.MethodPost, base, map[string]any{"result_id": sendTryIt(t, c["viewer"], upstream.URL), "expires_in": "1h"})
	res.decode(t, &created)
	if _, err := s.pool.Exec(context.Background(), `UPDATE response_shares SET expires_at = now() - interval '1 minute' WHERE id = $1`, created.ID); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{tokenOf(t, created.Links[0].URL), strings.Repeat("a", shareTokenLen), "short"} {
		if res := anon.do(http.MethodGet, "/s/"+tok, nil); res.Code != http.StatusNotFound {
			t.Errorf("GET /s/%s = %d", tok, res.Code)
		}
	}
}

func TestShareNeedsPublicAddress(t *testing.T) {
	s, c, _, _ := shareServer(t, "")
	projectID, _ := sharedProject(t, s, c)
	resultID := sendTryIt(t, c["viewer"], leakyUpstream(t).URL)
	res := c["viewer"].do(http.MethodPost, "/api/v1/projects/"+itoa(projectID)+"/shares", map[string]any{"result_id": resultID, "expires_in": "7d"})
	if res.Code != http.StatusConflict || res.apiError(t).Code != "no_public_address" {
		t.Fatalf("no address = %d %s", res.Code, res.Body.String())
	}
}

func TestNgrokPluginServesOnlySharedLinks(t *testing.T) {
	s, c, tun, logs := shareServer(t, "")
	projectID, _ := sharedProject(t, s, c)

	var state pluginsResponse
	c["viewer"].do(http.MethodGet, "/api/v1/plugins", nil).decode(t, &state)
	if state.Ngrok.State != tunnel.StateDisconnected || state.Ngrok.Configured || state.PublicBaseURL != "" {
		t.Errorf("initial plugins = %+v", state)
	}

	// Only admins change plugins.
	req := map[string]any{"authtoken": "2abcDEF_secret-ngrok-token", "domain": "https://My-Team.ngrok-free.app/", "auto_connect": true}
	if res := c["creator"].do(http.MethodPut, "/api/v1/plugins/ngrok", req); res.Code != http.StatusForbidden {
		t.Errorf("developer put = %d", res.Code)
	}
	if res := c["admin"].do(http.MethodPut, "/api/v1/plugins/ngrok", map[string]any{"authtoken": ""}); res.Code != http.StatusBadRequest || res.apiError(t).Fields["authtoken"] == "" {
		t.Errorf("missing token = %d", res.Code)
	}
	if res := c["admin"].do(http.MethodPut, "/api/v1/plugins/ngrok", map[string]any{"authtoken": "x", "domain": "not a domain"}); res.Code != http.StatusBadRequest || res.apiError(t).Fields["domain"] == "" {
		t.Errorf("bad domain = %d", res.Code)
	}
	res := c["admin"].do(http.MethodPut, "/api/v1/plugins/ngrok", req)
	res.decode(t, &state)
	if res.Code != http.StatusOK || state.Ngrok.State != tunnel.StateConnected || !state.Ngrok.Configured || state.Ngrok.Domain != "my-team.ngrok-free.app" {
		t.Fatalf("connect = %d %s", res.Code, res.Body.String())
	}
	if strings.Contains(res.Body.String(), "secret-ngrok-token") {
		t.Error("authtoken returned")
	}
	var raw string
	if err := s.pool.QueryRow(context.Background(), `SELECT value::text FROM app_settings WHERE key = $1`, ngrokSettingKey).Scan(&raw); err != nil ||
		strings.Contains(raw, "secret-ngrok-token") || !strings.Contains(raw, `"enabled": true`) {
		t.Errorf("stored setting = %s %v", raw, err)
	}
	if strings.Contains(logs.String(), "secret-ngrok-token") {
		t.Error("authtoken logged")
	}

	// With ngrok up, a link goes through the tunnel.
	resultID := sendTryIt(t, c["viewer"], leakyUpstream(t).URL)
	var created shareCreated
	c["viewer"].do(http.MethodPost, "/api/v1/projects/"+itoa(projectID)+"/shares", map[string]any{"result_id": resultID, "expires_in": "7d"}).decode(t, &created)
	if len(created.Links) != 1 || created.Links[0].Kind != "ngrok" || !strings.HasPrefix(created.Links[0].URL, tun.PublicURL()+"/s/") {
		t.Fatalf("links = %+v", created.Links)
	}
	get := func(url string) int {
		res, err := (&http.Client{Timeout: 3 * time.Second}).Get(url)
		if err != nil {
			return 0
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := get(created.Links[0].URL); code != http.StatusOK {
		t.Errorf("link through tunnel = %d", code)
	}
	if code := get(tun.PublicURL() + "/static/js/pages/share.js"); code != http.StatusOK {
		t.Errorf("share page script through tunnel = %d", code)
	}
	for _, path := range []string{"/", "/login", "/dashboard", "/projects/" + itoa(projectID), "/api/v1/me", "/api/v1/projects", "/healthz", "/samples/inventory.openapi.json"} {
		if code := get(tun.PublicURL() + path); code != http.StatusNotFound {
			t.Errorf("tunnel serves %s: %d", path, code)
		}
	}

	// StartPlugins reconnects a tunnel that was up, with the stored (encrypted) token.
	tun.Disconnect()
	StartPlugins(context.Background(), Deps{Store: s.store, Tunnel: tun, Config: config.Config{JWTSecret: testJWTSecret}})
	if tun.Status().State != tunnel.StateConnected {
		t.Errorf("auto connect = %+v", tun.Status())
	}

	// Disconnect and remove.
	c["admin"].do(http.MethodPost, "/api/v1/plugins/ngrok/disconnect", nil).decode(t, &state)
	if state.Ngrok.State != tunnel.StateDisconnected || !state.Ngrok.Configured {
		t.Errorf("disconnect = %+v", state.Ngrok)
	}
	StartPlugins(context.Background(), Deps{Store: s.store, Tunnel: tun, Config: config.Config{JWTSecret: testJWTSecret}})
	if tun.Status().State != tunnel.StateDisconnected {
		t.Error("a disconnected tunnel came back on start")
	}
	c["admin"].do(http.MethodDelete, "/api/v1/plugins/ngrok", nil).decode(t, &state)
	if state.Ngrok.Configured {
		t.Error("authtoken not removed")
	}
}

func TestRedactionAndResultCache(t *testing.T) {
	req := proxy.Request{
		URL:     "https://api.example.com/x?access_token=tok-from-query&page=1&authUrl=https://auth.example.com",
		Headers: []proxy.Header{{Key: "Authorization", Value: "Bearer abcdef123456"}, {Key: "Cookie", Value: "sid=cookie-123456; theme=dark"}, {Key: "Accept", Value: "application/json"}},
	}
	red := newRedactor(requestSecrets(req))
	out, n := red.apply(`{"t":"abcdef123456","q":"tok-from-query","c":"cookie-123456","auth":"https://auth.example.com","page":"1","accept":"application/json"}`)
	if n != 3 || strings.Contains(out, "abcdef123456") || strings.Contains(out, "tok-from-query") || strings.Contains(out, "cookie-123456") ||
		!strings.Contains(out, "auth.example.com") || !strings.Contains(out, "application/json") {
		t.Errorf("redacted %d: %s", n, out)
	}

	rc := newResultCache()
	id := rc.put(1, req, &proxy.Result{Status: 200})
	if _, ok := rc.get(2, id); ok {
		t.Error("another user read the result")
	}
	if e, ok := rc.get(1, id); !ok || e.target != "https://api.example.com/x" || e.method != "" && e.method != "GET" {
		t.Errorf("get = %+v %v", e, ok)
	}
	for i := 0; i < resultPerUser+5; i++ {
		rc.put(1, req, &proxy.Result{Status: 200})
	}
	if _, ok := rc.get(1, id); ok {
		t.Error("oldest result not evicted")
	}
	if n := len(rc.items); n != resultPerUser {
		t.Errorf("kept %d results", n)
	}
}
