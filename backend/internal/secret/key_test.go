package secret

import (
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
)

func TestDecryptAPIKeyMatchesLegacyAESGCM(t *testing.T) {
	// Independently generated with crypto.hkdfSync/createCipheriv in Node,
	// using fixture-only master and key strings and a fixed test IV.
	master := "abcdefghijkl0123456789abcdefghijkl"
	const vector = "v1.BwcHBwcHBwcHBwcH.FajmZX9vX9bb7-lPYOy1zxIvahT--fw1OcY4hQdBCw"
	got, err := DecryptAPIKey(vector, master)
	if err != nil || got != "fixture-api-key" {
		t.Fatalf("DecryptAPIKey = %q, %v", got, err)
	}
	for _, bad := range []struct{ name, value, key string }{
		{"different master", vector, master + "x"},
		{"truncated", vector[:len(vector)-1], master},
		{"encoded auth", "v1.invalid.invalid", master},
		{"unexpected version", "v2" + vector[2:], master},
	} {
		if _, err := DecryptAPIKey(bad.value, bad.key); err == nil {
			t.Fatalf("%s: expected redacted decryption failure", bad.name)
		}
	}
	if key, err := auth.DeriveKey(master, "api-key-encryption"); err != nil {
		t.Fatal(err)
	} else if len(key) != 32 {
		t.Fatalf("derived key has %d bytes", len(key))
	}
}
