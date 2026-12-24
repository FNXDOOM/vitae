// Package auth implements Vitae's existing session and personal-token formats.
package auth

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const maxArgonMemory = 262_144

var passwordHashPattern = regexp.MustCompile(`^argon2id:m=(\d{1,7}),t=(\d{1,3}),p=(\d{1,3}):([\w-]{22,}):([\w-]{43,})$`)

// Authenticator verifies the credentials already issued by the web backend.
type Authenticator struct {
	sessionKey        []byte
	fingerprintKey    []byte
	mobileInternalKey []byte
	fingerprint       string
}

// New validates the shared environment and derives purpose-separated keys.
func New(secret, passwordHash string) (*Authenticator, error) {
	if len(secret) < 32 {
		return nil, fmt.Errorf("DOSSIER_SECRET must contain at least 32 characters")
	}
	if err := validatePasswordHash(passwordHash); err != nil {
		return nil, err
	}
	sessionKey, err := deriveKey(secret, "session")
	if err != nil {
		return nil, fmt.Errorf("derive session key: %w", err)
	}
	fingerprintKey, err := deriveKey(secret, "password-fingerprint")
	if err != nil {
		return nil, fmt.Errorf("derive fingerprint key: %w", err)
	}
	mobileInternalKey, err := deriveKey(secret, "mobile-internal")
	if err != nil {
		return nil, fmt.Errorf("derive mobile internal key: %w", err)
	}
	authenticator := &Authenticator{
		sessionKey:        sessionKey,
		fingerprintKey:    fingerprintKey,
		mobileInternalKey: mobileInternalKey,
	}
	fingerprint, err := authenticator.PasswordFingerprint(passwordHash)
	if err != nil {
		return nil, err
	}
	authenticator.fingerprint = fingerprint
	return authenticator, nil
}

func validatePasswordHash(value string) error {
	matches := passwordHashPattern.FindStringSubmatch(value)
	if matches == nil {
		return fmt.Errorf("DOSSIER_PASSWORD must be an argon2id hash")
	}
	memory, memoryErr := strconv.Atoi(matches[1])
	passes, passesErr := strconv.Atoi(matches[2])
	parallelism, parallelismErr := strconv.Atoi(matches[3])
	if memoryErr != nil || passesErr != nil || parallelismErr != nil {
		return fmt.Errorf("DOSSIER_PASSWORD has invalid argon2id parameters")
	}
	invalidMemory := memory > maxArgonMemory || memory < 8*parallelism
	if passes < 1 || parallelism < 1 || invalidMemory {
		return fmt.Errorf("DOSSIER_PASSWORD has invalid argon2id parameters")
	}
	return nil
}

// PasswordFingerprint identifies the password hash without revealing it.
func (a *Authenticator) PasswordFingerprint(passwordHash string) (string, error) {
	mac := hmac.New(sha256.New, a.fingerprintKey)
	if _, err := mac.Write([]byte(passwordHash)); err != nil {
		return "", fmt.Errorf("fingerprint password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))[:16], nil
}

// Fingerprint returns the fingerprint expected in sessions and personal tokens.
func (a *Authenticator) Fingerprint() string {
	return a.fingerprint
}

// FingerprintMatches compares fingerprints without a short-circuiting comparison.
func (a *Authenticator) FingerprintMatches(candidate string) bool {
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(a.fingerprint)) == 1
}

// HashToken returns the hexadecimal SHA-256 stored for a raw bearer token.
func HashToken(raw string) string {
	digest := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(digest[:])
}

func deriveKey(secret, purpose string) ([]byte, error) {
	key, err := hkdf.Key(
		sha256.New,
		[]byte(secret),
		nil,
		"dossier "+purpose+" v1",
		sha256.Size,
	)
	if err != nil {
		return nil, fmt.Errorf("derive %s key: %w", purpose, err)
	}
	return key, nil
}

// ValidTokenPrefix reports whether a raw token has Vitae's exact personal-token shape.
func ValidTokenPrefix(raw string) bool {
	return len(raw) == len("dossier_pat_")+43 && strings.HasPrefix(raw, "dossier_pat_")
}
