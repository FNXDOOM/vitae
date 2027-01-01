package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

const notificationPurpose = "notification-secret-encryption"
const notificationData = "dossier notification secret v1"

// NewWebhookEnvelope returns only the encrypted Prisma-compatible value.
func NewWebhookEnvelope(master string) (string, error) {
	value, err := randomid.Token("whsec_")
	if err != nil {
		return "", err
	}
	return EncryptNotification(value, master)
}

// ReadNotificationCredential accepts only the legacy notification envelope.
func ReadNotificationCredential(stored, master string) (string, error) {
	if master == "" || len(stored) > 8192 {
		return "", ErrUnreadable
	}
	return decryptSecret(stored, master, notificationPurpose, notificationData)
}

// EncryptNotification writes the envelope consumed by legacy notification delivery.
func EncryptNotification(value, master string) (string, error) {
	if master == "" || value == "" {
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
	iv := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(iv); err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	sealed := gcm.Seal(nil, iv, []byte(value), []byte(notificationData))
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
