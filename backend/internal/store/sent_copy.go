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
func (s *Store) sentCopyEdit(ctx context.Context, token, profile, app, key string, edit *domain.DraftSectionAddition, now time.Time, format ProfileUnitFormatter, op domain.SectionOperation, layout *sentLayout) (domain.DraftSectionChoices, bool, error) {
	var out domain.DraftSectionChoices
	var replay bool
	var locks transactionLocks
	var binding, operation string
	action := op.SentAction()
	custom := action == domain.CreateSection || action == domain.AddCustomItem
	if action == "" && layout == nil {
		return out, false, ErrValidation
	}
	if edit != nil {
		if !edit.Confirm || edit.UseProfile || action != domain.EditEntry && edit.SkillsRevision != "" ||
			action != domain.SyncProfile && action != domain.EntrySkills && action != domain.EditEntry && edit.Selection != nil ||
			op == domain.SentHeader && (edit.Header == nil || !validDraftHeader(*edit.Header)) ||
			(edit.Custom != nil) != custom ||
			custom && !validDraftCustomSection(*edit.Custom, edit.Section, action) ||
			!custom && op != domain.SentHeader && !validEntryRequest(edit, action) {
			return out, false, ErrValidation
		}
		var err error
		binding, operation, err = writeReceipt(token, profile, app, key, string(op), *edit)
		if err != nil {
			return out, false, err
		}
		locks = s.lockSectionAddition
	} else if layout != nil && layout.edit != nil {
		var err error
		binding, operation, err = writeReceipt(token, profile, app, key, string(op), *layout.edit)
		if err != nil {
			return out, false, err
		}
		locks = s.lockSectionAddition
	}
	write := locks != nil
	err := s.applicationTransactionWithLocks(ctx, locks, func(tx *sql.Tx) error {
		replay = false
		out = domain.DraftSectionChoices{ApplicationID: app, ProfileID: profile, Choices: []domain.DraftSectionChoice{}}
		w := documentWrite{s: s, ctx: ctx, tx: tx, now: now, sentCopy: true}
		r := &w.request
		r.ProfileID, r.ApplicationID, r.Kind = profile, app, domain.DocumentKindResume
		lock := ""
		if write {
			if s.dialect == DialectPostgres {
				lock = " FOR UPDATE OF a,d"
			} else if _, err := w.exec(`UPDATE "Application" SET id=id WHERE id=? AND "profileId"=?`, app, profile); err != nil {
				return err
			}
		}
		var head sql.NullString
		var sent timestamp
		var follow sql.NullBool
		var doc DocumentRenderContext
		err := w.row(`SELECT a."updatedAt",a."sentAt",a.language,a.sections,a.frozen,a."followThemeLayout",d.id,d."updatedAt",d.units,d.trimmed,d."writtenWith",
			(SELECT id FROM "DocumentVersion" WHERE "documentId"=d.id ORDER BY "createdAt" DESC,id DESC LIMIT 1)
			FROM "Application" a JOIN "Document" d ON a.id=d."applicationId"
			WHERE a.id=? AND a."profileId"=? AND a."sentAt" IS NOT NULL AND a."archivedAt" IS NULL
			AND a."awaitingReview"=false AND d.kind='RESUME'`+lock, app, profile).
			Scan(&w.appRevision, &sent, &doc.Language, &w.sections, &w.frozen, &follow, &r.DocumentID, &w.docRevision, &w.rawUnits, &w.rawTrimmed, &w.generator, &head)
		if err != nil {
			return notFoundOrWrap("sent résumé", err)
		}
		if err := s.requireActiveToken(ctx, tx, token, now, write); err != nil {
			return err
		}
		if write {
			replay, err = s.bindMobileReceipt(ctx, tx, token, binding, operation, app, now)
			if err != nil || replay {
				return err
			}
		}
		if len(w.frozen.Raw)+len(w.rawUnits.Raw)+len(w.rawTrimmed.Raw) > 16<<20 {
			return ErrConflict
		}
		theme, valid := doc.Layout.applyFrozen(w.frozen.Raw, r.Kind)
		if !valid {
			return ErrConflict
		}
		if op == domain.SentSync || layout != nil {
			// Compare printed details using only this application's layout.
			doc.today = now
			if theme != nil {
				doc.Layout.Theme = *theme
			}
			if !follow.Valid {
				follow.Bool = doc.Layout.Theme.KeepsLayout
			}
			doc.FollowThemeLayout = &follow.Bool
			doc.Layout.Sections = defaultSnapshotSectionLayout()
			if w.sections.Valid && !snapshotRawNull(w.sections.Raw) {
				doc.Layout.Sections, valid = validSnapshotSectionLayoutJSON(w.sections.Raw)
				if !valid {
					return ErrConflict
				}
			}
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
		scope := []any{op, app, profile, r.DocumentID, sent.Time, doc.Language, w.sections.Raw}
		if op == domain.SentSync || layout != nil {
			scope = append(scope, follow)
		}
		if custom || layout != nil {
			scope = append(scope, w.appRevision.Time, w.docRevision.Time, head, w.rawUnits.Raw, w.rawTrimmed.Raw, w.generator, w.frozen.Raw)
		}
		raw, err := json.Marshal(scope)
		if err != nil {
			return err
		}
		revision := auth.HashToken(string(raw))
		if layout != nil {
			return layout.apply(&w, &doc, revision)
		}
		if custom {
			out.Revision = revision
			return w.customSectionEdit(&doc, action, edit, &out)
		}
		if op == domain.SentHeader {
			return w.draftHeader(doc.Profile, revision, head, edit, &out)
		}
		state := sectionState{draft: &doc}
		if action == domain.EntrySkills || edit != nil && edit.SkillsRevision != "" {
			// Never materialize a live profile layout on a sent résumé.
			state.layout, valid = validSnapshotSectionLayoutJSON(w.sections.Raw)
			if !valid {
				return ErrConflict
			}
			if action == domain.EditEntry {
				// Rebuild the separate skill preview's original namespace.
				scope[0] = domain.SentEntrySkills
				raw, err := json.Marshal(scope)
				if err != nil {
					return err
				}
				state.skillsScope = auth.HashToken(string(raw))
			}
		}
		return w.draftEntry(state, revision, head, format, action, edit, &out)
	})
	return out, replay, err
}
