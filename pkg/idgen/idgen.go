// Package idgen generates identifiers used across the platform.
package idgen

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
)

const alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

func randBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("idgen: crypto/rand unavailable: " + err.Error())
	}
	return b
}

// Hex returns 2*n lowercase hex characters of cryptographic randomness.
func Hex(n int) string { return hex.EncodeToString(randBytes(n)) }

// RequestID returns a random UUID v4 string.
func RequestID() string {
	b := randBytes(16)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Token returns a URL-safe random token of n bytes of entropy.
func Token(n int) string {
	return base64.RawURLEncoding.EncodeToString(randBytes(n))
}

// Alnum returns a random alphanumeric string of length n.
func Alnum(n int) string {
	out := make([]byte, n)
	max := big.NewInt(int64(len(alnum)))
	for i := range out {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic("idgen: crypto/rand unavailable: " + err.Error())
		}
		out[i] = alnum[v.Int64()]
	}
	return string(out)
}
