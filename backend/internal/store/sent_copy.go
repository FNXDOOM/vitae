package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// The saved copy is authoritative. Only explicit transfers consult the live
// profile, and never as a fallback for an incomplete delivery snapshot.
func (s *Store) sentCopyEdit(ctx context.Context, token, profile, app, key string, edit *domain.DraftSectionAddition, now time.Time, format ProfileUnitFormatter, op domain.SectionOperation) (domain.DraftSectionChoices, bool, error) {
	var out domain.DraftSectionChoices
	var replay bool
	var locks transactionLocks
	var binding, operation string
	action := op.SentAction()
	if action == "" {
		return out, false, ErrValidation
	}
	if edit != nil {
		if !edit.Confirm || edit.UseProfile || edit.SkillsRevision != "" || edit.Selection != nil ||
			op == domain.SentHeader && (edit.Header == nil || !validDraftHeader(*edit.Header)) ||
			op != domain.SentHeader && !validEntryRequest(edit, action) {
			return out, false, ErrValidation
		}
		var err error
		binding, operation, err = writeReceipt(token, profile, app, key, string(op), *edit)
		if err != nil {
			return out, false, err
		}
		locks = s.lockSectionAddition
	}
	err := s.applicationTransactionWithLocks(ctx, locks, func(tx *sql.Tx) error {
		replay = false
		out = domain.DraftSectionChoices{ApplicationID: app, ProfileID: profile, Choices: []domain.DraftSectionChoice{}}
		w := documentWrite{s: s, ctx: ctx, tx: tx, now: now, sentCopy: true}
		r := &w.request
		r.ProfileID, r.ApplicationID, r.Kind = profile, app, domain.DocumentKindResume
		lock := ""
		if edit != nil {
			if s.dialect == DialectPostgres {
				lock = " FOR UPDATE OF a,d"
			} else if _, err := w.exec(`UPDATE "Application" SET id=id WHERE id=? AND "profileId"=?`, app, profile); err != nil {
				return err
			}
		}
		var head sql.NullString
		var sent timestamp
		var doc DocumentRenderContext
		err := w.row(`SELECT a."updatedAt",a."sentAt",a.language,a.sections,a.frozen,d.id,d."updatedAt",d.units,d.trimmed,d."writtenWith",
			(SELECT id FROM "DocumentVersion" WHERE "documentId"=d.id ORDER BY "createdAt" DESC,id DESC LIMIT 1)
			FROM "Application" a JOIN "Document" d ON a.id=d."applicationId"
			WHERE a.id=? AND a."profileId"=? AND a."sentAt" IS NOT NULL AND a."archivedAt" IS NULL
			AND a."awaitingReview"=false AND d.kind='RESUME'`+lock, app, profile).
			Scan(&w.appRevision, &sent, &doc.Language, &w.sections, &w.frozen, &r.DocumentID, &w.docRevision, &w.rawUnits, &w.rawTrimmed, &w.generator, &head)
		if err != nil {
			return notFoundOrWrap("sent résumé", err)
		}
		if err := s.requireActiveToken(ctx, tx, token, now, edit != nil); err != nil {
			return err
		}
		if edit != nil {
			replay, err = s.bindMobileReceipt(ctx, tx, token, binding, operation, app, now)
			if err != nil || replay {
				return err
			}
		}
		if len(w.frozen.Raw)+len(w.rawUnits.Raw)+len(w.rawTrimmed.Raw) > 16<<20 {
			return ErrConflict
		}
		snapshot, valid := validSnapshotCopyJSON(w.frozen.Raw)
		if !valid || snapshot.object["themes"] == nil || snapshot.object["paper"] == nil || snapshot.object["dateFormat"] == nil {
			return ErrConflict
		}
		copy := currentCopy(w.frozen)
		if !copy.Own || copy.Profile == nil {
			return ErrConflict
		}
		doc.Profile = *copy.Profile
		doc.Units = domain.ParseDocumentUnits(w.rawUnits.Raw)
		doc.Trimmed = domain.ParseTrimmedEntries(w.rawTrimmed.Raw)
		if !knownDocumentData(w.rawUnits.Raw, doc.Units, w.rawTrimmed, doc.Trimmed) {
			return ErrConflict
		}
		if head.Valid {
			r.ExpectedLatestVersionID = &head.String
		}
		r.ExpectedApplicationRevision, r.ExpectedDocumentRevision = w.appRevision.Time, w.docRevision.Time
		raw, err := json.Marshal([]any{op, app, profile, r.DocumentID, sent.Time, doc.Language, w.sections.Raw})
		if err != nil {
			return err
		}
		revision := auth.HashToken(string(raw))
		if op == domain.SentHeader {
			return w.draftHeader(doc.Profile, revision, head, edit, &out)
		}
		return w.draftEntry(sectionState{draft: &doc}, revision, head, format, action, edit, &out)
	})
	return out, replay, err
}
