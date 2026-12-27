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
	WebID      string
	Persistent bool
	IssuedAt   time.Time
	ExpiresAt  time.Time
}

type sessionHeader struct {
	Algorithm  string   `json:"alg"`
	Encryption string   `json:"enc"`
	Critical   []string `json:"crit,omitempty"`
	Zip        string   `json:"zip,omitempty"`
}

type sessionClaims struct {
	WebID      string  `json:"sid,omitempty"`
	Persistent *bool   `json:"persistent,omitempty"`
	Browser    string  `json:"browser,omitempty"`
	Password   *string `json:"pwd"`
	IssuedAt   *int64  `json:"iat"`
	ExpiresAt  *int64  `json:"exp"`
}

// EncodeSession creates a compact JWE using dir and A256GCM.
func (a *Authenticator) EncodeSession(persistent bool, now time.Time, lifetime time.Duration) (string, error) {
	return a.encodeClaims(a.sessionKey, sessionClaims{Persistent: &persistent}, now, lifetime)
}

const KnownBrowserLifetime = 365 * 24 * time.Hour

func (a *Authenticator) EncodeWebSession(id string, persistent bool, now time.Time, lifetime time.Duration) (string, error) {
	return a.encodeClaims(a.sessionKey, sessionClaims{WebID: id, Persistent: &persistent}, now, lifetime)
}

func (a *Authenticator) EncodeBrowser(id string, now time.Time) (string, error) {
	return a.encodeClaims(a.browserKey, sessionClaims{Browser: id}, now, KnownBrowserLifetime)
}

func (a *Authenticator) encodeClaims(key []byte, claims sessionClaims, now time.Time, lifetime time.Duration) (string, error) {
	headerJSON, err := json.Marshal(sessionHeader{Algorithm: "dir", Encryption: "A256GCM"})
	if err != nil {
		return "", err
	}
	header := base64.RawURLEncoding.EncodeToString(headerJSON)
	issuedAt := now.Unix()
	claims.Password = &a.fingerprint
	claims.IssuedAt = &issuedAt
	claims.ExpiresAt = valueOf(issuedAt + int64(lifetime/time.Second))
	claimsJSON, err := json.Marshal(claims)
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
	var claims sessionClaims
	if !a.decodeClaims(a.sessionKey, token, now, &claims) || claims.Persistent == nil {
		return Session{}, false
	}
	return Session{
		WebID:      claims.WebID,
		Persistent: *claims.Persistent,
		IssuedAt:   time.Unix(*claims.IssuedAt, 0).UTC(),
		ExpiresAt:  time.Unix(*claims.ExpiresAt, 0).UTC(),
	}, true
}

// KnownBrowser is a throttle identity only. It cannot authorize a request.
func (a *Authenticator) KnownBrowser(token string, now time.Time) string {
	var claims sessionClaims
	if !a.decodeClaims(a.browserKey, token, now, &claims) || len(claims.Browser) > 64 {
		return ""
	}
	return claims.Browser
}

func (a *Authenticator) decodeClaims(key []byte, token string, now time.Time, claims *sessionClaims) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 5 || parts[1] != "" {
		return false
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	var header sessionHeader
	if json.Unmarshal(headerJSON, &header) != nil {
		return false
	}
	unsupportedHeader := header.Algorithm != "dir" || header.Encryption != "A256GCM" || len(header.Critical) > 0 || header.Zip != ""
	if unsupportedHeader {
		return false
	}
	iv, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	ciphertext, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	tag, err := base64.RawURLEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return false
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(iv) != gcm.NonceSize() || len(tag) != gcm.Overhead() {
		return false
	}
	plaintext, err := gcm.Open(nil, iv, append(ciphertext, tag...), []byte(parts[0]))
	if err != nil {
		return false
	}
	if json.Unmarshal(plaintext, claims) != nil {
		return false
	}
	missingClaims := claims.Password == nil || claims.IssuedAt == nil || claims.ExpiresAt == nil
	if missingClaims || *claims.ExpiresAt <= *claims.IssuedAt || now.Unix() >= *claims.ExpiresAt {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(*claims.Password), []byte(a.fingerprint)) == 1
}

func valueOf(value int64) *int64 {
	return &value
}
