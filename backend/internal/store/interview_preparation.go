package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

const (
	PrepareInterview DocumentOperation = "prepareInterview"
	// This is an attempt discriminator. No Document is created.
	InterviewScope domain.DocumentKind = "INTERVIEW_PREP"
)

func (s *Store) WithInterviewPreparation() *Store {
	scoped := *s
	scoped.interviewPreparation = true
	return &scoped
}

func isPreparationID(id string) bool {
	return strings.HasPrefix(id, "job_prep_") || strings.HasPrefix(id, "job_web_prep_")
}

// The round and checklist may change without advancing the application.
// Neither private notes nor previous checklist wording belongs in the job.
type PreparationRound struct {
	ID            string
	Round         int
	Minutes       *int
	Place, People string
	Title, Role   string
	Revision      time.Time
	ContentHash   string
}

func (in documentJobInput) validPreparation(id string) bool {
	original := in.MobileScope.Original
	return isPreparationID(id) && in.MobileScope.Kind == InterviewScope && len(in.InterviewHash) == 64 &&
		(original == nil && in.InterviewID == "" || original != nil && original.ID == in.InterviewID) &&
		in.Request == "" && in.Kind == "" && in.Viewing == "" && in.Target == nil && in.Mode == "" && in.MessageID == "" &&
		in.HistoryHash == "" && in.EmailHash == "" && in.Originals == nil && in.DocumentsHash == ""
}

func (in documentJobInput) matchesPreparation(round PreparationRound) bool {
	hash, err := domain.CanonicalMobileJSONHash(round)
	return err == nil && hash == in.InterviewHash && round.ID == in.InterviewID
}

// Block legacy job creation, ticks and insertion of a newer round before
// acquiring the repeatable-read snapshot. No locks span provider I/O.
func (s *Store) lockInterviewPreparation(ctx context.Context, tx *sql.Tx) error {
	if s.dialect != DialectPostgres {
		return nil
	}
	_, err := tx.ExecContext(ctx, `LOCK TABLE "Job","Interview" IN SHARE ROW EXCLUSIVE MODE NOWAIT`)
	return emailLockError(err)
}

func (s *Store) preparationRound(ctx context.Context, tx *sql.Tx, scope domain.DocumentJobScope, original *DocumentOriginal) (PreparationRound, error) {
	var round PreparationRound
	if !s.interviewPreparation || scope.Kind != InterviewScope {
		return round, ErrUnauthorized
	}
	var eligible bool
	var at nullTimestamp
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT status='INTERVIEW' AND COALESCE("interviewEventId",'') NOT LIKE 'pending:%'
		AND NOT EXISTS(SELECT 1 FROM "Job" j WHERE (j."applicationId"=a.id OR j."key"=?) AND j.id<>?
			AND j.type='prepare-interview' AND j.status IN ('QUEUED','RUNNING')), "nextInterviewAt",title,role
		FROM "Application" a WHERE a.id=? AND a."profileId"=? AND a."archivedAt" IS NULL AND a."awaitingReview"=false`),
		"prepare:"+scope.ApplicationID, scope.JobID, scope.ApplicationID, scope.ProfileID).Scan(&eligible, &at, &round.Title, &round.Role)
	if err != nil {
		return round, notFoundOrWrap("interview application", err)
	}
	if !eligible {
		return round, ErrConflict
	}
	var stamp timestamp
	var prep jsonColumn
	var generator sql.NullString
	var notes string
	var date nullTimestamp
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT id,round,minutes,place,people,"updatedAt",prep,"prepWrittenWith","at",notes
		FROM "Interview" WHERE "applicationId"=? ORDER BY round DESC LIMIT 1`), scope.ApplicationID).
		Scan(&round.ID, &round.Round, &round.Minutes, &round.Place, &round.People, &stamp, &prep, &generator, &date, &notes)
	if errors.Is(err, sql.ErrNoRows) {
		if original != nil {
			return round, ErrConflict
		}
		round.Round = 1
	} else if err != nil {
		return round, err
	} else {
		if original == nil || round.ID != original.ID || round.Round < 1 || utf16Units(round.Place) > 300 || utf16Units(round.People) > 2000 ||
			round.Minutes != nil && (*round.Minutes < 1 || *round.Minutes > 1440) {
			return round, ErrConflict
		}
		expected, err := domain.ParseDocumentRevision(original.Revision)
		if err != nil || !stamp.Time.Equal(expected) {
			return round, ErrConflict
		}
		round.Revision = stamp.Time.UTC()
		if prep.Valid && !snapshotRawNull(prep.Raw) {
			if _, items := parsePrep(prep.Raw); items == nil {
				return round, ErrConflict
			}
		}
	}
	raw, err := json.Marshal([]any{at.Pointer(), date.Pointer(), generator, prep.Raw, notes})
	if err != nil {
		return round, err
	}
	round.ContentHash = auth.HashToken(string(raw))
	return round, nil
}

func (s *Store) completePreparation(ctx context.Context, tx *sql.Tx, e DocumentExecution, current checkedDocument, answer DocumentAnswer, now time.Time) error {
	if len(answer.Checklist) == 0 || len(answer.Checklist) > 6 || answer.PromptVersion != "prepare-interview@2" && answer.PromptVersion != "prepare-interview@2+own" {
		return ErrValidation
	}
	for _, item := range answer.Checklist {
		if item.Done || item.DoneAt != nil || documentTrim(item.Text) == "" || containsNUL(item.Text) || containsNUL(item.Why) {
			return ErrValidation
		}
	}
	raw, err := json.Marshal(answer.Checklist)
	if err != nil || len(raw) > 60<<10 {
		return ErrValidation
	}
	app := e.Scope.ApplicationID
	round := current.interview
	stamp := timestampArg(s.dialect, nextEntryRevision(now, round.Revision))
	if round.ID == "" {
		id, err := randomid.New("round_")
		if err != nil {
			return err
		}
		// Copy an existing dashboard date, without touching Calendar links.
		err = oneRow(tx.ExecContext(ctx, s.rebind(`INSERT INTO "Interview" (id,"applicationId",round,"at",place,people,notes,prep,"prepWrittenWith","createdAt","updatedAt")
			SELECT ?,id,1,"nextInterviewAt",'','','',`+s.jsonPlaceholder()+`,?,?,? FROM "Application" WHERE id=?
			ON CONFLICT ("applicationId",round) DO NOTHING`), id, string(raw), answer.PromptVersion, stamp, stamp, app))
		if err != nil {
			return err
		}
	} else if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Interview" SET prep=`+s.jsonPlaceholder()+`,"prepWrittenWith"=?,"updatedAt"=? WHERE id=? AND "applicationId"=?`),
		string(raw), answer.PromptVersion, stamp, round.ID, app)); err != nil {
		return err
	}
	if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET "updatedAt"=? WHERE id=? AND "profileId"=? AND status='INTERVIEW'`),
		timestampArg(s.dialect, nextEntryRevision(now, current.appRevision)), app, e.Scope.ProfileID)); err != nil {
		return err
	}
	return s.commitDocumentAttempt(ctx, tx, e, raw, now)
}
