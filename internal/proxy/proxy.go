// Package proxy forwards Try It Out requests from the browser to the target API, so they are not
// blocked by CORS. It refuses metadata and link-local addresses (and optionally private ones).
package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Defaults and limits.
const (
	DefaultTimeout = 30 * time.Second
	DefaultMaxBody = 5 << 20 // response bytes kept
	MaxRedirects   = 5
	maxHeaders     = 100
	maxURLLen      = 8000
	userAgent      = "SwaggerHub-TryItOut/1.0"
)

var allowedMethods = map[string]bool{
	http.MethodGet: true, http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true,
	http.MethodDelete: true, http.MethodHead: true, http.MethodOptions: true,
}

// hopByHop headers describe one connection and are never forwarded. Host and Content-Length are
// derived from the URL and body. Accept-Encoding is left to the transport so gzip is decoded.
var dropped = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Proxy-Authorization": true,
	"Proxy-Connection": true, "Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
	"Host": true, "Content-Length": true, "Accept-Encoding": true,
}

var headerNameRe = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")

// Header is one request or response header.
type Header struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Request is what the browser asks the proxy to send. Variables are already resolved.
type Request struct {
	Method  string   `json:"method"`
	URL     string   `json:"url"`
	Headers []Header `json:"headers"`
	Body    string   `json:"body"`
}

// Result is the upstream response.
type Result struct {
	Status     int      `json:"status"`
	StatusText string   `json:"status_text"`
	LatencyMS  int64    `json:"latency_ms"`
	Headers    []Header `json:"headers"`
	Body       string   `json:"body"`
	BodyIsJSON bool     `json:"body_is_json"`
	Truncated  bool     `json:"truncated"`
	// Size is the number of body bytes received (up to the cap plus one).
	Size int `json:"size"`
	// Binary is set when the body is not UTF-8 text; Body is then empty.
	Binary bool `json:"binary"`
}

// InvalidError means the request itself is unusable; Fields maps request fields to messages.
type InvalidError struct{ Fields map[string]string }

func (e *InvalidError) Error() string { return fmt.Sprintf("invalid proxy request: %v", e.Fields) }

// Upstream error codes.
const (
	CodeBlocked   = "blocked_address"
	CodeTimeout   = "upstream_timeout"
	CodeRedirects = "too_many_redirects"
	CodeUpstream  = "upstream_error"
)

// UpstreamError means the target could not be reached or did not answer properly.
type UpstreamError struct {
	Code    string
	Message string
	Err     error
}

func (e *UpstreamError) Error() string { return e.Code + ": " + e.Message }
func (e *UpstreamError) Unwrap() error { return e.Err }

var errTooManyRedirects = errors.New("too many redirects")

// Options configure a Proxy. Zero values use the defaults.
type Options struct {
	Timeout      time.Duration
	AllowPrivate bool
	MaxBody      int64
}

// Proxy sends Try It Out requests.
type Proxy struct {
	client  *http.Client
	timeout time.Duration
	maxBody int64
}

// New builds a Proxy whose connections are checked by the address guard.
func New(o Options) *Proxy {
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.MaxBody <= 0 {
		o.MaxBody = DefaultMaxBody
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: dialControl(o.AllowPrivate)}
	transport := &http.Transport{
		Proxy:                 nil, // never route through HTTP(S)_PROXY: the guard must see the real target
		DialContext:           guardedDial(dialer, o.AllowPrivate),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          50,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return &Proxy{
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, via []*http.Request) error {
				if len(via) > MaxRedirects {
					return errTooManyRedirects
				}
				return nil
			},
		},
		timeout: o.Timeout,
		maxBody: o.MaxBody,
	}
}

// Timeout is the per-request limit.
func (p *Proxy) Timeout() time.Duration { return p.timeout }

// Do sends the request and reads at most MaxBody bytes of the response. The latency covers sending
// the request through reading the body.
func (p *Proxy) Do(ctx context.Context, in Request) (*Result, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	req, err := build(ctx, in)
	if err != nil {
		return nil, err
	}

	start := time.Now()
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, p.classify(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, p.maxBody+1))
	latency := time.Since(start)
	if err != nil {
		return nil, p.classify(err)
	}

	res := &Result{
		Status:     resp.StatusCode,
		StatusText: statusText(resp),
		LatencyMS:  latency.Milliseconds(),
		Headers:    flatten(resp.Header),
		Size:       len(data),
	}
	if int64(len(data)) > p.maxBody {
		res.Truncated = true
		data = data[:p.maxBody]
		// Don't report a rune cut in half as binary.
		for i := 0; i < utf8.UTFMax-1 && len(data) > 0 && !utf8.Valid(data); i++ {
			data = data[:len(data)-1]
		}
	}
	if utf8.Valid(data) {
		res.Body = string(data)
		res.BodyIsJSON = !res.Truncated && len(data) > 0 && json.Valid(data)
	} else {
		res.Binary = true
	}
	return res, nil
}

// LogTarget is the URL without user info, query or fragment, which may carry credentials.
func LogTarget(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid url)"
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

func build(ctx context.Context, in Request) (*http.Request, error) {
	fields := map[string]string{}
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if !allowedMethods[method] {
		fields["method"] = "Use GET, POST, PUT, PATCH, DELETE, HEAD or OPTIONS."
	}
	raw := strings.TrimSpace(in.URL)
	u, err := url.Parse(raw)
	switch {
	case raw == "":
		fields["url"] = "URL is required."
	case err != nil || len(raw) > maxURLLen:
		fields["url"] = "Not a valid URL."
	case u.Scheme != "http" && u.Scheme != "https":
		fields["url"] = "URL must start with http:// or https://."
	case u.Hostname() == "":
		fields["url"] = "URL needs a host name."
	case strings.Contains(raw, "{{"):
		fields["url"] = "URL still contains an unresolved {{variable}}."
	}
	if len(in.Headers) > maxHeaders {
		fields["headers"] = fmt.Sprintf("At most %d headers.", maxHeaders)
	}
	for i, h := range in.Headers {
		if !headerNameRe.MatchString(h.Key) {
			fields[fmt.Sprintf("headers.%d.key", i)] = "Not a valid header name."
		}
		if strings.ContainsAny(h.Value, "\r\n\x00") {
			fields[fmt.Sprintf("headers.%d.value", i)] = "Header value must be a single line."
		}
	}
	if len(fields) > 0 {
		return nil, &InvalidError{Fields: fields}
	}

	var body io.Reader
	if in.Body != "" && method != http.MethodHead {
		body = strings.NewReader(in.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, &InvalidError{Fields: map[string]string{"url": "Not a valid URL."}}
	}
	for _, h := range in.Headers {
		name := http.CanonicalHeaderKey(h.Key)
		if dropped[name] {
			continue
		}
		req.Header.Add(name, h.Value)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", userAgent)
	}
	return req, nil
}

func (p *Proxy) classify(err error) error {
	var urlErr *url.Error
	inner := err
	if errors.As(err, &urlErr) {
		inner = urlErr.Err // url.Error's text repeats the URL, which may hold credentials
	}
	var blocked *BlockedError
	switch {
	case errors.As(err, &blocked):
		return &UpstreamError{Code: CodeBlocked, Message: blocked.Error(), Err: err}
	case errors.Is(err, errTooManyRedirects):
		return &UpstreamError{Code: CodeRedirects, Message: fmt.Sprintf("Stopped after %d redirects.", MaxRedirects), Err: err}
	case errors.Is(err, context.DeadlineExceeded) || (urlErr != nil && urlErr.Timeout()):
		return &UpstreamError{Code: CodeTimeout, Message: fmt.Sprintf("The API did not respond within %s.", p.timeout), Err: err}
	default:
		return &UpstreamError{Code: CodeUpstream, Message: "Could not reach the API: " + inner.Error(), Err: err}
	}
}

func statusText(resp *http.Response) string {
	if t := strings.TrimSpace(strings.TrimPrefix(resp.Status, fmt.Sprint(resp.StatusCode))); t != "" {
		return t
	}
	return http.StatusText(resp.StatusCode)
}

func flatten(h http.Header) []Header {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Header, 0, len(keys))
	for _, k := range keys {
		for _, v := range h[k] {
			out = append(out, Header{Key: k, Value: v})
		}
	}
	return out
}
