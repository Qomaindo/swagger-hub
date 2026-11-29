package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/httpx"
	"swagger-hub/internal/proxy"
)

// proxyCall is a Try It Out request. ProjectID, EndpointID, EnvName and Inputs are optional: when
// they name an endpoint of a project the caller belongs to, the request and its (redacted)
// response are saved in the caller's Try It history.
type proxyCall struct {
	proxy.Request
	ProjectID  int64           `json:"project_id"`
	EndpointID int64           `json:"endpoint_id"`
	EnvName    string          `json:"env_name"`
	Inputs     json.RawMessage `json:"inputs"`
}

// POST /proxy sends a Try It Out request. Only the method, the URL without query string, the
// status and latency are logged, never header values or bodies.
func (a *API) proxyRequest(c *gin.Context) {
	// The limit is per user, so one script or stuck loop cannot use the server to flood a target.
	if a.proxyLimiter != nil && !a.proxyLimiter.Allow(strconv.FormatInt(auth.CurrentUser(c).ID, 10)) {
		c.Header("Retry-After", a.proxyLimiter.RetryAfter())
		httpx.Error(c, http.StatusTooManyRequests, httpx.CodeRateLimited,
			"Too many Try It Out requests. Wait a moment and try again.", nil)
		return
	}
	var call proxyCall
	if !httpx.BindJSON(c, &call) {
		return
	}
	req := call.Request
	res, err := a.proxy.Do(c.Request.Context(), req)

	var invalid *proxy.InvalidError
	var upstream *proxy.UpstreamError
	logAttrs := []any{
		"request_id", httpx.GetRequestID(c), "user_id", auth.CurrentUser(c).ID,
		"method", req.Method, "target", proxy.LogTarget(req.URL),
	}
	switch {
	case errors.As(err, &invalid):
		httpx.Validation(c, invalid.Fields)
	case errors.As(err, &upstream):
		a.log.Info("proxy failed", append(logAttrs, "code", upstream.Code)...)
		httpx.Error(c, http.StatusBadGateway, upstream.Code, upstream.Message, nil)
	case err != nil:
		httpx.FromErr(c, err)
	default:
		a.log.Info("proxy", append(logAttrs, "status", res.Status, "latency_ms", res.LatencyMS, "bytes", res.Size)...)
		out := proxyResponse{Result: res, ResultID: a.results.put(auth.CurrentUser(c).ID, req, res)}
		if call.ProjectID > 0 && call.EndpointID > 0 {
			out.HistoryID = a.saveHistory(c, call, res)
		}
		// result_id lets the caller share this exact response (see shares.go).
		c.JSON(http.StatusOK, out)
	}
}

type proxyResponse struct {
	*proxy.Result
	ResultID string `json:"result_id"`
	// HistoryID is the saved Try It history entry, when the request named an endpoint.
	HistoryID int64 `json:"history_id,omitempty"`
}
