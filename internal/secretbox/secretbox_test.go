package secretbox

import (
	"errors"
	"strings"
	"testing"
)

func TestSealOpen(t *testing.T) {
	b := New("server-secret-0123456789abcdef0123", "ngrok")
	sealed := b.Seal("2abc_token")
	if strings.Contains(sealed, "2abc_token") || sealed == b.Seal("2abc_token") {
		t.Fatalf("sealed value leaks or repeats: %q", sealed)
	}
	if got, err := b.Open(sealed); err != nil || got != "2abc_token" {
		t.Fatalf("open = %q %v", got, err)
	}
	for _, other := range []*Box{New("another-secret-0123456789abcdef012", "ngrok"), New("server-secret-0123456789abcdef0123", "other")} {
		if _, err := other.Open(sealed); !errors.Is(err, ErrDecrypt) {
			t.Errorf("wrong key opened the value: %v", err)
		}
	}
	if _, err := b.Open("not base64!"); !errors.Is(err, ErrDecrypt) {
		t.Errorf("garbage = %v", err)
	}
}
