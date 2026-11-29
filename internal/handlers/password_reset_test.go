package handlers

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"swagger-hub/internal/auth"
	"swagger-hub/internal/config"
	mailer "swagger-hub/internal/mail"
	"swagger-hub/internal/store"
)

// fakeMailer records messages instead of sending them.
type fakeMailer struct {
	mu   sync.Mutex
	sent []mailer.Message
	ch   chan mailer.Message
}

func newFakeMailer() *fakeMailer { return &fakeMailer{ch: make(chan mailer.Message, 10)} }

func (f *fakeMailer) Send(_ context.Context, m mailer.Message) error {
	f.mu.Lock()
	f.sent = append(f.sent, m)
	f.mu.Unlock()
	f.ch <- m
	return nil
}

func (f *fakeMailer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

var resetLinkRe = regexp.MustCompile(`https://hub\.example\.com/reset-password#token=([A-Za-z0-9_-]+)`)

func resetServer(t *testing.T, m mailer.Sender, publicURL string) *testServer {
	s := newTestServer(t)
	s.r = NewRouter(Deps{
		Config: config.Config{ProxyTimeout: 5 * time.Second, PublicBaseURL: publicURL},
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Store:  s.store,
		Auth:   auth.New(testJWTSecret, s.store, false),
		Mailer: m,
	})
	return s
}

func TestPasswordReset(t *testing.T) {
	fm := newFakeMailer()
	s := resetServer(t, fm, "https://hub.example.com")
	s.createUser("ana@example.com", "old-password", store.RoleViewer, store.StatusActive)
	s.createUser("gone@example.com", "old-password", store.RoleViewer, store.StatusInactive)

	// The sign-in page offers the link.
	if res := s.client().do(http.MethodGet, "/login", nil); !strings.Contains(res.Body.String(), `href="/forgot-password"`) {
		t.Fatal("login page has no forgot password link")
	}

	// An existing session, to check the reset signs it out.
	old := s.client()
	old.login("ana@example.com", "old-password")

	c := s.client()
	// Same answer for an unknown address, an inactive user and a real one.
	var answers []string
	for _, email := range []string{"nobody@example.com", "gone@example.com", "ANA@example.com"} {
		res := c.do(http.MethodPost, "/api/v1/auth/forgot", map[string]string{"email": email})
		if res.Code != http.StatusAccepted {
			t.Fatalf("forgot %s = %d %s", email, res.Code, res.Body.String())
		}
		answers = append(answers, res.Body.String())
	}
	if answers[0] != answers[1] || answers[1] != answers[2] {
		t.Fatalf("answers differ: %v", answers)
	}
	var msg mailer.Message
	select {
	case msg = <-fm.ch:
	case <-time.After(10 * time.Second):
		t.Fatal("no email sent")
	}
	if msg.To != "ana@example.com" {
		t.Fatalf("sent to %q", msg.To)
	}
	m := resetLinkRe.FindStringSubmatch(msg.Text)
	if m == nil {
		t.Fatalf("no link in %q", msg.Text)
	}
	token := m[1]

	// Asking again within the cooldown sends nothing more.
	c.do(http.MethodPost, "/api/v1/auth/forgot", map[string]string{"email": "ana@example.com"})
	time.Sleep(300 * time.Millisecond)
	if n := fm.count(); n != 1 {
		t.Fatalf("emails = %d, want 1", n)
	}

	// Bad input.
	if res := c.do(http.MethodPost, "/api/v1/auth/forgot", map[string]string{"email": "not-an-email"}); res.Code != http.StatusUnprocessableEntity && res.Code != http.StatusBadRequest {
		t.Fatalf("bad email = %d", res.Code)
	}
	res := c.do(http.MethodPost, "/api/v1/auth/reset", map[string]string{"token": token, "password": "short"})
	if res.Code == http.StatusNoContent || !strings.Contains(res.Body.String(), "password") {
		t.Fatalf("short password = %d %s", res.Code, res.Body.String())
	}
	res = c.do(http.MethodPost, "/api/v1/auth/reset", map[string]string{"token": token + "x", "password": "new-password-1"})
	if res.Code == http.StatusNoContent || !strings.Contains(res.Body.String(), "expired or was already used") {
		t.Fatalf("wrong token = %d %s", res.Code, res.Body.String())
	}

	// The real reset.
	if res := c.do(http.MethodPost, "/api/v1/auth/reset", map[string]string{"token": token, "password": "new-password-1"}); res.Code != http.StatusNoContent {
		t.Fatalf("reset = %d %s", res.Code, res.Body.String())
	}
	// The link works once.
	if res := c.do(http.MethodPost, "/api/v1/auth/reset", map[string]string{"token": token, "password": "new-password-2"}); res.Code == http.StatusNoContent {
		t.Fatal("link used twice")
	}
	// The old session is signed out; the old password no longer works; the new one does.
	if res := old.do(http.MethodGet, "/api/v1/me", nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("old session = %d", res.Code)
	}
	if res := s.client().do(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": "ana@example.com", "password": "old-password"}); res.Code == http.StatusOK {
		t.Fatal("old password still works")
	}
	fresh := s.client()
	fresh.login("ana@example.com", "new-password-1")
	if res := fresh.do(http.MethodGet, "/api/v1/me", nil); res.Code != http.StatusOK {
		t.Fatalf("new session = %d", res.Code)
	}

	// An expired link does not work.
	u, _ := s.store.GetUserByEmail(context.Background(), "ana@example.com")
	if err := s.store.CreatePasswordReset(context.Background(), u.ID, hashResetToken("expired-token-value-123456"), time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if res := c.do(http.MethodPost, "/api/v1/auth/reset", map[string]string{"token": "expired-token-value-123456", "password": "new-password-3"}); res.Code == http.StatusNoContent {
		t.Fatal("expired link worked")
	}
}

func TestPasswordResetOff(t *testing.T) {
	// No mailer, or a mailer without PUBLIC_BASE_URL: the feature is off.
	for _, s := range []*testServer{resetServer(t, nil, "https://hub.example.com"), resetServer(t, newFakeMailer(), "")} {
		if res := s.client().do(http.MethodPost, "/api/v1/auth/forgot", map[string]string{"email": "a@example.com"}); res.Code != http.StatusNotFound {
			t.Fatalf("forgot = %d", res.Code)
		}
		if res := s.client().do(http.MethodPost, "/api/v1/auth/reset", map[string]string{"token": "x", "password": "new-password-1"}); res.Code != http.StatusNotFound {
			t.Fatalf("reset = %d", res.Code)
		}
		body := s.client().do(http.MethodGet, "/login", nil).Body.String()
		if strings.Contains(body, `href="/forgot-password"`) || !strings.Contains(body, "Ask a Swagger Hub admin") {
			t.Fatal("login page offers reset while it is off")
		}
	}
}
