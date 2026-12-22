package secret

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

func newKey(t *testing.T) string {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(k)
}

func TestBoxRoundTrip(t *testing.T) {
	box, err := NewBox(newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	if !box.Encrypted() {
		t.Fatal("box must be encrypted")
	}
	ct, err := box.Encrypt("s3cr3t-值")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ct, "v1:") || strings.Contains(ct, "s3cr3t") {
		t.Errorf("ciphertext looks wrong: %q", ct)
	}
	pt, err := box.Decrypt(ct)
	if err != nil || pt != "s3cr3t-值" {
		t.Errorf("Decrypt = %q, %v", pt, err)
	}
	// Two encryptions of the same value differ (random nonce).
	ct2, _ := box.Encrypt("s3cr3t-值")
	if ct == ct2 {
		t.Errorf("nonce reuse: identical ciphertexts")
	}
}

func TestBoxWrongKeyAndInvalidKeys(t *testing.T) {
	ct, _ := mustBox(t, newKey(t)).Encrypt("value")
	other, _ := NewBox(newKey(t))
	if _, err := other.Decrypt(ct); err == nil {
		t.Errorf("decryption with the wrong key must fail")
	}
	plain, _ := NewBox("")
	if _, err := plain.Decrypt(ct); err == nil {
		t.Errorf("encrypted value without a master key must fail")
	}
	for _, bad := range []string{"not base64!", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := NewBox(bad); err == nil {
			t.Errorf("NewBox(%q) must fail", bad)
		}
	}
}

func TestPlaintextBox(t *testing.T) {
	box, err := NewBox("")
	if err != nil {
		t.Fatal(err)
	}
	if box.Encrypted() {
		t.Fatal("empty key must yield a plaintext box")
	}
	ct, _ := box.Encrypt("value")
	if ct != "raw:value" {
		t.Errorf("plaintext form = %q", ct)
	}
	pt, err := box.Decrypt(ct)
	if err != nil || pt != "value" {
		t.Errorf("Decrypt = %q, %v", pt, err)
	}
	// Legacy rows without a prefix pass through.
	if pt, err := box.Decrypt("legacy"); err != nil || pt != "legacy" {
		t.Errorf("legacy value = %q, %v", pt, err)
	}
}

func mustBox(t *testing.T, key string) *Box {
	t.Helper()
	b, err := NewBox(key)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
