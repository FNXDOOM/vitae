package store

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const (
	DocumentRefineSet DocumentOperation   = "refineSet"
	DocumentSetScope  domain.DocumentKind = "DOCUMENT_SET"
	setReplyPrefix                        = "chat_set_"
)

type DocumentSet map[domain.DocumentKind]DocumentOriginal

func (docs DocumentSet) valid() bool {
	if len(docs) < 2 || len(docs) > 3 {
		return false
	}
	seen := map[string]bool{}
	for kind, doc := range docs {
		stamp, err := domain.ParseDocumentRevision(doc.Revision)
		if err != nil || stamp.Nanosecond()%int(time.Millisecond) != 0 || !validStoredID(doc.ID, 100) || seen[doc.ID] {
			return false
		}
		switch kind {
		case domain.DocumentKindResume, domain.DocumentKindCoverLetter, domain.DocumentKindEmail:
			seen[doc.ID] = true
		default:
			return false
		}
	}
	return true
}

func (i documentJobInput) validDocumentSet() bool {
	return i.MobileScope.Kind == DocumentSetScope && i.MobileScope.Original == nil && i.Kind == "" && i.Mode == "change" &&
		i.Target == nil && i.Viewing == "" && i.Originals.valid() && i.DocumentsHash != "" && i.HistoryHash != "" &&
		validStoredID(i.MessageID, 100) && documentTrim(i.Request) != "" && utf16Units(i.Request) <= 2000 && !containsNUL(i.Request)
}

func (s *Store) WithDocumentSetRefinement() *Store {
	scoped := *s
	scoped.documentSetRefinement = s.emailRefinement
	return &scoped
}

func documentSetJob(id string) bool {
	return strings.HasPrefix(id, "job_set_") || strings.HasPrefix(id, "job_web_set_")
}

func (s *Store) lockDocumentSet(ctx context.Context, tx *sql.Tx) error {
	if err := s.lockEmailWriters(ctx, tx); err != nil {
		return err
	}
	if s.dialect == DialectPostgres {
		_, err := tx.ExecContext(ctx, `LOCK TABLE "Document","DocumentVersion","ChatMessage" IN SHARE ROW EXCLUSIVE MODE NOWAIT`)
		if err != nil {
			return emailLockError(err)
		}
	}
	return nil
}

// Only the digest and the approved identifiers and revisions go in Job.input.
// Keep the claim snapshot private to the store, including the recipient,
// verification metadata and omitted parts.
type setDraft struct {
	Kind           domain.DocumentKind
	ID, Head       string
	Revision       time.Time
	Units, Trimmed jsonColumn
	Generator      *string
}

func (s *Store) documentSetInputs(ctx context.Context, tx *sql.Tx, scope domain.DocumentJobScope, originals DocumentSet) ([]setDraft, string, error) {
	if !s.documentSetRefinement || scope.Kind != DocumentSetScope || !originals.valid() {
		return nil, "", ErrConflict
	}
	if err := s.checkEmailDraft(ctx, tx, scope); err != nil {
		return nil, "", err
	}
	var drafts []setDraft
	total := 0
	for _, kind := range []domain.DocumentKind{domain.DocumentKindResume, domain.DocumentKindCoverLetter, domain.DocumentKindEmail} {
		original, ok := originals[kind]
		if !ok {
			continue
		}
		d := setDraft{Kind: kind, ID: original.ID}
		var revision timestamp
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT d."updatedAt",d.units,d.trimmed,d."writtenWith",
			COALESCE((SELECT id FROM "DocumentVersion" WHERE "documentId"=d.id ORDER BY "createdAt" DESC,id DESC LIMIT 1),'')
			FROM "Document" d WHERE d."applicationId"=? AND d.id=? AND d.kind=?`), scope.ApplicationID, d.ID, kind).
			Scan(&revision, &d.Units, &d.Trimmed, &d.Generator, &d.Head)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", ErrConflict
		}
		if err != nil {
			return nil, "", err
		}
		d.Revision = revision.Time.UTC()
		stamp, _ := domain.ParseDocumentRevision(original.Revision)
		total += len(d.Units.Raw) + len(d.Trimmed.Raw)
		if total > 4<<20 || d.Revision.UnixMilli() != stamp.UnixMilli() {
			return nil, "", ErrConflict
		}
		units := domain.ParseDocumentUnits(d.Units.Raw)
		if !knownDocumentData(d.Units.Raw, units, d.Trimmed, domain.ParseTrimmedEntries(d.Trimmed.Raw)) ||
			kind == domain.DocumentKindEmail && (!editableEmail(units) || !validEmailTrimmed(d.Trimmed)) {
			return nil, "", ErrConflict
		}
		eligible := false
		for _, u := range units {
			if setUnit(kind, u.ID) {
				eligible = true
				break
			}
		}
		if !eligible {
			return nil, "", ErrConflict
		}
		drafts = append(drafts, d)
	}
	hash, err := domain.CanonicalMobileJSONHash(drafts)
	return drafts, hash, err
}

// Use the same allowlist at the prompt, save and undo boundaries.
func setUnit(kind domain.DocumentKind, id string) bool {
	if !EditableRefinementUnit(id) {
		return false
	}
	switch kind {
	case domain.DocumentKindCoverLetter:
		return strings.HasPrefix(id, "paragraph:")
	case domain.DocumentKindEmail:
		return emailPart(id)
	case domain.DocumentKindResume:
		return true
	}
	return false
}

// Keep verification metadata local for strict evidence checks.
func (e DocumentExecution) SetWording() (map[domain.DocumentKind][]domain.DocumentUnit, error) {
	if e.Operation != DocumentRefineSet || e.Changed || len(e.drafts) < 2 {
		return nil, ErrConflict
	}
	result := make(map[domain.DocumentKind][]domain.DocumentUnit)
	for _, d := range e.drafts {
		for _, unit := range rewriteUnits(d.Units.Raw) {
			if !setUnit(d.Kind, unit.ID) {
				continue
			}
			result[d.Kind] = append(result[d.Kind], unit)
		}
	}
	return result, nil
}

func (s *Store) completeDocumentSet(ctx context.Context, tx *sql.Tx, e DocumentExecution, source checkedDocument, answer DocumentAnswer, now time.Time, result *DocumentOutcome) error {
	if documentTrim(answer.Reply) == "" || len(answer.Reply) > 64<<10 || containsNUL(answer.Reply) || len(answer.Edits) > 500 ||
		len(answer.Units) > 0 || len(answer.Trimmed) > 0 || answer.ThemeID != "" || !strings.HasPrefix(answer.PromptVersion, "refine-chat@") {
		return ErrValidation
	}
	if answer.Tone == e.Tone {
		answer.Tone = ""
	}
	if _, ok := e.Originals[domain.DocumentKindCoverLetter]; answer.Tone != "" && (!ok || !validDocumentTone(answer.Tone)) {
		return ErrValidation
	}
	changes := map[domain.DocumentKind]map[string]DocumentEdit{}
	for _, edit := range answer.Edits {
		if _, ok := e.Originals[edit.Document]; !ok || !setUnit(edit.Document, edit.UnitID) {
			return ErrValidation
		}
		edit.Text = documentTrim(edit.Text)
		if edit.Text == "" || edit.Text == edit.PreviousText {
			continue
		}
		if !validBasicText(edit.Text, 10000) && edit.Document != domain.DocumentKindEmail ||
			edit.Document == domain.DocumentKindEmail && !validEmailEdit(edit.UnitID, edit.Text) {
			return ErrValidation
		}
		if changes[edit.Document] == nil {
			changes[edit.Document] = map[string]DocumentEdit{}
		}
		if _, ok := changes[edit.Document][edit.UnitID]; ok {
			return ErrValidation
		}
		changes[edit.Document][edit.UnitID] = edit
	}
	// A tone change must belong to an undoable letter edit.
	if len(changes[domain.DocumentKindCoverLetter]) == 0 {
		answer.Tone = ""
	}
	refs := []refinedReference{}
	var saved []savedChatEdit
	var writes []*documentWrite
	clock := now.Truncate(time.Millisecond)
	for _, d := range source.drafts {
		edits := changes[d.Kind]
		if len(edits) == 0 {
			continue
		}
		w := &documentWrite{s: s, tx: tx, ctx: ctx, now: now, appRevision: timestamp{source.appRevision}, docRevision: timestamp{d.Revision}, generator: d.Generator,
			request: domain.DocumentChangeRequest{DocumentID: d.ID, Kind: d.Kind, ApplicationID: e.Scope.ApplicationID, ProfileID: e.ProfileID},
			units:   rewriteUnits(d.Units.Raw), trimmed: domain.ParseTrimmedEntries(d.Trimmed.Raw)}
		if d.Head != "" {
			w.request.ExpectedLatestVersionID = &d.Head
		}
		if d.Kind == domain.DocumentKindResume && source.sections.Valid && !snapshotRawNull(source.sections.Raw) {
			var ok bool
			w.layout, ok = validSnapshotSectionLayoutJSON(source.sections.Raw)
			if !ok {
				return ErrConflict
			}
		}
		if err := w.readLatest(); err != nil {
			return err
		}
		if !reflect.DeepEqual(w.units, w.latestUnits) {
			if err := w.save(domain.VersionCauseByHand, baselineDetail, w.state()); err != nil {
				return err
			}
		}
		for i := range w.units {
			unit := &w.units[i]
			edit, ok := edits[unit.ID]
			if !ok {
				continue
			}
			if unit.Text != edit.PreviousText {
				return ErrConflict
			}
			saved = append(saved, applyRefinementEdit(unit, edit))
			refs = append(refs, refinedReference{Document: d.Kind, UnitID: unit.ID})
			delete(edits, unit.ID)
		}
		if len(edits) > 0 {
			return ErrConflict
		}
		if w.versionTime.After(clock) {
			clock = w.versionTime
		}
		writes = append(writes, w)
	}
	for _, w := range writes {
		w.versionTime = clock
		w.generator = &answer.PromptVersion
		if err := w.finish(domain.VersionCauseRefined, e.Request, w.state(), true, false); err != nil {
			return err
		}
	}
	if answer.Tone != "" {
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET tone=?,"updatedAt"=? WHERE id=? AND tone=?`), answer.Tone, timestampArg(s.dialect, nextEntryRevision(now, source.appRevision)), e.Scope.ApplicationID, e.Tone)); err != nil {
			return err
		}
	}
	return s.saveRefinementReply(ctx, tx, e, answer, now, result, refs, saved, e.Tone)
}
