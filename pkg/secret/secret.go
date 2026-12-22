// Package secret encrypts secrets at rest (access key secrets, play keys,
// callback keys) with AES-256-GCM. When no master key is configured the box
// stores values in a self-describing plaintext form so that development
// setups work without key management; production deployments must configure
// a master key.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	prefixEncrypted = "v1:"
	prefixPlain     = "raw:"
)

// Box encrypts and decrypts secrets.
type Box struct {
	aead cipher.AEAD
}

// NewBox creates a box from a base64 (std or raw) encoded 32 byte key.
// An empty key yields a plaintext box.
func NewBox(base64Key string) (*Box, error) {
	if strings.TrimSpace(base64Key) == "" {
		return &Box{}, nil
	}
	key, err := base64.StdEncoding.DecodeString(base64Key)
	if err != nil {
		if key, err = base64.RawStdEncoding.DecodeString(base64Key); err != nil {
			return nil, fmt.Errorf("secret: master key must be base64: %w", err)
		}
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("secret: master key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Encrypted reports whether the box actually encrypts.
func (b *Box) Encrypted() bool { return b.aead != nil }

// Encrypt returns the stored form of a secret.
func (b *Box) Encrypt(plain string) (string, error) {
	if b.aead == nil {
		return prefixPlain + plain, nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ct := b.aead.Seal(nonce, nonce, []byte(plain), nil)
	return prefixEncrypted + base64.RawStdEncoding.EncodeToString(ct), nil
}

// Decrypt reverses Encrypt. Values without a known prefix are returned as is
// (legacy plaintext rows).
func (b *Box) Decrypt(stored string) (string, error) {
	switch {
	case strings.HasPrefix(stored, prefixPlain):
		return stored[len(prefixPlain):], nil
	case strings.HasPrefix(stored, prefixEncrypted):
		if b.aead == nil {
			return "", errors.New("secret: value is encrypted but no master key is configured")
		}
		raw, err := base64.RawStdEncoding.DecodeString(stored[len(prefixEncrypted):])
		if err != nil {
			return "", fmt.Errorf("secret: invalid ciphertext: %w", err)
		}
		ns := b.aead.NonceSize()
		if len(raw) < ns {
			return "", errors.New("secret: ciphertext too short")
		}
		pt, err := b.aead.Open(nil, raw[:ns], raw[ns:], nil)
		if err != nil {
			return "", fmt.Errorf("secret: decryption failed: %w", err)
		}
		return string(pt), nil
	default:
		return stored, nil
	}
}
