package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// The job records a digest, not a second copy of the draft. Once either
// version is gone or edited, undo must no longer be available.
type emailRewriteResult struct {
	ApplicationID  string  `json:"applicationId"`
	UndoBinding    string  `json:"undoBinding"`
	PriorGenerator *string `json:"priorGenerator"`
}

type emailPair struct {
	head, previous, document, generator, revision string
	before, after                                 []domain.DocumentUnit
}

func (p emailPair) binding(job string, prior *string) (string, error) {
	return domain.CanonicalMobileJSONHash([]any{job, p.document, p.revision, p.head, p.previous, p.before, p.after, prior, p.generator})
}

func (w *documentWrite) emailVersionPair() (emailPair, error) {
	r := w.request
	p := emailPair{document: r.DocumentID}
	var current, head, previous, trimmed jsonColumn
	var revision timestamp
	err := w.row(`SELECT d.units,d.trimmed,d."updatedAt",COALESCE(d."writtenWith",''),h.id,h.units,b.id,b.units
		FROM "Document" d JOIN "DocumentVersion" h ON h."documentId"=d.id
		JOIN "DocumentVersion" b ON b."documentId"=d.id
		WHERE d.id=? AND d."applicationId"=? AND d.kind='EMAIL'
		AND h.id=(SELECT id FROM "DocumentVersion" WHERE "documentId"=d.id ORDER BY "createdAt" DESC,id DESC LIMIT 1)
		AND b.id=(SELECT id FROM "DocumentVersion" WHERE "documentId"=d.id ORDER BY "createdAt" DESC,id DESC LIMIT 1 OFFSET 1)
		AND h.cause='WRITTEN' AND h."writtenWith"=d."writtenWith" AND h."createdAt">b."createdAt"`, r.DocumentID, r.ApplicationID).
		Scan(&current, &trimmed, &revision, &p.generator, &p.head, &head, &p.previous, &previous)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrConflict
	}
	if err != nil {
		return p, err
	}
	p.revision = documentRevisionUTC(revision.Time)
	p.after, p.before = rewriteUnits(head.Raw), rewriteUnits(previous.Raw)
	if !validEmailTrimmed(trimmed) || !editableEmail(p.after) || !editableEmail(p.before) || !reflect.DeepEqual(p.after, rewriteUnits(current.Raw)) {
		return p, ErrConflict
	}
	return p, nil
}

type emailUndo struct {
	job       string
	previous  []domain.DocumentUnit
	generator *string
}

func (w *documentWrite) emailUndoCandidate(token string) (emailUndo, error) {
	r := w.request
	var undo emailUndo
	if !w.s.emailWriting || !w.s.acceptsDocumentOwner(token) || r.Kind != domain.DocumentKindEmail {
		return undo, ErrConflict
	}
	// The editor and the write must agree even for legacy jobs without an
	// attempt record. Recheck inside the mutation's locked transaction.
	if err := w.s.checkDraftWriters(w.ctx, w.tx, r.ApplicationID); err != nil {
		return undo, err
	}
	scope := domain.DocumentJobScope{TokenID: token, ProfileID: r.ProfileID, ApplicationID: r.ApplicationID, Kind: r.Kind}
	if err := w.s.checkEmailDraft(w.ctx, w.tx, scope); err != nil {
		return undo, err
	}
	var raw, result jsonColumn
	var receipt string
	err := w.row(`SELECT j.id,j.input,j.result,m.operation FROM "Job" j
		JOIN "GoJobExecution" g ON g."jobId"=j.id
		JOIN "MobileRequest" m ON m."resourceId"=j.id AND m."tokenId"=?
		JOIN "MobileRegenerationAttempt" a ON a."jobId"=j.id AND a."applicationId"=j."applicationId"
		WHERE j."applicationId"=? AND j."key"=? AND j.type='write-email' AND j.status='DONE' AND j.error IS NULL
		AND a.kind='DOCUMENT_AI' AND a."unitId"='application' AND a."supersededAt" IS NULL
		AND a."providerStarted"=true AND a."attemptRevision">0 AND a.phase='SUCCEEDED'`, token, r.ApplicationID, "email:"+r.ApplicationID).Scan(&scope.JobID, &raw, &result, &receipt)
	if errors.Is(err, sql.ErrNoRows) {
		return undo, ErrConflict
	}
	if err != nil {
		return undo, err
	}
	var input documentJobInput
	var saved emailRewriteResult
	if !emailJob(scope.JobID) || !matchesDocumentJob(raw.Raw, scope) || json.Unmarshal(raw.Raw, &input) != nil ||
		input.ApplicationID != r.ApplicationID || input.Source.ProfileID != r.ProfileID || input.Kind != r.Kind || input.EmailHash == "" ||
		input.Target != nil || input.Request != "" || input.Mode != "" || input.MessageID != "" || input.Viewing != "" ||
		input.WebBinding != w.s.webDocumentBinding(token, scope.JobID) || input.MobileScope.Original == nil || input.MobileScope.Original.ID != r.DocumentID ||
		json.Unmarshal(result.Raw, &saved) != nil || saved.ApplicationID != r.ApplicationID || saved.UndoBinding == "" {
		return undo, ErrConflict
	}
	request := DocumentStartRequest{Scope: scope, Operation: string(DocumentWriteEmail), ExpectedRevision: input.MobileScope.ExpectedRevision, Original: input.MobileScope.Original}
	if !request.matchesReceipt(receipt) {
		return undo, ErrConflict
	}
	pair, err := w.emailVersionPair()
	if err != nil {
		return undo, err
	}
	digest, err := pair.binding(scope.JobID, saved.PriorGenerator)
	if err != nil {
		return undo, err
	}
	if digest != saved.UndoBinding {
		return undo, ErrConflict
	}
	return emailUndo{job: scope.JobID, previous: pair.before, generator: saved.PriorGenerator}, nil
}

func (w *documentWrite) undoEmailRewrite(token string) error {
	candidate, err := w.emailUndoCandidate(token)
	if err != nil {
		return err
	}
	if candidate.job != w.request.Change.JobID {
		return ErrConflict
	}
	w.units = candidate.previous
	w.generator, w.updateWrittenWith = candidate.generator, true
	return w.finish(domain.VersionCauseUndone, "", w.state(), true, false)
}
