package handlers

import (
	"net/mail"
	"net/url"
	"strings"
	"unicode/utf8"

	"swagger-hub/internal/httpx"
)

const (
	maxNameLen   = 100
	maxEmailLen  = 254
	maxURLLen    = 500
	maxEnvName   = 50
	maxShortText = 200
)

func checkName(f httpx.FieldErrors, field, v string) {
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		f.Add(field, "Name is required.")
	case utf8.RuneCountInString(v) > maxNameLen:
		f.Add(field, "Name must be at most 100 characters.")
	}
}

// checkEmail validates a required plain email address (no display name).
func checkEmail(f httpx.FieldErrors, field, v string) {
	v = strings.TrimSpace(v)
	if v == "" {
		f.Add(field, "Email is required.")
		return
	}
	addr, err := mail.ParseAddress(v)
	if err != nil || addr.Address != v || len(v) > maxEmailLen || !strings.Contains(v[strings.LastIndex(v, "@"):], ".") {
		f.Add(field, "Enter a valid email address.")
	}
}

func checkOptionalURL(f httpx.FieldErrors, field, v string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(v) > maxURLLen {
		f.Add(field, "Enter a valid http:// or https:// URL.")
	}
}
