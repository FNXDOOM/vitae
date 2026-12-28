package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Only the original pairing can inspect a legacy mobile job. A left join
// preserves the distinction between an absent receipt and a retained claim
// whose finished job was removed by retention.
func (s *Store) positionJob(ctx context.Context, token, profile, posting, key, kind string, now time.Time) (string, []byte, error) {
	if token == "" || strings.HasPrefix(token, "web_") {
		return "", nil, ErrUnauthorized
	}
	var status sql.NullString
	var result []byte
	err := s.inTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, token, now, false); err != nil {
			return err
		}
		if err := s.lockProfile(ctx, tx, profile, false); err != nil {
			return err
		}
		if posting != "" {
			query := `SELECT description FROM "Posting" WHERE id=? AND complete=true AND ` + visiblePosition
			if s.dialect == DialectPostgres {
				query += ` FOR SHARE`
			}
			var description string
			if err := tx.QueryRowContext(ctx, s.rebind(query), posting).Scan(&description); err != nil {
				return notFoundOrWrap("posting", err)
			}
			if documentTrim(description) == "" {
				return ErrNotFound
			}
		}
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT j.status,CAST(j.result AS TEXT)
			FROM "MobileRequest" m LEFT JOIN "Job" j ON j.id=m."resourceId" AND j.type=?
			WHERE m."key"=? AND m."tokenId"=?`), kind, key, token).Scan(&status, &result)
		if err != nil {
			return notFoundOrWrap("position job", err)
		}
		return nil
	})
	return status.String, result, err
}

// Match the legacy result schemas: property names are case-sensitive and
// JSON numbers like 0.0 are integers when they have no fractional part.
func jobResultInt(raw []byte, field string) (int, bool) {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil {
		return 0, false
	}
	value, ok := fields[field].(float64)
	if !ok || value < -9007199254740991 || value > 9007199254740991 || float64(int(value)) != value {
		return 0, false
	}
	return int(value), true
}

func (s *Store) PositionScoreStatus(ctx context.Context, token, profile, posting string, now time.Time) (domain.ScoreStatus, error) {
	key, err := domain.PositionScoreSlot(profile, posting)
	if err != nil || posting == "" {
		return domain.ScoreStatus{}, ErrValidation
	}
	status, raw, err := s.positionJob(ctx, token, profile, posting, key, "mobile-position-score", now)
	if err != nil {
		return domain.ScoreStatus{}, err
	}
	switch status {
	case "QUEUED", "RUNNING":
		return domain.ScoreStatus{Status: status}, nil
	case "DONE":
		if score, ok := jobResultInt(raw, "score"); ok && score >= 0 && score <= 100 {
			return domain.ScoreStatus{Status: status, Score: &score}, nil
		}
	}
	return domain.ScoreStatus{Status: "UNKNOWN"}, nil
}

func (s *Store) PortalSearchStatus(ctx context.Context, token, profile, handle string, now time.Time) (domain.SearchStatus, error) {
	key, err := domain.PortalSearchReceipt(token, profile, handle)
	if err != nil || handle == "" {
		return domain.SearchStatus{}, ErrValidation
	}
	status, raw, err := s.positionJob(ctx, token, profile, "", key, "portal-search", now)
	if err != nil {
		return domain.SearchStatus{}, err
	}
	switch status {
	case "QUEUED", "RUNNING", "DONE", "FAILED":
	default:
		return domain.SearchStatus{}, ErrNotFound
	}
	found, _ := jobResultInt(raw, "found")
	return domain.SearchStatus{Status: status, Found: found, More: portalHasMore(status, raw)}, nil
}

func portalHasMore(status string, raw []byte) bool {
	offset, ok := jobResultInt(raw, "nextOffset")
	return status == "DONE" && ok && offset > 0 && offset <= 9980 && offset%20 == 0
}
