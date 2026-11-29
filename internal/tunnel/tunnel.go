// Package tunnel runs the ngrok tunnel that makes shared response links reachable from outside a
// laptop or private network. It serves its own handler, so the rest of the app stays private.
package tunnel

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// State of the tunnel.
type State string

const (
	StateDisconnected State = "disconnected"
	StateConnecting   State = "connecting"
	StateConnected    State = "connected"
	StateError        State = "error"
)

// Status describes the tunnel for the Plugin page and the share dialog.
type Status struct {
	State State     `json:"state"`
	URL   string    `json:"url,omitempty"`
	Error string    `json:"error,omitempty"`
	Since time.Time `json:"since"`
}

// Options are what an Opener needs to open a tunnel.
type Options struct {
	Authtoken string
	// Domain is an optional reserved domain such as team.ngrok-free.app; empty lets ngrok pick.
	Domain string
}

// Endpoint is an open tunnel: connections arrive on Listener, people reach it at URL.
type Endpoint struct {
	Listener net.Listener
	URL      string
	Close    func() error
}

// Opener opens a tunnel. Ngrok is the real one; tests use a local listener.
type Opener func(ctx context.Context, o Options) (*Endpoint, error)

// Manager owns at most one tunnel at a time.
type Manager struct {
	open Opener
	log  *slog.Logger
	// ConnectTimeout limits how long Connect waits; zero means DefaultConnectTimeout.
	ConnectTimeout time.Duration

	mu      sync.Mutex
	handler http.Handler
	status  Status
	cur     *running
	gen     int // bumped on every Connect/Disconnect, so a stale attempt cannot win
}

type running struct {
	ep      *Endpoint
	srv     *http.Server
	endLife context.CancelFunc
}

// DefaultConnectTimeout is how long Connect waits for a tunnel to open.
const DefaultConnectTimeout = 30 * time.Second

func (m *Manager) connectTimeout() time.Duration {
	if m.ConnectTimeout > 0 {
		return m.ConnectTimeout
	}
	return DefaultConnectTimeout
}

// New returns a disconnected manager.
func New(open Opener, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{open: open, log: log, status: Status{State: StateDisconnected, Since: time.Now()}}
}

// SetHandler sets what the tunnel serves. It applies to tunnels opened afterwards.
func (m *Manager) SetHandler(h http.Handler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.handler = h
}

// Status returns the current state.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// PublicURL is the tunnel's address while connected, otherwise "".
func (m *Manager) PublicURL() string {
	s := m.Status()
	if s.State != StateConnected {
		return ""
	}
	return s.URL
}

// Connect replaces any open tunnel with a new one and waits until it is up (or failed).
func (m *Manager) Connect(ctx context.Context, o Options) Status {
	m.mu.Lock()
	m.stopLocked()
	m.gen++
	gen := m.gen
	handler := m.handler
	m.status = Status{State: StateConnecting, Since: time.Now()}
	m.mu.Unlock()

	if handler == nil {
		handler = http.NotFoundHandler()
	}
	// The ngrok SDK closes the tunnel when its context ends, so it gets one that lives until stop,
	// not the request's. The open timeout is enforced separately.
	life, endLife := context.WithCancel(context.WithoutCancel(ctx))
	type opened struct {
		ep  *Endpoint
		err error
	}
	done := make(chan opened, 1)
	go func() {
		if m.open == nil {
			done <- opened{err: errors.New("tunnel: no opener configured")}
			return
		}
		ep, err := m.open(life, o)
		done <- opened{ep, err}
	}()
	var res opened
	timer := time.NewTimer(m.connectTimeout())
	select {
	case res = <-done:
		timer.Stop()
	case <-timer.C:
		endLife()
		res = opened{err: context.DeadlineExceeded}
		go func() { // close it if it still comes up
			if late := <-done; late.ep != nil {
				_ = late.ep.Close()
			}
		}()
	}
	ep, err := res.ep, res.err

	m.mu.Lock()
	defer m.mu.Unlock()
	if gen != m.gen { // Disconnect or another Connect came first
		if ep != nil {
			_ = ep.Close()
		}
		endLife()
		return m.status
	}
	if err != nil {
		endLife()
		msg := cleanError(err, o.Authtoken)
		m.log.Warn("tunnel failed to connect", "err", msg)
		m.status = Status{State: StateError, Error: msg, Since: time.Now()}
		return m.status
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	m.cur = &running{ep: ep, srv: srv, endLife: endLife}
	m.status = Status{State: StateConnected, URL: strings.TrimRight(ep.URL, "/"), Since: time.Now()}
	m.log.Info("tunnel connected", "url", m.status.URL)
	go func() {
		err := srv.Serve(ep.Listener)
		m.mu.Lock()
		defer m.mu.Unlock()
		if gen != m.gen || m.cur == nil {
			return // closed on purpose
		}
		m.cur = nil
		_ = ep.Close()
		endLife()
		msg := "The tunnel closed unexpectedly. Connect again."
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.log.Warn("tunnel closed", "err", err)
		}
		m.status = Status{State: StateError, Error: msg, Since: time.Now()}
	}()
	return m.status
}

// Disconnect closes the tunnel, if any.
func (m *Manager) Disconnect() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gen++
	wasUp := m.cur != nil
	m.stopLocked()
	m.status = Status{State: StateDisconnected, Since: time.Now()}
	if wasUp {
		m.log.Info("tunnel disconnected")
	}
}

func (m *Manager) stopLocked() {
	if m.cur == nil {
		return
	}
	_ = m.cur.srv.Close()
	_ = m.cur.ep.Close()
	m.cur.endLife()
	m.cur = nil
}

// cleanError makes a provider error fit for the Plugin page: one line, never the token itself.
func cleanError(err error, token string) string {
	msg := err.Error()
	if token != "" {
		msg = strings.ReplaceAll(msg, token, "••••")
	}
	msg = strings.Join(strings.Fields(msg), " ")
	if len(msg) > 400 {
		msg = msg[:400] + "…"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Timed out connecting to ngrok. Check the internet connection and try again."
	}
	return msg
}
