package tunnel

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// localOpener opens a "tunnel" on 127.0.0.1 so the manager can be tested without ngrok.
func localOpener(t *testing.T) Opener {
	return func(ctx context.Context, o Options) (*Endpoint, error) {
		if o.Authtoken == "bad" {
			return nil, errors.New("authentication failed: token bad is invalid\n  (ERR_NGROK_105)")
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		// Like the ngrok SDK, the tunnel lives only as long as the context it was opened with.
		go func() { <-ctx.Done(); _ = ln.Close() }()
		return &Endpoint{Listener: ln, URL: "http://" + ln.Addr().String() + "/", Close: ln.Close}, nil
	}
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Get(url)
	if err != nil {
		return 0, err.Error()
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestManagerLifecycle(t *testing.T) {
	m := New(localOpener(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.SetHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "served "+r.URL.Path)
	}))
	if s := m.Status(); s.State != StateDisconnected || m.PublicURL() != "" {
		t.Fatalf("initial = %+v", s)
	}

	s := m.Connect(context.Background(), Options{Authtoken: "bad"})
	if s.State != StateError || strings.Contains(s.Error, "bad") || strings.Contains(s.Error, "\n") {
		t.Fatalf("failed connect = %+v", s)
	}

	// The tunnel outlives the request that connected it (its context ends right after).
	reqCtx, endRequest := context.WithCancel(context.Background())
	s = m.Connect(reqCtx, Options{Authtoken: "good"})
	endRequest()
	time.Sleep(50 * time.Millisecond)
	if s.State != StateConnected || strings.HasSuffix(s.URL, "/") || m.PublicURL() != s.URL || m.Status().State != StateConnected {
		t.Fatalf("connect = %+v", s)
	}
	if code, body := get(t, s.URL+"/s/abc"); code != 200 || body != "served /s/abc" {
		t.Fatalf("through tunnel = %d %q", code, body)
	}

	// Connecting again replaces the old tunnel.
	first := s.URL
	s = m.Connect(context.Background(), Options{Authtoken: "good"})
	if s.State != StateConnected || s.URL == first {
		t.Fatalf("reconnect = %+v", s)
	}
	if code, _ := get(t, first+"/s/abc"); code != 0 {
		t.Errorf("old tunnel still serves: %d", code)
	}

	m.Disconnect()
	if code, _ := get(t, s.URL+"/s/abc"); code != 0 || m.Status().State != StateDisconnected {
		t.Errorf("after disconnect = %d %+v", code, m.Status())
	}
}

func TestManagerConnectTimeout(t *testing.T) {
	m := New(func(ctx context.Context, o Options) (*Endpoint, error) {
		<-ctx.Done() // never comes up
		return nil, ctx.Err()
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.ConnectTimeout = 100 * time.Millisecond
	s := m.Connect(context.Background(), Options{Authtoken: "slow"})
	if s.State != StateError || !strings.Contains(s.Error, "Timed out") {
		t.Fatalf("timeout = %+v", s)
	}
}
