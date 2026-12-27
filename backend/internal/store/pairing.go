package store

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

var ErrTokenLimit = errors.New("personal token limit reached")

// CreatePairing removes expired pairings and stores only credential hashes.
func (s *Store) CreatePairing(ctx context.Context, pairing domain.Pairing) error {
	return s.inTransaction(ctx, func(transaction *sql.Tx) error {
		if _, err := transaction.ExecContext(
			ctx,
			s.rebind(`DELETE FROM "MobilePairing" WHERE "expiresAt" <= ?`),
			timestampArg(s.dialect, pairing.CreatedAt),
		); err != nil {
			return fmt.Errorf("prune pairings: %w", err)
		}
		query := s.rebind(`INSERT INTO "MobilePairing" (
			"id", "codeHash", "secretHash", "deviceName", "status", "expiresAt", "createdAt"
		) VALUES (?, ?, ?, ?, 'PENDING', ?, ?)`)
		_, err := transaction.ExecContext(
			ctx,
			query,
			pairing.ID,
			pairing.CodeHash,
			pairing.SecretHash,
			pairing.DeviceName,
			timestampArg(s.dialect, pairing.ExpiresAt),
			timestampArg(s.dialect, pairing.CreatedAt),
		)
		if err != nil {
			return fmt.Errorf("create pairing: %w", err)
		}
		return nil
	})
}

// PairingByID loads a pairing without exposing its hashes to HTTP handlers.
func (s *Store) PairingByID(ctx context.Context, id string) (domain.Pairing, error) {
	return s.queryPairing(ctx, s.db, id, false)
}

type rowScanner interface {
	Scan(dest ...any) error
}

type rowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) queryPairing(ctx context.Context, queryer rowQueryer, id string, forUpdate bool) (domain.Pairing, error) {
	query := `SELECT "id", "codeHash", "secretHash", "deviceName", "status",
		"expiresAt", "createdAt", "approvedAt", "consumedAt"
		FROM "MobilePairing" WHERE "id" = ?`
	if forUpdate && s.dialect == DialectPostgres {
		query += " FOR UPDATE"
	}
	row := queryer.QueryRowContext(ctx, s.rebind(query), id)
	pairing, err := scanPairing(row)
	if err != nil {
		return domain.Pairing{}, notFoundOrWrap("pairing", err)
	}
	return pairing, nil
}

func scanPairing(row rowScanner) (domain.Pairing, error) {
	var pairing domain.Pairing
	var status string
	var approvedAt nullTimestamp
	var consumedAt nullTimestamp
	var expiresAt timestamp
	var createdAt timestamp
	err := row.Scan(
		&pairing.ID,
		&pairing.CodeHash,
		&pairing.SecretHash,
		&pairing.DeviceName,
		&status,
		&expiresAt,
		&createdAt,
		&approvedAt,
		&consumedAt,
	)
	if err != nil {
		return domain.Pairing{}, err
	}
	pairing.Status, err = domain.ParsePairingStatus(status)
	if err != nil {
		return domain.Pairing{}, err
	}
	pairing.ExpiresAt = expiresAt.Time
	pairing.CreatedAt = createdAt.Time
	pairing.ApprovedAt = approvedAt.Pointer()
	pairing.ConsumedAt = consumedAt.Pointer()
	return pairing, nil
}

// ApprovePairing approves a pending pairing once; repeating the same approval is safe.
func (s *Store) ApprovePairing(ctx context.Context, id, codeHash string, now time.Time) (domain.Pairing, error) {
	pairing, err := s.PairingByID(ctx, id)
	if err != nil {
		return domain.Pairing{}, err
	}
	if subtle.ConstantTimeCompare([]byte(pairing.CodeHash), []byte(codeHash)) != 1 {
		return domain.Pairing{}, ErrInvalidPairing
	}
	if !now.Before(pairing.ExpiresAt) {
		return domain.Pairing{}, ErrPairingExpired
	}
	if pairing.Status == domain.PairingApproved {
		return pairing, nil
	}
	if pairing.Status != domain.PairingPending {
		return domain.Pairing{}, ErrConflict
	}
	result, err := s.db.ExecContext(
		ctx,
		s.rebind(`UPDATE "MobilePairing"
			SET "status" = 'APPROVED', "approvedAt" = ?
			WHERE "id" = ? AND "status" = 'PENDING' AND "expiresAt" > ?`),
		timestampArg(s.dialect, now),
		id,
		timestampArg(s.dialect, now),
	)
	if err != nil {
		return domain.Pairing{}, fmt.Errorf("approve pairing: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return domain.Pairing{}, fmt.Errorf("approve pairing rows: %w", err)
	}
	if updated != 1 {
		return domain.Pairing{}, ErrConflict
	}
	pairing.Status = domain.PairingApproved
	pairing.ApprovedAt = &now
	return pairing, nil
}

// ConsumePairing exchanges an approved pairing for an existing-style personal token.
func (s *Store) ConsumePairing(
	ctx context.Context,
	id string,
	secretHash string,
	token domain.PersonalToken,
	now time.Time,
) (domain.Pairing, error) {
	var consumed domain.Pairing
	err := s.inTransaction(ctx, func(transaction *sql.Tx) error {
		if s.dialect == DialectPostgres {
			if _, err := transaction.ExecContext(ctx, s.rebind("SELECT pg_advisory_xact_lock(hashtext(?))"), id); err != nil {
				return fmt.Errorf("lock pairing: %w", err)
			}
		}
		pairing, err := s.queryPairing(ctx, transaction, id, true)
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare([]byte(pairing.SecretHash), []byte(secretHash)) != 1 {
			return ErrInvalidPairing
		}
		if !now.Before(pairing.ExpiresAt) {
			return ErrPairingExpired
		}
		if pairing.Status == domain.PairingPending {
			return ErrPairingPending
		}
		if pairing.Status != domain.PairingApproved {
			return ErrConflict
		}
		var tokenCount int
		if err := transaction.QueryRowContext(ctx, `SELECT COUNT(*) FROM "PersonalToken"`).Scan(&tokenCount); err != nil {
			return fmt.Errorf("count personal tokens: %w", err)
		}
		if tokenCount >= 20 {
			return ErrTokenLimit
		}
		if token.Name == "" {
			token.Name = mobileTokenName(pairing.DeviceName, pairing.ID)
		}
		insert := s.rebind(`INSERT INTO "PersonalToken" (
			"id", "name", "hash", "readOnly", "passwordFingerprint", "expiresAt", "lastUsedAt", "createdAt"
		) VALUES (?, ?, ?, ?, ?, ?, NULL, ?)`)
		if _, err := transaction.ExecContext(
			ctx,
			insert,
			token.ID,
			token.Name,
			token.Hash,
			token.ReadOnly,
			token.PasswordFingerprint,
			timestampArg(s.dialect, token.ExpiresAt),
			timestampArg(s.dialect, token.CreatedAt),
		); err != nil {
			return fmt.Errorf("create device token: %w", err)
		}
		result, err := transaction.ExecContext(
			ctx,
			s.rebind(`UPDATE "MobilePairing"
				SET "status" = 'CONSUMED', "consumedAt" = ?
				WHERE "id" = ? AND "status" = 'APPROVED'`),
			timestampArg(s.dialect, now),
			id,
		)
		if err != nil {
			return fmt.Errorf("consume pairing: %w", err)
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("consume pairing rows: %w", err)
		}
		if updated != 1 {
			return ErrConflict
		}
		pairing.Status = domain.PairingConsumed
		pairing.ConsumedAt = &now
		consumed = pairing
		return nil
	})
	return consumed, err
}

func mobileTokenName(deviceName, pairingID string) string {
	name := "Mobile"
	if strings.TrimSpace(deviceName) != "" {
		name += " · " + strings.TrimSpace(deviceName)
	}
	// PersonalToken.name is unique. Keep the random part of the ID even
	// when two identical, long device names need truncation.
	id := []rune(strings.TrimPrefix(pairingID, "pair_"))
	suffix := id[:min(len(id), 16)]
	label := []rune(name)
	return string(label[:min(len(label), 60-3-len(suffix))]) + " · " + string(suffix)
}
