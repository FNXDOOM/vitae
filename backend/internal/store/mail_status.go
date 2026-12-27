package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
)

// MailSent checks only the local record for the original pairing. The field
// order and optional delivery prefix match the two existing Next writers.
func (s *Store) MailSent(ctx context.Context, token, profile, app, receipt string, delivery bool, now time.Time) (bool, error) {
	if token == "" || strings.HasPrefix(token, "web_") {
		return false, ErrUnauthorized
	}
	if profile == "" || app == "" || receipt == "" {
		return false, ErrValidation
	}
	scope := struct {
		ApplicationID string `json:"applicationId"`
		ProfileID     string `json:"profileId"`
		TokenID       string `json:"tokenId"`
	}{app, profile, token}
	parts := []any{scope, receipt}
	if delivery {
		parts = []any{"delivery", scope, receipt}
	}
	encoded, err := json.Marshal(parts)
	if err != nil {
		return false, err
	}
	key := auth.HashToken(string(encoded))
	var sent sql.NullString
	err = s.inTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := s.queryApplication(ctx, tx, app, profile, true); err != nil {
			return err
		}
		if err := s.requireWritableToken(ctx, tx, token, now); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT "sentId" FROM "GmailReplyDelivery" WHERE "mobileReceipt"=?`), key).Scan(&sent)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return err == nil && sent.Valid && sent.String != "", err
}
