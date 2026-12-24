//go:build integration

package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestPairingLifecycle(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	ctx := t.Context()
	now := environment.Now
	pairing := domain.Pairing{
		ID:         "pair-1",
		CodeHash:   auth.HashToken("123456"),
		SecretHash: auth.HashToken("pairing-secret"),
		DeviceName: "Moto G62",
		Status:     domain.PairingPending,
		ExpiresAt:  now.Add(5 * time.Minute),
		CreatedAt:  now,
	}
	if err := environment.Store.CreatePairing(ctx, pairing); err != nil {
		t.Fatal(err)
	}
	if _, err := environment.Store.ApprovePairing(ctx, pairing.ID, auth.HashToken("000000"), now); !errors.Is(err, store.ErrInvalidPairing) {
		t.Fatalf("wrong approval code error = %v", err)
	}
	approved, err := environment.Store.ApprovePairing(ctx, pairing.ID, pairing.CodeHash, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if approved.Status != domain.PairingApproved {
		t.Fatalf("pairing status = %s", approved.Status)
	}
	rawToken := "dossier_pat_" + strings.Repeat("x", 43)
	token := domain.PersonalToken{
		ID:                  "token-1",
		Hash:                auth.HashToken(rawToken),
		PasswordFingerprint: "fingerprint",
		ExpiresAt:           now.Add(30 * 24 * time.Hour),
		CreatedAt:           now,
	}
	consumed, err := environment.Store.ConsumePairing(ctx, pairing.ID, pairing.SecretHash, token, now.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if consumed.Status != domain.PairingConsumed {
		t.Fatalf("consumed status = %s", consumed.Status)
	}
	identity, err := environment.Store.VerifyPersonalToken(ctx, auth.HashToken(rawToken), "fingerprint", now.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if identity.ID != token.ID || identity.ReadOnly {
		t.Errorf("identity = %+v", identity)
	}
	if _, err := environment.Store.ConsumePairing(ctx, pairing.ID, pairing.SecretHash, token, now.Add(4*time.Second)); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second exchange error = %v", err)
	}
	if err := environment.Store.RevokePersonalToken(ctx, identity.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := environment.Store.VerifyPersonalToken(ctx, auth.HashToken(rawToken), "fingerprint", now.Add(5*time.Second)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("revoked token error = %v", err)
	}
}
