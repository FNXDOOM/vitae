package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

const sessionCookieName = "dossier_session"

// SessionCookieName is the cookie shared with the Next.js backend.
func SessionCookieName() string {
	return sessionCookieName
}

// Session is a verified browser session.
type Session struct {
	Persistent bool
	IssuedAt   time.Time
	ExpiresAt  time.Time
}

type sessionHeader struct {
	Algorithm  string   `json:"alg"`
	Encryption string   `json:"enc"`
	Critical   []string `json:"crit"`
	Zip        string   `json:"zip"`
}

type sessionClaims struct {
	Persistent *bool   `json:"persistent"`
	Password   *string `json:"pwd"`
	IssuedAt   *int64  `json:"iat"`
	ExpiresAt  *int64  `json:"exp"`
}

// EncodeSession creates a compact JWE using dir and A256GCM. It is used by
// compatibility tests and by a future Go sign-in endpoint.
func (a *Authenticator) EncodeSession(persistent bool, now time.Time, lifetime time.Duration) (string, error) {
	headerJSON, err := json.Marshal(sessionHeader{Algorithm: "dir", Encryption: "A256GCM"})
	if err != nil {
		return "", err
	}
	header := base64.RawURLEncoding.EncodeToString(headerJSON)
	issuedAt := now.Unix()
	claimsJSON, err := json.Marshal(sessionClaims{
		Persistent: &persistent,
		Password:   &a.fingerprint,
		IssuedAt:   &issuedAt,
		ExpiresAt:  valueOf(issuedAt + int64(lifetime/time.Second)),
	})
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(a.sessionKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, iv, claimsJSON, []byte(header))
	tagStart := len(sealed) - gcm.Overhead()
	parts := []string{
		header,
		"",
		base64.RawURLEncoding.EncodeToString(iv),
		base64.RawURLEncoding.EncodeToString(sealed[:tagStart]),
		base64.RawURLEncoding.EncodeToString(sealed[tagStart:]),
	}
	return strings.Join(parts, "."), nil
}

// DecodeSession verifies a browser cookie issued by either backend. Invalid,
// expired, tampered and wrong-password tokens all return false.
func (a *Authenticator) DecodeSession(token string, now time.Time) (Session, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 5 || parts[1] != "" {
		return Session{}, false
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Session{}, false
	}
	var header sessionHeader
	if json.Unmarshal(headerJSON, &header) != nil {
		return Session{}, false
	}
	unsupportedHeader := header.Algorithm != "dir" || header.Encryption != "A256GCM" || len(header.Critical) > 0 || header.Zip != ""
	if unsupportedHeader {
		return Session{}, false
	}
	iv, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Session{}, false
	}
	ciphertext, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return Session{}, false
	}
	tag, err := base64.RawURLEncoding.DecodeString(parts[4])
	if err != nil {
		return Session{}, false
	}
	block, err := aes.NewCipher(a.sessionKey)
	if err != nil {
		return Session{}, false
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(iv) != gcm.NonceSize() || len(tag) != gcm.Overhead() {
		return Session{}, false
	}
	plaintext, err := gcm.Open(nil, iv, append(ciphertext, tag...), []byte(parts[0]))
	if err != nil {
		return Session{}, false
	}
	var claims sessionClaims
	if json.Unmarshal(plaintext, &claims) != nil {
		return Session{}, false
	}
	missingClaims := claims.Persistent == nil || claims.Password == nil || claims.IssuedAt == nil || claims.ExpiresAt == nil
	if missingClaims || *claims.ExpiresAt <= *claims.IssuedAt || now.Unix() >= *claims.ExpiresAt {
		return Session{}, false
	}
	passwordMatches := subtle.ConstantTimeCompare([]byte(*claims.Password), []byte(a.fingerprint)) == 1
	if !passwordMatches {
		return Session{}, false
	}
	return Session{
		Persistent: *claims.Persistent,
		IssuedAt:   time.Unix(*claims.IssuedAt, 0).UTC(),
		ExpiresAt:  time.Unix(*claims.ExpiresAt, 0).UTC(),
	}, true
}

func valueOf(value int64) *int64 {
	return &value
}
