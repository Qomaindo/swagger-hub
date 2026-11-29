package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"
)

func echoServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Echo", "yes")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"method": r.Method, "path": r.URL.Path, "query": r.URL.RawQuery, "body": string(body),
			"auth": r.Header.Get("Authorization"), "ua": r.Header.Get("User-Agent"),
			"connection": r.Header.Get("X-Hop"), "host": r.Host,
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func upstreamCode(t *testing.T, err error) string {
	t.Helper()
	var up *UpstreamError
	if !errors.As(err, &up) {
		t.Fatalf("err = %v, want UpstreamError", err)
	}
	return up.Code
}

func TestDoEcho(t *testing.T) {
	srv := echoServer(t)
	p := New(Options{AllowPrivate: true})
	res, err := p.Do(context.Background(), Request{
		Method: "post", URL: srv.URL + "/v1/charges?limit=2",
		Headers: []Header{
			{Key: "Authorization", Value: "Bearer abc"},
			{Key: "Content-Type", Value: "application/json"},
			{Key: "Host", Value: "evil.example"},
			{Key: "Connection", Value: "close"},
		},
		Body: `{"amount":1}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != 201 || res.StatusText != "Created" || !res.BodyIsJSON || res.Truncated || res.Binary {
		t.Fatalf("result = %+v", res)
	}
	var got map[string]string
	_ = json.Unmarshal([]byte(res.Body), &got)
	if got["method"] != "POST" || got["path"] != "/v1/charges" || got["query"] != "limit=2" ||
		got["body"] != `{"amount":1}` || got["auth"] != "Bearer abc" || got["ua"] != userAgent {
		t.Fatalf("upstream saw %v", got)
	}
	if strings.Contains(got["host"], "evil") {
		t.Fatalf("Host header forwarded: %v", got["host"])
	}
	found := false
	for _, h := range res.Headers {
		found = found || (h.Key == "X-Echo" && h.Value == "yes")
	}
	if !found {
		t.Fatalf("headers = %+v", res.Headers)
	}
}

func TestDoTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	defer srv.Close()
	p := New(Options{AllowPrivate: true, Timeout: 150 * time.Millisecond})
	start := time.Now()
	_, err := p.Do(context.Background(), Request{Method: "GET", URL: srv.URL})
	if code := upstreamCode(t, err); code != CodeTimeout {
		t.Fatalf("code = %s (%v)", code, err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("timeout not enforced")
	}
}

func TestDoTruncates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":"` + strings.Repeat("é", 100) + `"}`))
	}))
	defer srv.Close()
	p := New(Options{AllowPrivate: true, MaxBody: 50})
	res, err := p.Do(context.Background(), Request{Method: "GET", URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || res.BodyIsJSON || res.Binary || len(res.Body) > 50 || res.Size != 51 {
		t.Fatalf("result = truncated %v json %v binary %v len %d size %d", res.Truncated, res.BodyIsJSON, res.Binary, len(res.Body), res.Size)
	}
}

func TestDoBinary(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G', 0xff, 0xfe})
	}))
	defer srv.Close()
	res, err := New(Options{AllowPrivate: true}).Do(context.Background(), Request{Method: "GET", URL: srv.URL})
	if err != nil || !res.Binary || res.Body != "" || res.Size != 6 {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestDoRedirectCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		if n > 0 {
			http.Redirect(w, r, "/?n="+strconv.Itoa(n-1), http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("done"))
	}))
	defer srv.Close()
	p := New(Options{AllowPrivate: true})

	res, err := p.Do(context.Background(), Request{Method: "GET", URL: srv.URL + "/?n=5"})
	if err != nil || res.Body != "done" {
		t.Fatalf("5 redirects: res %+v err %v", res, err)
	}
	_, err = p.Do(context.Background(), Request{Method: "GET", URL: srv.URL + "/?n=6"})
	if code := upstreamCode(t, err); code != CodeRedirects {
		t.Fatalf("6 redirects code = %s", code)
	}
}

func TestBlockedAddresses(t *testing.T) {
	p := New(Options{AllowPrivate: true, Timeout: 2 * time.Second})
	for _, u := range []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://0.0.0.0/",
		"http://[::ffff:169.254.169.254]/",
		"http://[fe80::1]/",
		"http://[::]/",
	} {
		_, err := p.Do(context.Background(), Request{Method: "GET", URL: u})
		if code := upstreamCode(t, err); code != CodeBlocked {
			t.Errorf("%s: code = %s (%v)", u, code, err)
		}
	}

	// A redirect into the metadata range is caught at connect time too.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/", http.StatusFound)
	}))
	defer srv.Close()
	_, err := p.Do(context.Background(), Request{Method: "GET", URL: srv.URL})
	if code := upstreamCode(t, err); code != CodeBlocked {
		t.Fatalf("redirect to metadata: code = %s", code)
	}
}

func TestPrivateOnlyBlockedWhenFlagOff(t *testing.T) {
	srv := echoServer(t)
	if _, err := New(Options{AllowPrivate: true}).Do(context.Background(), Request{Method: "GET", URL: srv.URL}); err != nil {
		t.Fatalf("allowed: %v", err)
	}
	_, err := New(Options{AllowPrivate: false}).Do(context.Background(), Request{Method: "GET", URL: srv.URL})
	if code := upstreamCode(t, err); code != CodeBlocked {
		t.Fatalf("private with flag off: code = %s", code)
	}

	for addr, blocked := range map[string]bool{
		"10.1.2.3": true, "172.16.0.1": true, "192.168.1.1": true, "127.0.0.1": true, "::1": true,
		"fd12::1": true, "8.8.8.8": false, "2001:4860::8888": false,
	} {
		if got := checkAddr(netip.MustParseAddr(addr), false) != nil; got != blocked {
			t.Errorf("checkAddr(%s, false) blocked = %v, want %v", addr, got, blocked)
		}
		if checkAddr(netip.MustParseAddr(addr), true) != nil {
			t.Errorf("checkAddr(%s, true) blocked", addr)
		}
	}
}

func TestInvalidRequests(t *testing.T) {
	p := New(Options{})
	cases := map[string]Request{
		"method":          {Method: "TRACE", URL: "https://api.example.com"},
		"url":             {Method: "GET", URL: "file:///etc/passwd"},
		"headers.0.key":   {Method: "GET", URL: "https://api.example.com", Headers: []Header{{Key: "Bad Header", Value: "x"}}},
		"headers.0.value": {Method: "GET", URL: "https://api.example.com", Headers: []Header{{Key: "X-A", Value: "a\r\nX-B: 1"}}},
	}
	cases["url "] = Request{Method: "GET", URL: "https://{{base_url}}/x"}
	cases["url  "] = Request{Method: "GET", URL: "http:///nohost"}
	for field, req := range cases {
		_, err := p.Do(context.Background(), req)
		var inv *InvalidError
		if !errors.As(err, &inv) || inv.Fields[strings.TrimSpace(field)] == "" {
			t.Errorf("%q: err = %v", field, err)
		}
	}
}

func TestLogTargetDropsSecrets(t *testing.T) {
	got := LogTarget("https://user:pw@api.example.com/v1/items?api_key=SECRET#frag")
	if got != "https://api.example.com/v1/items" {
		t.Fatalf("LogTarget = %s", got)
	}
}

func TestUnreachableHidesURL(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens now
	_, err := New(Options{AllowPrivate: true}).Do(context.Background(), Request{Method: "GET", URL: url + "/?api_key=SECRET"})
	var up *UpstreamError
	if !errors.As(err, &up) || up.Code != CodeUpstream || strings.Contains(up.Message, "SECRET") {
		t.Fatalf("err = %#v", err)
	}
}
