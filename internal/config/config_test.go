package config

import (
	"strings"
	"testing"
	"time"
)

func lookupFrom(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func validEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL": "postgres://u:p@localhost:5432/db",
		"JWT_SECRET":   strings.Repeat("x", 32),
	}
}

func TestFromLookupDefaults(t *testing.T) {
	cfg, err := FromLookup(lookupFrom(validEnv()))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Port != "8080" || cfg.Addr() != ":8080" {
		t.Errorf("port = %q, addr = %q", cfg.Port, cfg.Addr())
	}
	if cfg.ProxyTimeout != 30*time.Second {
		t.Errorf("proxy timeout = %v", cfg.ProxyTimeout)
	}
	if !cfg.ProxyAllowPrivate {
		t.Error("proxy allow private should default to true")
	}
	if cfg.AppEnv != EnvDevelopment || cfg.IsProduction() {
		t.Errorf("app env = %q", cfg.AppEnv)
	}
}

func TestFromLookupOverrides(t *testing.T) {
	env := validEnv()
	env["PORT"] = "9090"
	env["PROXY_TIMEOUT"] = "5s"
	env["PROXY_ALLOW_PRIVATE"] = "false"
	env["APP_ENV"] = "Production"
	env["SEED_ADMIN_PASSWORD"] = "secret123"

	cfg, err := FromLookup(lookupFrom(env))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Port != "9090" || cfg.ProxyTimeout != 5*time.Second || cfg.ProxyAllowPrivate ||
		!cfg.IsProduction() || cfg.SeedAdminPassword != "secret123" {
		t.Errorf("overrides not applied: %+v", cfg)
	}
}

func TestFromLookupErrors(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(map[string]string)
		wantMsg string
	}{
		{"missing db", func(m map[string]string) { delete(m, "DATABASE_URL") }, "DATABASE_URL is required"},
		{"blank db", func(m map[string]string) { m["DATABASE_URL"] = "  " }, "DATABASE_URL is required"},
		{"missing secret", func(m map[string]string) { delete(m, "JWT_SECRET") }, "JWT_SECRET is required"},
		{"short secret", func(m map[string]string) { m["JWT_SECRET"] = "short" }, "at least 32"},
		{"bad env", func(m map[string]string) { m["APP_ENV"] = "staging" }, "APP_ENV"},
		{"bad port", func(m map[string]string) { m["PORT"] = "abc" }, "PORT"},
		{"port out of range", func(m map[string]string) { m["PORT"] = "70000" }, "PORT"},
		{"bad timeout", func(m map[string]string) { m["PROXY_TIMEOUT"] = "soon" }, "PROXY_TIMEOUT"},
		{"negative timeout", func(m map[string]string) { m["PROXY_TIMEOUT"] = "-1s" }, "PROXY_TIMEOUT"},
		{"bad bool", func(m map[string]string) { m["PROXY_ALLOW_PRIVATE"] = "maybe" }, "PROXY_ALLOW_PRIVATE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := validEnv()
			tc.mutate(env)
			_, err := FromLookup(lookupFrom(env))
			if err == nil || !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("want error containing %q, got %v", tc.wantMsg, err)
			}
		})
	}
}

func TestFromLookupReportsAllProblems(t *testing.T) {
	_, err := FromLookup(lookupFrom(map[string]string{}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"DATABASE_URL", "JWT_SECRET"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

func TestFromLookupTrustedProxies(t *testing.T) {
	env := validEnv()
	cfg, err := FromLookup(lookupFrom(env))
	if err != nil || len(cfg.TrustedProxies) != 0 {
		t.Fatalf("default should trust no proxy: %v %v", cfg.TrustedProxies, err)
	}

	env["TRUSTED_PROXIES"] = " 127.0.0.1 , ::1,10.0.0.0/8,, "
	cfg, err = FromLookup(lookupFrom(env))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.Join(cfg.TrustedProxies, "|"); got != "127.0.0.1|::1|10.0.0.0/8" {
		t.Errorf("trusted proxies = %q", got)
	}

	env["TRUSTED_PROXIES"] = "127.0.0.1,nginx.local"
	if _, err := FromLookup(lookupFrom(env)); err == nil || !strings.Contains(err.Error(), "TRUSTED_PROXIES") {
		t.Errorf("a host name should be rejected, got %v", err)
	}
}

func TestFromLookupPublicBaseURL(t *testing.T) {
	env := validEnv()
	env["PUBLIC_BASE_URL"] = " https://swagger-hub.example.com/ "
	cfg, err := FromLookup(lookupFrom(env))
	if err != nil || cfg.PublicBaseURL != "https://swagger-hub.example.com" {
		t.Fatalf("public base url = %q %v", cfg.PublicBaseURL, err)
	}
	for _, bad := range []string{"swagger-hub.example.com", "ftp://x.example.com", "https://u:p@x.example.com", "https://x.example.com/?a=1"} {
		env["PUBLIC_BASE_URL"] = bad
		if _, err := FromLookup(lookupFrom(env)); err == nil || !strings.Contains(err.Error(), "PUBLIC_BASE_URL") {
			t.Errorf("%q should be rejected, got %v", bad, err)
		}
	}
}

func TestProxyRateLimit(t *testing.T) {
	cfg, err := FromLookup(lookupFrom(validEnv()))
	if err != nil || cfg.ProxyRateLimit != 120 {
		t.Fatalf("default = %d, %v", cfg.ProxyRateLimit, err)
	}
	env := validEnv()
	env["PROXY_RATE_LIMIT"] = "0"
	if cfg, err := FromLookup(lookupFrom(env)); err != nil || cfg.ProxyRateLimit != 0 {
		t.Fatalf("off = %d, %v", cfg.ProxyRateLimit, err)
	}
	env["PROXY_RATE_LIMIT"] = "-1"
	if _, err := FromLookup(lookupFrom(env)); err == nil || !strings.Contains(err.Error(), "PROXY_RATE_LIMIT") {
		t.Fatalf("negative accepted: %v", err)
	}
}

func TestSMTP(t *testing.T) {
	cfg, err := FromLookup(lookupFrom(validEnv()))
	if err != nil || cfg.MailEnabled() {
		t.Fatalf("mail on without SMTP_HOST: %v", err)
	}

	env := validEnv()
	env["SMTP_HOST"] = "smtp.example.com"
	env["SMTP_FROM"] = "Swagger Hub <no-reply@example.com>"
	env["SMTP_USERNAME"] = "mailer"
	env["SMTP_PASSWORD"] = " pass with spaces "
	cfg, err = FromLookup(lookupFrom(env))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.MailEnabled() || cfg.SMTP.Port != 587 || cfg.SMTP.TLS != "starttls" || cfg.SMTP.Password != " pass with spaces " {
		t.Fatalf("smtp = %+v", cfg.SMTP)
	}

	env["SMTP_PORT"] = "465"
	if cfg, _ := FromLookup(lookupFrom(env)); cfg.SMTP.TLS != "tls" {
		t.Errorf("port 465 TLS = %q", cfg.SMTP.TLS)
	}

	for key, value := range map[string]string{
		"SMTP_FROM":     "not an address",
		"SMTP_TLS":      "ssl3",
		"SMTP_PORT":     "99999",
		"SMTP_PASSWORD": "",
	} {
		bad := validEnv()
		for k, v := range env {
			bad[k] = v
		}
		bad[key] = value
		if _, err := FromLookup(lookupFrom(bad)); err == nil {
			t.Errorf("%s=%q accepted", key, value)
		}
	}
}
