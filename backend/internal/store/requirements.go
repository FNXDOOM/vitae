package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const CheckRequirements DocumentOperation = "checkRequirements"
const RequirementsScope domain.DocumentKind = "REQUIREMENTS"

// A nil readiness check permits receipt recovery only. The check must use
// the supplied transaction snapshot without database or provider I/O.
func (s *Store) WithRequirements(ready func(map[string]string) bool) *Store {
	scoped := *s
	scoped.requirements = true
	scoped.requirementScorerReady = ready
	return &scoped
}

func requirementJob(id string) bool {
	return strings.HasPrefix(id, "job_req_") || strings.HasPrefix(id, "job_web_req_")
}

func (in documentJobInput) validRequirements(id string) bool {
	return requirementJob(id) && in.MobileScope.Kind == RequirementsScope && in.MobileScope.Original == nil && len(in.RequirementsHash) == 64 &&
		in.Message == nil && in.MessageHash == "" && in.Kind == "" && in.Request == "" && in.Target == nil && in.Mode == "" && in.Viewing == "" && in.MessageID == "" && in.Originals == nil && in.DocumentsHash == "" && in.HistoryHash == "" && in.EmailHash == "" && in.InterviewHash == "" && in.InterviewID == ""
}

func (s *Store) lockRequirements(ctx context.Context, tx *sql.Tx) error {
	if s.dialect != DialectPostgres {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `LOCK TABLE "Job" IN SHARE ROW EXCLUSIVE MODE NOWAIT`); err != nil {
		return emailLockError(err)
	}
	if _, err := tx.ExecContext(ctx, `LOCK TABLE "Setting" IN SHARE MODE NOWAIT`); err != nil {
		return emailLockError(err)
	}
	return emailLockError(lockDocumentSource(ctx, tx, s, DocumentExecution{}))
}

var remotePosting = regexp.MustCompile(`(?i)\b(remote|home ?office)\b`)

// Always compare against the live scoring profile, including for sent applications.
func (s *Store) requirementSource(ctx context.Context, tx *sql.Tx, scope domain.DocumentJobScope) (ScoreSource, string, error) {
	var source ScoreSource
	var previous jsonColumn
	var mode string
	var generator sql.NullString
	var busy bool
	p := &source.Posting
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT COALESCE(NULLIF(role,''),title),company,location,mode,salary,"postingText","match","matchedWith",
 EXISTS(SELECT 1 FROM "Job" WHERE type='check-requirements' AND ("applicationId"=? OR "key"=?) AND id<>? AND status IN ('QUEUED','RUNNING'))
 FROM "Application" WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false`),
		scope.ApplicationID, "check-requirements:"+scope.ApplicationID, scope.JobID, scope.ApplicationID, scope.ProfileID).Scan(&p.Title, &p.Company, &p.Place, &mode, &p.Salary, &p.Description, &previous, &generator, &busy)
	if err != nil {
		return source, "", notFoundOrWrap("requirements", err)
	}
	if busy || strings.TrimSpace(p.Description) == "" {
		return source, "", ErrConflict
	}
	if remotePosting.MatchString(mode + " " + p.Place) {
		remote := true
		p.Remote = &remote
	}
	if err := s.loadScoringProfile(ctx, tx, scope.ProfileID, &source); err != nil {
		return source, "", err
	}
	settings, err := unitSettings(ctx, tx)
	if err != nil {
		return source, "", err
	}
	hash, err := scoreHash([]any{source, previous.Raw, generator, mode, settings})
	source.requirementSettings = settings
	return source, hash, err
}

// Use the same settings checked by the transaction, even if a saved
// provider is edited between the worker claim and its reservation.
func (e DocumentExecution) RequirementSettings() map[string]string {
	values := make(map[string]string)
	for key, value := range e.Scoring.requirementSettings {
		values[key] = value
	}
	return values
}

func requirementMatch(rows []RequirementAnswer) (json.RawMessage, error) {
	if len(rows) == 0 || len(rows) > 100 {
		return nil, ErrValidation
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		item := map[string]any{"requirement": r.Text, "result": "gap", "skill": nil, "experienceIds": []string{}, "note": nil, "mustHave": r.MustHave, "addable": nil}
		if r.Covered {
			if r.Evidence != nil && !validBasicText(*r.Evidence, 120) {
				return nil, ErrValidation
			}
			item["result"], item["note"] = "covered", r.Evidence
		} else if r.Skill != nil {
			if !validBasicText(*r.Skill, 60) || strings.ContainsAny(*r.Skill, "\r\n") {
				return nil, ErrValidation
			}
			item["addable"] = r.Skill
		}
		items = append(items, item)
	}
	raw, err := json.Marshal(map[string]any{"items": items})
	if err != nil || len(raw) > 524288 || len(projectMatch(string(raw))) != len(rows) {
		return nil, ErrValidation
	}
	return raw, nil
}

func (s *Store) completeRequirements(ctx context.Context, tx *sql.Tx, e DocumentExecution, current checkedDocument, answer DocumentAnswer, now time.Time) error {
	if answer.PromptVersion != "score-posting@3" {
		return ErrValidation
	}
	raw, err := requirementMatch(answer.Requirements)
	if err != nil {
		return err
	}
	if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET "match"=`+s.jsonPlaceholder()+`,"matchedWith"=?,"updatedAt"=? WHERE id=? AND "profileId"=?`), string(raw), answer.PromptVersion, timestampArg(s.dialect, nextEntryRevision(now, current.appRevision)), e.Scope.ApplicationID, e.Scope.ProfileID)); err != nil {
		return err
	}
	return s.commitDocumentAttempt(ctx, tx, e, raw, now)
}
