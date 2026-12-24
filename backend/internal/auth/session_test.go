package auth

import (
	"strings"
	"testing"
	"time"
)

const nodeSessionToken = "eyJhbGciOiJkaXIiLCJlbmMiOiJBMjU2R0NNIn0..lHtnyONGJoyKAjtD.pp_N7Bhi8lctc0FsQiNzkdXp22xu2nKuUAHrbig9YDGgSI9dBWMK_xA7e1ZcgJAPawfpEh9qrWtBglSxYNdTpCDGKDRqRbXoLh4ejLPeXA.6T01BZt8IoOLToKhJUHcVA"

func TestDecodeSessionAcceptsNodeToken(t *testing.T) {
	t.Parallel()
	authenticator, err := New(testSecret, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	issuedAt := time.Unix(1790510400, 0).UTC()
	session, ok := authenticator.DecodeSession(nodeSessionToken, issuedAt.Add(time.Minute))
	if !ok {
		t.Fatal("Node-issued session was rejected")
	}
	if session.Persistent {
		t.Error("session persistence changed")
	}
	if !session.IssuedAt.Equal(issuedAt) {
		t.Errorf("issued at = %s, want %s", session.IssuedAt, issuedAt)
	}
	if !session.ExpiresAt.Equal(issuedAt.Add(24 * time.Hour)) {
		t.Errorf("expires at = %s", session.ExpiresAt)
	}
	if _, ok := authenticator.DecodeSession(nodeSessionToken, session.ExpiresAt); ok {
		t.Error("session accepted at its expiration instant")
	}
}

func TestDecodeSessionRejectsInvalidTokens(t *testing.T) {
	t.Parallel()
	authenticator, err := New(testSecret, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1790510400, 0).UTC().Add(time.Minute)
	parts := strings.Split(nodeSessionToken, ".")
	parts[3] = "A" + parts[3][1:]
	tampered := strings.Join(parts, ".")
	other, err := New(strings.Repeat("b", 32), testPassword)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		token string
		auth  *Authenticator
	}{
		{name: "tampered", token: tampered, auth: authenticator},
		{name: "wrong key", token: nodeSessionToken, auth: other},
		{name: "malformed", token: "not-a-token", auth: authenticator},
		{name: "empty", token: "", auth: authenticator},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if _, ok := test.auth.DecodeSession(test.token, now); ok {
				t.Error("invalid session accepted")
			}
		})
	}
}

func TestSessionRoundTrip(t *testing.T) {
	t.Parallel()
	authenticator, err := New(testSecret, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	token, err := authenticator.EncodeSession(true, now, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(strings.Split(token, ".")) != 5 {
		t.Fatal("session is not a compact JWE")
	}
	session, ok := authenticator.DecodeSession(token, now.Add(time.Hour))
	if !ok || !session.Persistent {
		t.Fatal("round-tripped session did not verify")
	}
}
