package store

import (
	"context"
	"crypto/subtle"
	"fmt"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// VerifyPersonalToken checks the same hash, fingerprint and expiry as the web app.
func (s *Store) VerifyPersonalToken(
	ctx context.Context,
	tokenHash string,
	fingerprint string,
	now time.Time,
) (domain.Identity, error) {
	query := s.rebind(`SELECT "id", "name", "readOnly", "passwordFingerprint", "expiresAt", "lastUsedAt"
		FROM "PersonalToken" WHERE "hash" = ?`)
	var identity domain.Identity
	var storedFingerprint string
	var expiresAt nullTimestamp
	var lastUsedAt nullTimestamp
	err := s.db.QueryRowContext(ctx, query, tokenHash).Scan(
		&identity.ID,
		&identity.Name,
		&identity.ReadOnly,
		&storedFingerprint,
		&expiresAt,
		&lastUsedAt,
	)
	if err != nil {
		return domain.Identity{}, notFoundOrWrap("personal token", err)
	}
	identity.ExpiresAt = expiresAt.Pointer()
	fingerprintMatches := subtle.ConstantTimeCompare([]byte(storedFingerprint), []byte(fingerprint)) == 1
	if !fingerprintMatches || (expiresAt.Valid && !now.Before(expiresAt.Time)) {
		return domain.Identity{}, ErrUnauthorized
	}
	if !lastUsedAt.Valid || now.Sub(lastUsedAt.Time) >= time.Minute {
		if _, err := s.db.ExecContext(
			ctx,
			s.rebind(`UPDATE "PersonalToken" SET "lastUsedAt" = ? WHERE "id" = ?`),
			timestampArg(s.dialect, now),
			identity.ID,
		); err != nil {
			return domain.Identity{}, fmt.Errorf("update token usage: %w", err)
		}
	}
	return identity, nil
}

// RevokePersonalToken deletes a device credential. Revocation is idempotent.
func (s *Store) RevokePersonalToken(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, s.rebind(`DELETE FROM "PersonalToken" WHERE "id" = ?`), id); err != nil {
		return fmt.Errorf("revoke personal token: %w", err)
	}
	return nil
}
