package auth

import (
	"encoding/hex"
	"strings"
	"testing"
)

const (
	testSecret   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testPassword = "argon2id:m=19456,t=2,p=1:AAAAAAAAAAAAAAAAAAAAAA:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
)

func TestPasswordSetup(t *testing.T) {
	const value = " test password – 書 "
	first, err := HashPassword([]byte(value))
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashPassword([]byte(value))
	if err != nil || first == second {
		t.Fatal("expected independent salts")
	}
	a, err := New(testSecret, first)
	if err != nil {
		t.Fatal(err)
	}
	verify, err := a.PasswordVerifier()
	if err != nil || !verify(value) || verify(strings.TrimSpace(value)) || verify("") {
		t.Fatal("password verification mismatch")
	}
	if _, err := HashPassword(nil); err == nil {
		t.Fatal("empty password accepted")
	}
}

func TestDeriveKeyMatchesNode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		purpose string
		wantHex string
	}{
		{
			name:    "session",
			purpose: "session",
			wantHex: "c505ae7ec4d2a2a7410d583326d0a60aab3200f187f244a67f8d81ff8ba0f6e9",
		},
		{
			name:    "password fingerprint",
			purpose: "password-fingerprint",
			wantHex: "c8abcd0e1e4b348d7cc2b3c38ffe0782e3356b851d397b2387391f6d8e0bad90",
		},
		{
			name:    "mobile internal",
			purpose: "mobile-internal",
			wantHex: mobileInternalTestKey,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			key, err := deriveKey(testSecret, test.purpose)
			if err != nil {
				t.Fatal(err)
			}
			got := hex.EncodeToString(key)
			if got != test.wantHex {
				t.Errorf("deriveKey() = %s, want %s", got, test.wantHex)
			}
		})
	}
}

func TestPasswordFingerprintMatchesNode(t *testing.T) {
	t.Parallel()
	authenticator, err := New(testSecret, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if got := authenticator.Fingerprint(); got != "g8rT3CZMqiG_6S1r" {
		t.Errorf("Fingerprint() = %q", got)
	}
}

func TestHashToken(t *testing.T) {
	t.Parallel()
	const want = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got := HashToken("abc"); got != want {
		t.Errorf("HashToken(abc) = %s, want %s", got, want)
	}
}

func TestNewValidatesEnvironment(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		secret   string
		password string
		wantErr  bool
	}{
		{name: "valid", secret: testSecret, password: testPassword},
		{name: "short secret", secret: "short", password: testPassword, wantErr: true},
		{name: "plaintext password", secret: testSecret, password: "correct horse", wantErr: true},
		{name: "excess memory", secret: testSecret, password: "argon2id:m=999999,t=2,p=1:AAAAAAAAAAAAAAAAAAAAAA:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, err := New(test.secret, test.password)
			if (err != nil) != test.wantErr {
				t.Errorf("New() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestValidTokenPrefix(t *testing.T) {
	t.Parallel()
	if !ValidTokenPrefix("dossier_pat_" + strings.Repeat("a", 43)) {
		t.Error("valid personal token rejected")
	}
	for _, raw := range []string{
		"dossier_pat_abc",
		"dossier_pat_" + strings.Repeat("a", 44),
		strings.Repeat("a", 54),
	} {
		if ValidTokenPrefix(raw) {
			t.Errorf("invalid personal token %q accepted", raw)
		}
	}
}
