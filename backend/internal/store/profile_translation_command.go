package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// BeginProfileTranslation creates a persistent fresh copy and the receipt for
// a subsequent, separately claimed translation. It never calls a provider.
func (s *Store) BeginProfileTranslation(ctx context.Context, c TranslationCommand, now time.Time) (TranslationReceipt, error) {
	var out TranslationReceipt
	name, language := documentTrim(c.Name), documentTrim(c.Language)
	if name == "" || !validBasicText(name, 60) || language == "" || !validBasicText(language, 40) || strings.HasPrefix(c.TokenID, "web_") {
		return out, ErrValidation
	}
	binding, operation, err := writeReceipt(c.TokenID, c.SourceID, "", c.Key, translationOperationType, domain.ProfileCommand{Action: c.Revision, Name: name, Revision: language})
	if err != nil {
		return out, err
	}
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if s.dialect == DialectPostgres {
			if _, err := tx.ExecContext(ctx, `LOCK TABLE "Profile" IN SHARE ROW EXCLUSIVE MODE`); err != nil {
				return err
			}
		}
		if err := s.requireWritableToken(ctx, tx, c.TokenID, now); err != nil {
			return err
		}
		savedOperation, profileId, err := "", "", error(nil)
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT operation,"resourceId" FROM "MobileRequest" WHERE "key"=? AND "tokenId"=?`), binding, c.TokenID).Scan(&savedOperation, &profileId); err == nil {
			if savedOperation != operation {
				return ErrConflict
			}
			out = TranslationReceipt{ID: profileId, ProfileID: profileId, Replayed: true}
			return nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		sourceState, err := s.managementState(ctx, tx, c.SourceID)
		if err != nil {
			return err
		}
		if sourceState.Revision != c.Revision {
			return ErrConflict
		}
		profileId, err = randomid.New("profile_")
		if err != nil {
			return err
		}
		if err := s.copyProfile(ctx, tx, sourceState, profileId, name, now); err != nil {
			return err
		}
		cloneState, err := s.managementState(ctx, tx, profileId)
		if err != nil {
			return err
		}
		own, headline, summary, err := s.loadSnapshotProfileSettingsTx(ctx, tx, profileId)
		if err != nil {
			return err
		}
		profile, err := s.loadSnapshotProfileTx(ctx, tx, profileId, headline, summary, own)
		if err != nil {
			return err
		}
		parts := profile.translationProfile()
		sharedRevision, err := s.translationSharedRevision(ctx, tx)
		if err != nil {
			return err
		}
		source, err := encodeTranslationSource(parts, sharedRevision)
		if err != nil {
			return err
		}
		if len(source) > 8<<20 {
			return ErrValidation
		}
		stamp := timestampArg(s.dialect, now)
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "GoProfileTranslation"
			(id,"sourceId","copyId","tokenId","requestKey",operation,language,"sourceRevision","copyRevision",source,phase,"createdAt","updatedAt")
			VALUES (?,?,?,?,?,?,?,?,?,?,'QUEUED',?,?)`), profileId, c.SourceID, profileId, c.TokenID, binding, operation, language, sourceState.Revision, cloneState.Revision, string(source), stamp, stamp); err != nil {
			return err
		}
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt") VALUES (?,?,?,?,?) ON CONFLICT ("key") DO NOTHING`), binding, c.TokenID, operation, profileId, stamp)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('openProfileId',?,?) ON CONFLICT ("key") DO UPDATE SET value=excluded.value,"updatedAt"=excluded."updatedAt"`), profileId, stamp); err != nil {
			return err
		}
		out = TranslationReceipt{ID: profileId, ProfileID: profileId, Status: "QUEUED"}
		return nil
	})
	if out.Replayed && err == nil {
		status, statusErr := s.ProfileTranslationStatus(ctx, c.TokenID, c.SourceID, out.ProfileID, now)
		out.Status = status.Status
		err = statusErr
	}
	return out, err
}

// ClaimProfileTranslation validates its captured source and moves an owned
// copy's phase to PREPARING. Provider access comes only after the next guard.
func (s *Store) ClaimProfileTranslation(ctx context.Context, id string) (TranslationExecution, bool, error) {
	var execution TranslationExecution
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		execution = TranslationExecution{}
		var phase string
		var source jsonColumn
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT "sourceId","copyId","tokenId",language,"sourceRevision","copyRevision",source,phase
			FROM "GoProfileTranslation" WHERE id=?`), id).Scan(&execution.SourceID, &execution.CopyID, &execution.TokenID, &execution.Language,
			&execution.SourceRevision, &execution.CopyRevision, &source, &phase)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil || phase != "QUEUED" {
			return err
		}
		execution.Source = append([]byte(nil), source.Raw...)
		_, revision, decodeErr := DecodeProfileTranslationSource(execution.Source)
		if decodeErr != nil {
			stamp := timestampArg(s.dialect, time.Now().UTC())
			return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "GoProfileTranslation" SET phase='FAILED_PRE_PROVIDER',source='{}',"finishedAt"=?,"updatedAt"=? WHERE id=? AND phase='QUEUED'`), stamp, stamp, id))
		}
		execution.SharedRevision = revision
		affected, err := tx.ExecContext(ctx, s.rebind(`UPDATE "GoProfileTranslation" SET phase='PREPARING',"updatedAt"=? WHERE id=? AND phase='QUEUED'`), timestampArg(s.dialect, time.Now().UTC()), id)
		if err != nil {
			return err
		}
		if n, _ := affected.RowsAffected(); n != 1 {
			return nil
		}
		execution.ID = id
		return nil
	})
	return execution, err == nil && execution.ID != "", err
}

// Queue returns only active native translation attempts; plain copies and
// document jobs are excluded by schema, not by loose Job-key matching.
func (s *Store) QueuedProfileTranslationIDs(ctx context.Context, limit int) ([]string, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrValidation
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT id FROM "GoProfileTranslation" WHERE phase='QUEUED' ORDER BY "createdAt",id LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) translationStatus(ctx context.Context, tokenID, sourceID, copyID string, now time.Time, write bool) (string, error) {
	var status string
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, tokenID, now, write); err != nil {
			return err
		}
		scanErr := tx.QueryRowContext(ctx, s.rebind(`SELECT phase FROM "GoProfileTranslation" WHERE id=? AND "sourceId"=? AND "copyId"=? AND "tokenId"=?`), copyID, sourceID, copyID, tokenID).Scan(&status)
		if errors.Is(scanErr, sql.ErrNoRows) {
			return ErrNotFound
		}
		return scanErr
	})
	return status, err
}

func (s *Store) ProfileTranslationStatus(ctx context.Context, tokenID, sourceID, copyID string, now time.Time) (TranslationStatus, error) {
	status, err := s.translationStatus(ctx, tokenID, sourceID, copyID, now, false)
	if err != nil {
		return TranslationStatus{}, err
	}
	switch status {
	case "SUCCEEDED":
		status = "DONE"
	case "FAILED_PRE_PROVIDER":
		status = "FAILED"
	case "QUEUED":
		status = "QUEUED"
	case "PREPARING", "PROVIDER_STARTED", "COMMITTED":
		status = "RUNNING"
	default:
		status = "UNKNOWN"
	}
	return TranslationStatus{ID: copyID, Status: status}, nil
}
