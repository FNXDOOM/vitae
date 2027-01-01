package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
)

const notificationPurpose = "notification-secret-encryption"
const notificationData = "dossier notification secret v1"

// NewWebhookEnvelope returns only the encrypted Prisma-compatible value.
func NewWebhookEnvelope(master string) (string, error) {
	if master == "" {
		return "", ErrUnreadable
	}
	key, err := auth.DeriveKey(master, notificationPurpose)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	random := make([]byte, 32)
	iv := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(random); err != nil {
		return "", err
	}
	if _, err = rand.Read(iv); err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	sealed := gcm.Seal(nil, iv, []byte("whsec_"+encode(random)), []byte(notificationData))
	return "v1." + encode(iv) + "." + encode(sealed), nil
}

// SMTP and ntfy credentials use the same legacy envelope. Require both a
// webhook channel in the caller and the exact generated signing-key format.
func ReadWebhookKey(stored, master string) (string, error) {
	if master == "" || len(stored) > 256 {
		return "", ErrUnreadable
	}
	value, err := decryptSecret(stored, master, notificationPurpose, notificationData)
	if err != nil || len(value) != 49 || !strings.HasPrefix(value, "whsec_") {
		return "", ErrUnreadable
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value[6:])
	if err != nil || len(raw) != 32 {
		return "", ErrUnreadable
	}
	return value, nil
}
