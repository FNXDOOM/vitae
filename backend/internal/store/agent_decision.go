package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// DecideAgentDraft is the signed review handler's local equivalent. Serialize
// with the legacy search writer, then check the receipt before requiring a
// pending draft: a committed dismissal has already deleted the application.
func (s *Store) DecideAgentDraft(ctx context.Context, token string, d domain.AgentDecision, now time.Time) (bool, error) {
	if d.Decision != "approve" && d.Decision != "dismiss" {
		return false, ErrValidation
	}
	key, operation, err := d.Receipt(token)
	if err != nil {
		return false, err
	}
	var replay bool
	err = s.inTransaction(ctx, func(tx *sql.Tx) error {
		lock := ""
		if s.dialect == DialectPostgres {
			if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(621746001)`); err != nil {
				return err
			}
			lock = " FOR UPDATE"
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE "AgentCandidate" SET id=id WHERE id=?`, d.CandidateID); err != nil {
				return err
			}
		}
		var app sql.NullString
		var status, salary string
		var candidateRev timestamp
		candidateErr := tx.QueryRowContext(ctx, s.rebind(`SELECT "applicationId",status,salary,"updatedAt" FROM "AgentCandidate" WHERE id=?`+lock), d.CandidateID).Scan(&app, &status, &salary, &candidateRev)
		if candidateErr != nil && !errors.Is(candidateErr, sql.ErrNoRows) {
			return candidateErr
		}
		if err := s.requireWritableToken(ctx, tx, token, now); err != nil {
			return err
		}
		var err error
		replay, err = s.bindMobileReceipt(ctx, tx, token, key, operation, d.ApplicationID, now)
		if err != nil || replay {
			return err
		}
		if !app.Valid || status != "DRAFTED" {
			return ErrConflict
		}
		if app.String != d.ApplicationID {
			return ErrNotFound
		}
		var appRev timestamp
		var pending bool
		err = tx.QueryRowContext(ctx, s.rebind(`SELECT "updatedAt",("awaitingReview" AND status='DRAFT' AND origin='AGENT' AND "archivedAt" IS NULL AND "sentAt" IS NULL)
			FROM "Application" WHERE id=? AND "profileId"=?`+lock), d.ApplicationID, d.ProfileID).Scan(&appRev, &pending)
		if err != nil {
			return notFoundOrWrap("pending application", err)
		}
		if !pending || !d.ApplicationRevision.Equal(appRev.Time) || !d.Revision.Equal(candidateRev.Time) {
			return ErrConflict
		}

		// Deletion relies on cascading foreign keys for all private draft data.
		if s.dialect == DialectSQLite && d.Decision == "dismiss" {
			var enabled bool
			if err := tx.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&enabled); err != nil {
				return err
			}
			if !enabled {
				return ErrConflict
			}
		}
		stamp := timestampArg(s.dialect, now)
		posting, linked, err := s.storeAgentPosting(ctx, tx, d.CandidateID, salary, stamp)
		if err != nil {
			return err
		}
		// The posting and application form a one-to-one link. Check both
		// directions before releasing a draft or cascading its deletion.
		if linked.Valid && linked.String != app.String {
			return ErrConflict
		}
		var other string
		err = tx.QueryRowContext(ctx, s.rebind(`SELECT id FROM "Posting" WHERE "applicationId"=? AND id<>?`+lock), app.String, posting).Scan(&other)
		if err == nil {
			return ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		next := timestampArg(s.dialect, nextEntryRevision(now, candidateRev.Time))
		one := func(query string, args ...any) error {
			return checkProfileInsert(tx.ExecContext(ctx, s.rebind(query), args...))
		}
		if d.Decision == "approve" {
			if !linked.Valid {
				if err := one(`UPDATE "Posting" SET "applicationId"=? WHERE id=? AND "applicationId" IS NULL`, app.String, posting); err != nil {
					return err
				}
			}
			if err := one(`UPDATE "AgentCandidate" SET status='APPROVED',"updatedAt"=? WHERE id=?`, next, d.CandidateID); err != nil {
				return err
			}
			return one(`UPDATE "Application" SET "awaitingReview"=false,"updatedAt"=? WHERE id=?`, timestampArg(s.dialect, nextEntryRevision(now, appRev.Time)), app.String)
		}
		if err := one(`UPDATE "Posting" SET "dismissedAt"=?,"dismissReason"='', "savedAt"=NULL,"seenAt"=?,"archivedAt"=NULL,
			description='',complete=false WHERE id=?`, stamp, stamp, posting); err != nil {
			return err
		}
		if err := one(`UPDATE "AgentCandidate" SET status='DISMISSED',place='',remote=NULL,salary='', "postedAt"=NULL,url='',via='',
			description='',complete=false,reasons='[]',"redFlags"='[]',error=NULL,"applicationId"=NULL,"updatedAt"=? WHERE id=?`, next, d.CandidateID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM "AgentCandidateSearch" WHERE "candidateId"=?`), d.CandidateID); err != nil {
			return err
		}
		return one(`DELETE FROM "Application" WHERE id=? AND "awaitingReview"=true`, app.String)
	})
	return replay && err == nil, err
}

// Preserve an existing full posting when the search returned only an excerpt.
// Do not change saved or dismissed dates on approval, or steal another link.
func (s *Store) storeAgentPosting(ctx context.Context, tx *sql.Tx, candidate, salary string, stamp any) (string, sql.NullString, error) {
	id, err := randomid.New("posting_")
	if err != nil {
		return "", sql.NullString{}, err
	}
	pay := parsePostingPay(salary)
	var linked sql.NullString
	err = tx.QueryRowContext(ctx, s.rebind(`INSERT INTO "Posting" (id,source,"externalId",title,company,place,remote,salary,
		"postedAt",url,via,description,complete,"salaryMin","salaryMax","salaryPeriod","salaryCurrency","createdAt","updatedAt","lastFoundAt")
		SELECT ?,source,"externalId",title,company,place,remote,salary,"postedAt",url,via,description,complete,?,?,?,?,?,?,?
		FROM "AgentCandidate" WHERE id=?
		ON CONFLICT (source,"externalId") DO UPDATE SET title=excluded.title,company=excluded.company,place=excluded.place,
		remote=excluded.remote,salary=excluded.salary,"postedAt"=excluded."postedAt",url=excluded.url,via=excluded.via,
		"salaryMin"=excluded."salaryMin","salaryMax"=excluded."salaryMax","salaryPeriod"=excluded."salaryPeriod","salaryCurrency"=excluded."salaryCurrency",
		description=CASE WHEN "Posting".complete AND NOT excluded.complete THEN "Posting".description ELSE excluded.description END,
		complete=("Posting".complete OR excluded.complete),"updatedAt"=excluded."updatedAt"
		RETURNING id,"applicationId"`), id, pay.low, pay.high, pay.period, pay.currency, stamp, stamp, stamp, candidate).Scan(&id, &linked)
	return id, linked, err
}
