package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
)

var ErrUnreadable = errors.New("a saved secret cannot be read")

// DecryptAPIKey matches v1.<base64url IV>.<base64url ciphertext+tag>.
// The encrypted bytes are bound to the provider-key associated data and no
// secret or provider-specific value is included in errors.
func DecryptAPIKey(stored, master string) (string, error) {
	return decryptSecret(stored, master, "api-key-encryption", "dossier api key v1")
}

// DecryptScoringAPIKey follows the saved scoring-purpose key envelope only.
func DecryptScoringAPIKey(stored, master string) (string, error) {
	return decryptSecret(stored, master, "scoring-ai-key-encryption", "dossier scoring ai key v1")
}

func decryptSecret(stored, master, purpose, associatedData string) (string, error) {
	parts := strings.Split(stored, ".")
	if len(parts) != 3 || parts[0] != "v1" || parts[1] == "" || parts[2] == "" {
		return "", ErrUnreadable
	}
	iv, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(iv) != 12 {
		return "", ErrUnreadable
	}
	ciphertext, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(ciphertext) < 16 {
		return "", ErrUnreadable
	}
	key, err := auth.DeriveKey(master, purpose)
	if err != nil {
		return "", ErrUnreadable
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", ErrUnreadable
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", ErrUnreadable
	}
	plaintext, err := gcm.Open(nil, iv, ciphertext, []byte(associatedData))
	if err != nil {
		return "", ErrUnreadable
	}
	if len(plaintext) == 0 {
		return "", ErrUnreadable
	}
	return string(plaintext), nil
}
