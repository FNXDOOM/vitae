package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// UnitStartRequest contains only already authenticated/validated public inputs.
// Text is always read from the current document, never supplied by the caller.
type UnitStartRequest struct {
	Scope            domain.UnitRegenerationScope
	ExpectedRevision string
	IdempotencyKey   string
	Now              time.Time
}

type UnitStartResult struct {
	JobID    string
	Created  bool
	Replayed bool
}

var ErrRegenerationExpired = errors.New("regeneration request expired")
var ErrLegacyExecution = errors.New("job cannot be claimed by the Go runner")

type unitCurrent struct {
	jobID           string
	attemptRevision *int64
	phase           string
	providerStarted *bool
}

func (c unitCurrent) providerStartedValue() bool {
	return c.providerStarted != nil && *c.providerStarted
}

type unitJobInput struct {
	ApplicationID string                 `json:"applicationId"`
	Document      domain.DocumentKind    `json:"document"`
	UnitID        string                 `json:"unitId"`
	From          string                 `json:"from"`
	MobileScope   *unitStoredMobileScope `json:"mobileScope,omitempty"`
}

type unitStoredMobileScope struct {
	ProfileID        string `json:"profileId"`
	TokenID          string `json:"tokenId"`
	DocumentRevision string `json:"documentRevision"`
}

// StartUnitRegeneration writes the durable job, attempt and request receipt
// together. It never enqueues work before this transaction commits.
func (s *Store) StartUnitRegeneration(ctx context.Context, r UnitStartRequest) (UnitStartResult, error) {
	var result UnitStartResult
	validationScope := r.Scope
	validationScope.JobID = "new-job"
	if strings.HasPrefix(r.Scope.TokenID, "web_") {
		return result, ErrUnauthorized
	}
	if !validUnitRegenerationScope(validationScope) || r.IdempotencyKey == "" {
		return result, ErrValidation
	}
	if _, err := domain.ParseDocumentRevision(r.ExpectedRevision); err != nil {
		return result, ErrValidation
	}
	hash, err := domain.MobileOperationHash(domain.MobileOperation{
		ProfileID: r.Scope.ProfileID, ApplicationID: r.Scope.ApplicationID,
		UnitID: r.Scope.UnitID, ExpectedDocumentRevision: r.ExpectedRevision, Kind: r.Scope.Kind,
	})
	if err != nil {
		return result, err
	}
	requestKey := domain.UnitRegenerationRequestKey(r.Scope.TokenID, r.IdempotencyKey)
	operation := domain.UnitRegenerationJobType + ":" + hash
	r.Scope.JobID = ""
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if s.dialect == DialectPostgres {
			if _, err := tx.ExecContext(ctx, s.rebind(`SELECT pg_advisory_xact_lock(hashtext(?))`), requestKey); err != nil {
				return err
			}
		}
		// Both runtimes use an application no-op write as their serialization point.
		var locked int
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM "Application"
			WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false`),
			r.Scope.ApplicationID, r.Scope.ProfileID).Scan(&locked); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET id=id WHERE id=?`), r.Scope.ApplicationID); err != nil {
			return err
		}
		if err := s.requireWritableToken(ctx, tx, r.Scope.TokenID, r.Now); err != nil {
			return err
		}
		// Keep the lock order: advisory request lock, application, token, request.
		var existingOperation, existingJob string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT operation,"resourceId" FROM "MobileRequest" WHERE "key"=? AND "tokenId"=?`), requestKey, r.Scope.TokenID).
			Scan(&existingOperation, &existingJob)
		if err == nil {
			if existingOperation != operation {
				return ErrConflict
			}
			if locked == 0 {
				return ErrRegenerationExpired
			}
			var present int
			if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM "Job" WHERE id=?`), existingJob).Scan(&present); err != nil {
				return err
			}
			if present != 1 {
				return ErrRegenerationExpired
			}
			result = UnitStartResult{JobID: existingJob, Replayed: true}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if locked == 0 {
			return ErrNotFound
		}
		whole, err := s.lockUnitCurrent(ctx, tx, r.Scope.ApplicationID, "DOCUMENT_AI", "application")
		if err != nil {
			return err
		}
		if whole != nil && whole.phase != "SUCCEEDED" {
			return ErrConflict
		}
		current, err := s.lockUnitCurrent(ctx, tx, r.Scope.ApplicationID, string(r.Scope.Kind), r.Scope.UnitID)
		if err != nil {
			return err
		}
		if current != nil && (current.phase == "QUARANTINED" || current.phase == "LEGACY_UNKNOWN") {
			return ErrConflict
		}
		var units jsonColumn
		var revision timestamp
		err = tx.QueryRowContext(ctx, s.rebind(`SELECT units,"updatedAt" FROM "Document"
			WHERE "applicationId"=? AND kind=?`), r.Scope.ApplicationID, string(r.Scope.Kind)).Scan(&units, &revision)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if revision.Time.UTC().Truncate(time.Millisecond).UnixMilli() != mustRevisionTime(r.ExpectedRevision).UnixMilli() {
			return ErrConflict
		}
		currentUnits := domain.ParseDocumentUnits(units.Raw)
		if currentUnits == nil {
			return ErrConflict
		}
		from, found := findUnit(currentUnits, r.Scope.UnitID)
		if !found {
			return ErrNotFound
		}
		rows, err := tx.QueryContext(ctx, s.rebind(`SELECT id,status,input,error FROM "Job"
			WHERE "applicationId"=? AND type='regenerate-unit' AND (status IN ('QUEUED','RUNNING') OR error=?) ORDER BY "createdAt"`), r.Scope.ApplicationID, rewriteInterrupted)
		if err != nil {
			return err
		}
		var jobs []unitIndexedJob
		for rows.Next() {
			var job unitIndexedJob
			var input jsonColumn
			var message sql.NullString
			if err := rows.Scan(&job.id, &job.status, &input, &message); err != nil {
				rows.Close()
				return err
			}
			var stored unitJobInput
			if json.Unmarshal(input.Raw, &stored) != nil || stored.ApplicationID != r.Scope.ApplicationID ||
				stored.Document != r.Scope.Kind || stored.UnitID != r.Scope.UnitID {
				continue
			}
			job.input = stored
			job.unknown = message.Valid && message.String == rewriteInterrupted
			jobs = append(jobs, job)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, job := range jobs {
			if job.unknown && job.input.MobileScope != nil {
				return ErrConflict
			}
		}
		var active []unitIndexedJob
		for _, job := range jobs {
			if job.status == "QUEUED" || job.status == "RUNNING" {
				active = append(active, job)
			}
		}
		if len(active) > 0 {
			if len(active) != 1 || current == nil || current.jobID != active[0].id {
				return ErrConflict
			}
			stored := active[0].input.MobileScope
			if stored == nil || stored.TokenID != r.Scope.TokenID || stored.ProfileID != r.Scope.ProfileID ||
				stored.DocumentRevision != r.ExpectedRevision || active[0].input.From != from.Text ||
				(current.phase != "QUEUED" && current.phase != "PREPARING" && current.phase != "PROVIDER_STARTED" && current.phase != "COMMITTED") {
				return ErrConflict
			}
			// A Go caller can follow only a persisted Go-owned execution. An older
			// Next job remains for the original runner to finish.
			if !s.goOwnedExecution(ctx, tx, active[0].id) {
				return ErrLegacyExecution
			}
			_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRequest"
				("key","tokenId",operation,"resourceId","createdAt") VALUES (?,?,?,?,?)`),
				requestKey, r.Scope.TokenID, operation, active[0].id, timestampArg(s.dialect, r.Now))
			if err != nil {
				return err
			}
			result = UnitStartResult{JobID: active[0].id}
			return nil
		}
		if current != nil && current.phase != "SUCCEEDED" && current.phase != "FAILED_PRE_PROVIDER" {
			return ErrConflict
		}
		if current != nil && current.phase == "FAILED_PRE_PROVIDER" {
			return ErrConflict
		}
		jobID, err := randomid.New("job_")
		if err != nil {
			return err
		}
		raw, err := json.Marshal(unitJobInput{
			ApplicationID: r.Scope.ApplicationID, Document: r.Scope.Kind, UnitID: r.Scope.UnitID, From: from.Text,
			MobileScope: &unitStoredMobileScope{ProfileID: r.Scope.ProfileID, TokenID: r.Scope.TokenID, DocumentRevision: r.ExpectedRevision},
		})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "Job" (id,type,"key","applicationId",input,status,"updatedAt") VALUES (?,'regenerate-unit',?,?,?,'QUEUED',?)`),
			jobID, domain.UnitRegenerationJobKey(r.Scope.ApplicationID), r.Scope.ApplicationID, string(raw), timestampArg(s.dialect, r.Now)); err != nil {
			return err
		}
		if err := allocateUnitAttempt(ctx, s, tx, r.Scope.ApplicationID, string(r.Scope.Kind), r.Scope.UnitID, jobID, current, r.Now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRequest"

			("key","tokenId",operation,"resourceId","createdAt") VALUES (?,?,?,?,?)`),
			requestKey, r.Scope.TokenID, operation, jobID, timestampArg(s.dialect, r.Now)); err != nil {
			return err
		}
		if err := s.registerGoExecution(ctx, tx, jobID, r.Now); err != nil {
			return err
		}
		result = UnitStartResult{JobID: jobID, Created: true}
		return nil
	})
	return result, err
}

type unitIndexedJob struct {
	id, status string
	unknown    bool
	input      unitJobInput
}

func mustRevisionTime(value string) time.Time {
	parsed, _ := domain.ParseDocumentRevision(value)
	return parsed
}

func findUnit(units []domain.DocumentUnit, id string) (domain.DocumentUnit, bool) {
	for _, unit := range units {
		if unit.ID == id {
			return domain.DocumentUnit{
				ID: unit.ID, Label: unit.Label, Text: unit.Text,
				Unverified: copyStringsPointer(unit.Unverified), Serves: copyServesPointer(unit.Serves),
			}, true
		}
	}
	return domain.DocumentUnit{}, false
}

func copyStringsPointer(values *[]string) *[]string {
	if values == nil {
		return nil
	}
	copy := append([]string(nil), (*values)...)
	return &copy
}
func copyServesPointer(values *[]domain.DocumentUnitServes) *[]domain.DocumentUnitServes {
	if values == nil {
		return nil
	}
	copy := append([]domain.DocumentUnitServes(nil), (*values)...)
	return &copy
}

func (s *Store) lockUnitCurrent(ctx context.Context, tx *sql.Tx, app, kind, unit string) (*unitCurrent, error) {
	var current unitCurrent
	var revision sql.NullInt64
	var started sql.NullBool
	err := tx.QueryRowContext(ctx, s.rebind(`UPDATE "MobileRegenerationAttempt" SET phase=phase
		WHERE "applicationId"=? AND kind=? AND "unitId"=? AND "supersededAt" IS NULL
		RETURNING "jobId","attemptRevision",phase,"providerStarted"`), app, kind, unit).Scan(&current.jobID, &revision, &current.phase, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if revision.Valid {
		value := revision.Int64
		current.attemptRevision = &value
	}
	if started.Valid {
		value := started.Bool
		current.providerStarted = &value
	}
	return &current, nil
}

func allocateUnitAttempt(ctx context.Context, s *Store, tx *sql.Tx, app, kind, unit, job string, previous *unitCurrent, now time.Time) error {
	stamp := now.UTC().Format("2006-01-02T15:04:05.000Z")
	var revision int64 = 1
	if previous != nil {
		if previous.phase != "SUCCEEDED" || previous.attemptRevision == nil {
			return ErrConflict
		}
		res, err := tx.ExecContext(ctx, s.rebind(`UPDATE "MobileRegenerationAttempt" SET "supersededAt"=?
			WHERE "jobId"=? AND "attemptRevision"=? AND phase='SUCCEEDED' AND "supersededAt" IS NULL`), stamp, previous.jobID, *previous.attemptRevision)
		if err := oneRow(res, err); err != nil {
			return err
		}
		revision = *previous.attemptRevision + 1
	}
	_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRegenerationAttempt"
		("jobId","applicationId",kind,"unitId","attemptRevision",phase,"providerStarted","createdAt")
		VALUES (?,?,?,?,?,'QUEUED',FALSE,?)`), job, app, kind, unit, revision, stamp)
	return err
}

func oneRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) registerGoExecution(ctx context.Context, tx *sql.Tx, job string, now time.Time) error {
	_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "GoJobExecution" ("jobId","createdAt") VALUES (?,?)`), job, timestampArg(s.dialect, now))
	return err
}

func (s *Store) goOwnedExecution(ctx context.Context, tx *sql.Tx, job string) bool {
	var owned bool
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "GoJobExecution" WHERE "jobId"=?)`), job).Scan(&owned)
	return err == nil && owned
}
