// Package config loads runtime settings from the environment (and an optional .env file).
package config

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

const (
	EnvDevelopment = "development"
	EnvProduction  = "production"

	minJWTSecretLen = 32
)

// Config holds every setting the server needs.
type Config struct {
	DatabaseURL       string
	JWTSecret         string
	Port              string
	ProxyTimeout      time.Duration
	ProxyAllowPrivate bool
	SeedAdminPassword string
	AppEnv            string
	// TrustedProxies lists the reverse proxies (IPs or CIDRs) whose X-Forwarded-For is believed
	// when working out the client address. Empty means no proxy: the socket address is the client.
	TrustedProxies []string
	// PublicBaseURL is where people outside reach this server, e.g. https://swagger-hub.example.com.
	// When empty, shared links need the ngrok plugin and reset by email is off.
	PublicBaseURL string
	// ProxyRateLimit is how many Try It Out requests one user may send per minute (0: no limit).
	ProxyRateLimit int
	// SMTP sends password reset emails. Mail is off while SMTP.Host is empty.
	SMTP SMTPConfig
}

// SMTPConfig is the mail server used for password reset emails.
type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	// From is the sender, e.g. "Swagger Hub <no-reply@example.com>".
	From string
	// TLS is "starttls" (upgrade a plain connection, port 587), "tls" (implicit TLS, port 465)
	// or "none" (only for a local relay).
	TLS string
}

// MailEnabled reports whether an SMTP server is configured.
func (c Config) MailEnabled() bool { return c.SMTP.Host != "" }

// IsProduction reports whether the app runs in production mode.
func (c Config) IsProduction() bool { return c.AppEnv == EnvProduction }

// Addr returns the listen address, e.g. ":8080".
func (c Config) Addr() string { return ":" + c.Port }

// Load reads .env (if present) and then the process environment.
// Existing environment variables take precedence over .env values.
func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("reading .env: %w", err)
	}
	return FromLookup(os.LookupEnv)
}

// FromLookup builds a Config from a lookup function. It is separated from Load for testing.
func FromLookup(lookup func(string) (string, bool)) (Config, error) {
	get := func(key, def string) string {
		if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}

	cfg := Config{
		DatabaseURL:       get("DATABASE_URL", ""),
		JWTSecret:         get("JWT_SECRET", ""),
		Port:              get("PORT", "8080"),
		SeedAdminPassword: get("SEED_ADMIN_PASSWORD", ""),
		AppEnv:            strings.ToLower(get("APP_ENV", EnvDevelopment)),
	}

	var problems []string

	if cfg.DatabaseURL == "" {
		problems = append(problems, "DATABASE_URL is required (e.g. postgres://user:pass@host:5432/swagger_hub?sslmode=require)")
	}
	if cfg.JWTSecret == "" {
		problems = append(problems, "JWT_SECRET is required")
	} else if len(cfg.JWTSecret) < minJWTSecretLen {
		problems = append(problems, fmt.Sprintf("JWT_SECRET must be at least %d characters", minJWTSecretLen))
	}
	if cfg.AppEnv != EnvDevelopment && cfg.AppEnv != EnvProduction {
		problems = append(problems, `APP_ENV must be "development" or "production"`)
	}
	if p, err := strconv.Atoi(cfg.Port); err != nil || p < 1 || p > 65535 {
		problems = append(problems, "PORT must be a number between 1 and 65535")
	}

	timeout, err := time.ParseDuration(get("PROXY_TIMEOUT", "30s"))
	if err != nil || timeout <= 0 {
		problems = append(problems, `PROXY_TIMEOUT must be a positive duration such as "30s"`)
	}
	cfg.ProxyTimeout = timeout

	allow, err := strconv.ParseBool(get("PROXY_ALLOW_PRIVATE", "true"))
	if err != nil {
		problems = append(problems, "PROXY_ALLOW_PRIVATE must be true or false")
	}
	cfg.ProxyAllowPrivate = allow

	for _, p := range strings.Split(get("TRUSTED_PROXIES", ""), ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if net.ParseIP(p) == nil {
			if _, _, err := net.ParseCIDR(p); err != nil {
				problems = append(problems, fmt.Sprintf("TRUSTED_PROXIES: %q is not an IP address or CIDR range", p))
				continue
			}
		}
		cfg.TrustedProxies = append(cfg.TrustedProxies, p)
	}

	if raw := get("PUBLIC_BASE_URL", ""); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			problems = append(problems, "PUBLIC_BASE_URL must be an http(s) address such as https://swagger-hub.example.com")
		} else {
			cfg.PublicBaseURL = strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")
		}
	}

	if n, err := strconv.Atoi(get("PROXY_RATE_LIMIT", "120")); err != nil || n < 0 || n > 100000 {
		problems = append(problems, "PROXY_RATE_LIMIT must be a number of requests per minute (0 turns the limit off)")
	} else {
		cfg.ProxyRateLimit = n
	}

	if host := get("SMTP_HOST", ""); host != "" {
		s := SMTPConfig{
			Host:     host,
			Username: get("SMTP_USERNAME", ""),
			// The password is used as given: spaces can be part of it.
			Password: rawGet(lookup, "SMTP_PASSWORD"),
			From:     get("SMTP_FROM", ""),
		}
		port, err := strconv.Atoi(get("SMTP_PORT", "587"))
		if err != nil || port < 1 || port > 65535 {
			problems = append(problems, "SMTP_PORT must be a number between 1 and 65535")
		}
		s.Port = port
		defTLS := "starttls"
		if port == 465 {
			defTLS = "tls"
		}
		s.TLS = strings.ToLower(get("SMTP_TLS", defTLS))
		if s.TLS != "starttls" && s.TLS != "tls" && s.TLS != "none" {
			problems = append(problems, `SMTP_TLS must be "starttls", "tls" or "none"`)
		}
		if a, err := mail.ParseAddress(s.From); err != nil || strings.ContainsAny(s.From, "\r\n") {
			problems = append(problems, `SMTP_FROM must be a sender address such as "Swagger Hub <no-reply@example.com>"`)
		} else if a.Address == "" {
			problems = append(problems, "SMTP_FROM needs an email address")
		}
		if (s.Username == "") != (s.Password == "") {
			problems = append(problems, "set both SMTP_USERNAME and SMTP_PASSWORD, or neither")
		}
		cfg.SMTP = s
	}

	if len(problems) > 0 {
		return Config{}, fmt.Errorf("invalid configuration:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return cfg, nil
}

// rawGet returns a value without trimming it, or "" when unset.
func rawGet(lookup func(string) (string, bool), key string) string {
	v, _ := lookup(key)
	return v
}
