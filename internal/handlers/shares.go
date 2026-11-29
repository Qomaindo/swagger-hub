package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/proxy"
	"swagger-hub/internal/store"
)

// Shared responses: a read-only link (/s/<token>) to one Try It Out response that opens without
// signing in until it expires or is revoked. The snapshot comes from the server's own proxy result,
// not from the browser, so it shows what the API really answered. It is redacted before storing.

const (
	resultTTL      = 30 * time.Minute
	resultMaxBytes = 64 << 20
	resultMaxItems = 2000
	resultPerUser  = 20
	minSecretLen   = 6
	redactedText   = "[hidden]"
	shareTokenLen  = 43 // base64url of 32 random bytes
)

var shareExpiries = map[string]time.Duration{
	"1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour,
}

/* ---------- Recent proxy results ---------- */

// cachedResult is one proxy response kept briefly so its caller can share it.
type cachedResult struct {
	id      string
	userID  int64
	at      time.Time
	method  string
	target  string   // scheme://host/path
	secrets []string // sensitive values from the request
	res     *proxy.Result
	size    int
}

// resultCache keeps the last proxy results per user in memory, oldest evicted first.
type resultCache struct {
	mu    sync.Mutex
	items map[string]*cachedResult
	order []*cachedResult
	total int
}

func newResultCache() *resultCache { return &resultCache{items: map[string]*cachedResult{}} }

func (rc *resultCache) put(userID int64, req proxy.Request, res *proxy.Result) string {
	entry := &cachedResult{
		id: randomToken(16), userID: userID, at: time.Now(),
		method: strings.ToUpper(strings.TrimSpace(req.Method)), target: proxy.LogTarget(req.URL),
		secrets: requestSecrets(req), res: res, size: len(res.Body) + 512,
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.items[entry.id] = entry
	rc.order = append(rc.order, entry)
	rc.total += entry.size

	cutoff := time.Now().Add(-resultTTL)
	perUser := 0
	for i := len(rc.order) - 1; i >= 0; i-- {
		if rc.order[i].userID == userID {
			perUser++
		}
	}
	kept := rc.order[:0]
	for _, e := range rc.order {
		drop := e.at.Before(cutoff) || rc.total > resultMaxBytes || len(rc.items) > resultMaxItems ||
			(e.userID == userID && perUser > resultPerUser)
		if drop && e != entry {
			delete(rc.items, e.id)
			rc.total -= e.size
			if e.userID == userID {
				perUser--
			}
			continue
		}
		kept = append(kept, e)
	}
	clear(rc.order[len(kept):])
	rc.order = kept
	return entry.id
}

// get returns a result only to the user who produced it.
func (rc *resultCache) get(userID int64, id string) (*cachedResult, bool) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	e, ok := rc.items[id]
	if !ok || e.userID != userID || time.Since(e.at) > resultTTL {
		return nil, false
	}
	return e, true
}

/* ---------- Redaction ---------- */

// sensitiveName reports whether a header, query parameter or variable name usually holds a secret.
func sensitiveName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if strings.HasSuffix(n, "url") || strings.HasSuffix(n, "uri") {
		return false // authUrl, tokenUri: addresses, not secrets
	}
	switch n {
	case "authorization", "proxy-authorization", "cookie", "set-cookie", "set-cookie2", "key", "sig", "code":
		return true
	}
	for _, w := range []string{"token", "secret", "session", "password", "passwd", "apikey", "api-key", "api_key",
		"signature", "credential", "auth", "jwt", "private"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	return false
}

// requestSecrets collects the values of sensitive request headers and query parameters.
func requestSecrets(req proxy.Request) []string {
	var out []string
	for _, h := range req.Headers {
		if !sensitiveName(h.Key) {
			continue
		}
		v := strings.TrimSpace(h.Value)
		out = append(out, v)
		if scheme, rest, ok := strings.Cut(v, " "); ok && scheme != "" { // "Bearer <token>"
			out = append(out, strings.TrimSpace(rest))
		}
		if strings.EqualFold(h.Key, "cookie") {
			for _, part := range strings.Split(v, ";") {
				if _, val, ok := strings.Cut(part, "="); ok {
					out = append(out, strings.TrimSpace(val))
				}
			}
		}
	}
	if u, err := url.Parse(strings.TrimSpace(req.URL)); err == nil {
		for k, vals := range u.Query() {
			if sensitiveName(k) {
				out = append(out, vals...)
			}
		}
		if u.User != nil {
			if p, ok := u.User.Password(); ok {
				out = append(out, p)
			}
		}
	}
	return out
}

// redactor replaces secret values, longest first so a token inside a longer value goes with it.
type redactor struct{ secrets []string }

func newRedactor(values []string) *redactor {
	seen := map[string]bool{}
	var list []string
	for _, v := range values {
		if len(v) >= minSecretLen && v != redactedText && !seen[v] {
			seen[v] = true
			list = append(list, v)
		}
	}
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	return &redactor{secrets: list}
}

func (r *redactor) apply(s string) (string, int) {
	n := 0
	for _, secret := range r.secrets {
		if c := strings.Count(s, secret); c > 0 {
			n += c
			s = strings.ReplaceAll(s, secret, redactedText)
		}
	}
	return s, n
}

/* ---------- API ---------- */

// createShareRequest names the response to share: a fresh proxy result (result_id) or an entry
// of the caller's Try It history (history_id).
type createShareRequest struct {
	ResultID   string `json:"result_id"`
	HistoryID  int64  `json:"history_id"`
	EndpointID int64  `json:"endpoint_id"`
	ExpiresIn  string `json:"expires_in"`
}

// snapshot is a response with its secrets removed, ready to be stored (share or history).
type snapshot struct {
	method, target     string
	status             int
	statusText         string
	latencyMS          int64
	size               int
	headers            []store.ShareHeader
	body               string
	bodyIsJSON         bool
	truncated, binary  bool
	hidden, redactions int
}

// projectSecrets lists the values of the project's secret (or secret-looking) variables in every
// environment, since any of them may have been sent with a request.
func (a *API) projectSecrets(ctx context.Context, projectID int64) ([]string, error) {
	envs, err := a.store.ListEnvs(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range envs {
		for _, v := range e.Variables {
			if v.Secret || sensitiveName(v.Key) {
				out = append(out, strings.TrimSpace(v.Value))
			}
		}
	}
	return out, nil
}

// redactResult drops sensitive response headers and replaces secret values (from the request and
// the project's variables) in the rest. maxBody > 0 cuts the body to that many bytes.
func (a *API) redactResult(ctx context.Context, projectID int64, reqSecrets []string, method, target string, res *proxy.Result, maxBody int) (snapshot, error) {
	secrets, err := a.projectSecrets(ctx, projectID)
	if err != nil {
		return snapshot{}, err
	}
	red := newRedactor(append(secrets, reqSecrets...))
	s := snapshot{
		method: method, target: target, status: res.Status, statusText: res.StatusText, latencyMS: res.LatencyMS,
		size: res.Size, headers: []store.ShareHeader{}, truncated: res.Truncated, binary: res.Binary,
	}
	for _, h := range res.Headers {
		if sensitiveName(h.Key) {
			s.hidden++
			continue
		}
		v, n := red.apply(h.Value)
		s.redactions += n
		s.headers = append(s.headers, store.ShareHeader{Key: h.Key, Value: v})
	}
	body, n := red.apply(strings.ReplaceAll(res.Body, "\x00", ""))
	s.redactions += n
	if maxBody > 0 && len(body) > maxBody {
		body = strings.ToValidUTF8(body[:maxBody], "")
		s.truncated = true
	}
	s.body = body
	s.bodyIsJSON = res.BodyIsJSON && json.Valid([]byte(body))
	return s, nil
}

type shareLink struct {
	Kind string `json:"kind"` // "domain" or "ngrok"
	URL  string `json:"url"`
}

type shareCreated struct {
	*store.ResponseShare
	Links []shareLink `json:"links"`
}

// shareBases are the public addresses links can use right now, the server's own domain first.
func (a *API) shareBases() []shareLink {
	var out []shareLink
	if a.publicBaseURL != "" {
		out = append(out, shareLink{Kind: "domain", URL: a.publicBaseURL})
	}
	if a.tunnel != nil {
		if u := a.tunnel.PublicURL(); u != "" {
			out = append(out, shareLink{Kind: "ngrok", URL: u})
		}
	}
	return out
}

// POST /projects/:id/shares {result_id, endpoint_id, expires_in}
func (a *API) createShare(c *gin.Context) {
	id, _ := projectID(c)
	var req createShareRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	u := auth.CurrentUser(c)
	ctx := c.Request.Context()

	bases := a.shareBases()
	if len(bases) == 0 {
		httpx.Error(c, http.StatusConflict, "no_public_address",
			"Share links need a public address: connect ngrok on the Plugin page, or set PUBLIC_BASE_URL on the server.", nil)
		return
	}

	fields := httpx.FieldErrors{}
	ttl, ok := shareExpiries[req.ExpiresIn]
	if !ok {
		fields["expires_in"] = "Choose 1h, 24h, 7d or 30d."
	}
	var result *cachedResult
	var entry *store.TryItEntry
	if req.HistoryID > 0 {
		e, err := a.store.GetTryIt(ctx, u.ID, req.HistoryID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && e.ProjectID != id) {
			fields["history_id"] = "That history entry is not available."
		} else if err != nil {
			httpx.FromErr(c, err)
			return
		} else {
			entry = e
			if req.EndpointID == 0 {
				req.EndpointID = e.EndpointID
			}
		}
	} else if r, found := a.results.get(u.ID, req.ResultID); found {
		result = r
	} else {
		fields["result_id"] = "This response is no longer available to share. Send the request again, then share it."
	}
	var title string
	var endpointID *int64
	if req.EndpointID > 0 {
		ep, err := a.store.GetEndpoint(ctx, id, req.EndpointID)
		if errors.Is(err, store.ErrNotFound) {
			fields["endpoint_id"] = "That endpoint is not in this project."
		} else if err != nil {
			httpx.FromErr(c, err)
			return
		} else {
			endpointID = &ep.ID
			title = strings.TrimSpace(ep.Summary)
		}
	}
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	// Hide the request's secrets and those of every environment of the project.
	var snap snapshot
	var err error
	if entry != nil {
		// History entries were redacted when saved; run the project's secrets over them again
		// in case a variable changed since.
		hdrs := make([]proxy.Header, len(entry.Headers))
		for i, h := range entry.Headers {
			hdrs[i] = proxy.Header{Key: h.Key, Value: h.Value}
		}
		snap, err = a.redactResult(ctx, id, nil, entry.Method, entry.Target, &proxy.Result{
			Status: entry.Status, StatusText: entry.StatusText, LatencyMS: entry.LatencyMS, Size: entry.Size,
			Headers: hdrs, Body: entry.Body, BodyIsJSON: entry.BodyIsJSON, Truncated: entry.Truncated, Binary: entry.Binary,
		}, 0)
		if err == nil {
			snap.redactions = strings.Count(snap.body, redactedText)
			for _, h := range snap.headers {
				snap.redactions += strings.Count(h.Value, redactedText)
			}
		}
	} else {
		snap, err = a.redactResult(ctx, id, result.secrets, result.method, result.target, result.res, 0)
	}
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	hidden, redactions := snap.hidden, snap.redactions
	if title == "" {
		title = snap.method + " " + pathOf(snap.target)
	}

	token := randomToken(32)
	hash := sha256.Sum256([]byte(token))
	share, err := a.store.CreateShare(ctx, store.ResponseShare{
		ProjectID: id, EndpointID: endpointID, CreatedBy: &u.ID, Title: truncate(title, 200),
		Method: snap.method, Target: snap.target, Status: snap.status, StatusText: snap.statusText,
		LatencyMS: snap.latencyMS, Size: snap.size, Headers: snap.headers, Body: snap.body,
		BodyIsJSON: snap.bodyIsJSON, Truncated: snap.truncated, Binary: snap.binary,
		HiddenHeaders: hidden, Redactions: redactions, ExpiresAt: time.Now().Add(ttl),
	}, hash[:])
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	links := make([]shareLink, len(bases))
	for i, b := range bases {
		links[i] = shareLink{Kind: b.Kind, URL: b.URL + "/s/" + token}
	}
	a.log.Info("response shared", "share_id", share.ID, "project_id", id, "user_id", u.ID,
		"expires_in", req.ExpiresIn, "hidden_headers", hidden, "redactions", redactions)
	a.record(c, id, actShareCreated, share.Title, map[string]any{"share_id": share.ID, "expires_in": req.ExpiresIn})
	c.JSON(http.StatusCreated, shareCreated{ResponseShare: share, Links: links})
}

// GET /shares lists the caller's links. Admins see everyone's.
func (a *API) listShares(c *gin.Context) {
	u := auth.CurrentUser(c)
	shares, err := a.store.ListShares(c.Request.Context(), u.ID, u.Role == store.RoleAdmin)
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	c.JSON(http.StatusOK, shares)
}

// DELETE /shares/:shareId, by the link's creator or an admin.
func (a *API) revokeShare(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("shareId"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "Not found.", nil)
		return
	}
	u := auth.CurrentUser(c)
	ctx := c.Request.Context()
	share, err := a.store.GetShare(ctx, id)
	if err == nil && u.Role != store.RoleAdmin && (share.CreatedBy == nil || *share.CreatedBy != u.ID) {
		err = store.ErrNotFound // other people's links are invisible
	}
	if err == nil {
		err = a.store.RevokeShare(ctx, id)
	}
	if err != nil {
		httpx.FromErr(c, err)
		return
	}
	a.log.Info("share revoked", "share_id", id, "by", u.ID)
	a.record(c, share.ProjectID, actShareRevoked, share.Title, map[string]any{"share_id": id})
	c.Status(http.StatusNoContent)
}

/* ---------- Public page ---------- */

// GET /s/:token. Unknown, expired and revoked links all get the same "not available" page.
func (p *pages) sharePage(c *gin.Context) {
	c.Header("X-Robots-Tag", "noindex, nofollow")
	c.Header("Referrer-Policy", "no-referrer")
	token := c.Param("token")
	var share *store.ResponseShare
	err := store.ErrNotFound
	if validShareToken(token) {
		hash := sha256.Sum256([]byte(token))
		share, err = p.store.OpenShare(c.Request.Context(), hash[:])
	}
	if errors.Is(err, store.ErrNotFound) {
		p.render(c, http.StatusNotFound, "share_missing", pageData{Title: "Link not available"})
		return
	}
	if err != nil {
		p.log.Error("open share", "err", err)
		c.String(http.StatusInternalServerError, "Something went wrong opening this link.")
		return
	}
	p.render(c, http.StatusOK, "share", pageData{
		Title: share.Title, Page: "share", Share: share,
		Boot: map[string]any{"share": map[string]any{
			"body": share.Body, "body_is_json": share.BodyIsJSON, "binary": share.Binary, "size": share.Size,
		}},
	})
}

func validShareToken(t string) bool {
	if len(t) != shareTokenLen {
		return false
	}
	for _, r := range t {
		if !(r == '-' || r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
			return false
		}
	}
	return true
}

/* ---------- Helpers ---------- */

// randomToken returns n random bytes as unpadded base64url.
func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func pathOf(target string) string {
	if u, err := url.Parse(target); err == nil && u.Path != "" {
		return u.Path
	}
	return target
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
