package auth

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"

	"swagger-hub/internal/httpx"
)

// Limiter is a per-key token bucket (keyed by client IP), used to slow down password guessing.
// Idle keys are swept lazily, so no background goroutine is needed.
type Limiter struct {
	mu        sync.Mutex
	visitors  map[string]*visitor
	every     time.Duration
	burst     int
	idleTTL   time.Duration
	lastSweep time.Time
	now       func() time.Time
}

type visitor struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

// NewLimiter allows `perMinute` requests per minute per key, with bursts up to the same number.
func NewLimiter(perMinute int) *Limiter {
	return &Limiter{
		visitors: map[string]*visitor{},
		every:    time.Minute / time.Duration(perMinute),
		burst:    perMinute,
		idleTTL:  10 * time.Minute,
		now:      time.Now,
	}
}

// Allow consumes one token for key and reports whether the request may proceed.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if now.Sub(l.lastSweep) > l.idleTTL {
		for k, v := range l.visitors {
			if now.Sub(v.lastSeen) > l.idleTTL {
				delete(l.visitors, k)
			}
		}
		l.lastSweep = now
	}

	v, ok := l.visitors[key]
	if !ok {
		v = &visitor{lim: rate.NewLimiter(rate.Every(l.every), l.burst)}
		l.visitors[key] = v
	}
	v.lastSeen = now
	return v.lim.AllowN(now, 1)
}

// size returns the number of tracked keys (for tests).
func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.visitors)
}

// Middleware rejects over-limit clients with 429 and a Retry-After header.
func (l *Limiter) Middleware() gin.HandlerFunc {
	return l.MiddlewareWith("Too many login attempts. Please wait a minute and try again.")
}

// MiddlewareWith is Middleware with its own message for the 429 response.
func (l *Limiter) MiddlewareWith(message string) gin.HandlerFunc {
	retryAfter := strconv.Itoa(int(l.every.Seconds()) + 1)
	return func(c *gin.Context) {
		if !l.Allow(c.ClientIP()) {
			c.Header("Retry-After", retryAfter)
			httpx.Error(c, http.StatusTooManyRequests, httpx.CodeRateLimited,
				message, nil)
			return
		}
		c.Next()
	}
}

// RetryAfter is the Retry-After value (seconds) to send with a 429 from this limiter.
func (l *Limiter) RetryAfter() string {
	return strconv.Itoa(int(l.every.Seconds()) + 1)
}
