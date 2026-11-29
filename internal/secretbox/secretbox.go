// Package secretbox encrypts small secrets (such as the ngrok authtoken) before they are stored in
// the database, with AES-256-GCM and a key derived from the server's JWT_SECRET. Someone who can
// read the database but not the server's configuration cannot read the secrets.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
)

// ErrDecrypt means the value was not sealed with this key, for example after JWT_SECRET changed.
var ErrDecrypt = errors.New("secretbox: cannot decrypt value")

// Box seals and opens values with one key.
type Box struct {
	aead cipher.AEAD
}

// New derives a key for purpose from secret. Different purposes get unrelated keys.
func New(secret, purpose string) *Box {
	key := sha256.Sum256([]byte("swagger-hub secretbox v1\x00" + purpose + "\x00" + secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		panic(err) // a 32-byte key is always valid
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return &Box{aead: aead}
}

// Seal encrypts plaintext and returns base64 text (a random nonce followed by the ciphertext).
func (b *Box) Seal(plaintext string) string {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(b.aead.Seal(nonce, nonce, []byte(plaintext), nil))
}

// Open reverses Seal.
func (b *Box) Open(sealed string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	n := b.aead.NonceSize()
	if err != nil || len(raw) < n {
		return "", ErrDecrypt
	}
	out, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return "", ErrDecrypt
	}
	return string(out), nil
}
