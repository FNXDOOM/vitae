package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type ProfileUnitFormatter func(json.RawMessage, string) ([]domain.DocumentUnit, error)

func (s *Store) lockSectionAddition(ctx context.Context, tx *sql.Tx) error {
	if s.dialect != DialectPostgres {
		return nil
	}
	if err := s.lockDraftLayout(ctx, tx); err != nil {
		return err
	}
	if err := lockDocumentSource(ctx, tx, s, DocumentExecution{}); err != nil {
		return emailLockError(err)
	}
	_, err := tx.ExecContext(ctx, `LOCK TABLE "DocumentVersion" IN SHARE ROW EXCLUSIVE MODE NOWAIT`)
	return emailLockError(err)
}

// Preview and save derive the same choices. Entry transfers also show the
// selected wording and details so the user can review what will be copied.
func (s *Store) DraftSectionAdditions(ctx context.Context, token, profile, app, key string, edit *domain.DraftSectionAddition, now time.Time, format ProfileUnitFormatter, op domain.SectionOperation) (domain.DraftSectionChoices, bool, error) {
	if op == domain.SentHeader || op == domain.SentEntry {
		return s.sentCopyEdit(ctx, token, profile, app, key, edit, now, format, op)
	}
	var result domain.DraftSectionChoices
	custom := op == domain.CreateSection || op == domain.AddCustomItem
	entry := op == domain.EntrySkills || op == domain.SyncProfile || op == domain.EditEntry || op == domain.AddEntry || op == domain.PullEntry || op == domain.PushEntry
	header := op == domain.EditHeader
	if !custom && !entry && !header && op != domain.ImportSection {
		return result, false, ErrValidation
	}
	var replay bool
	var locks transactionLocks
	var binding, operation string
	if edit != nil {
		if !edit.Confirm || (edit.Custom != nil) != custom {
			return result, false, ErrValidation
		}
		if header {
			if edit.UseProfile == (edit.Header != nil) || edit.Header != nil && !validDraftHeader(*edit.Header) {
				return result, false, ErrValidation
			}
		} else if entry {
			if !validEntryRequest(edit, op) {
				return result, false, ErrValidation
			}
		} else if custom {
			if !validDraftCustomSection(*edit.Custom, edit.Section, op) {
				return result, false, ErrValidation
			}
		} else if edit.Section == "" || snapshotSchemaLength(edit.Section) > 100 {
			return result, false, ErrValidation
		}
		var err error
		binding, operation, err = writeReceipt(token, profile, app, key, string(op), *edit)
		if err != nil {
			return result, false, err
		}
		locks = s.lockSectionAddition
	}
	err := s.applicationTransactionWithLocks(ctx, locks, func(tx *sql.Tx) error {
		replay = false
		result = domain.DraftSectionChoices{ProfileID: profile, ApplicationID: app, Choices: []domain.DraftSectionChoice{}}
		appearance, _, _, err := s.draftAppearanceTx(ctx, tx, token, profile, app, now, edit != nil)
		if err != nil {
			return err
		}
		if !appearance.Resume {
			return ErrNotFound
		}
		if edit != nil {
			replay, err = s.bindMobileReceipt(ctx, tx, token, binding, operation, app, now)
			if err != nil || replay {
				return err
			}
		}
		state, layout, err := s.draftSectionState(ctx, tx, appearance, now, edit != nil)
		if err != nil {
			return err
		}
		w := documentWrite{ctx: ctx, tx: tx, s: s, now: now}
		r := &w.request
		r.ProfileID, r.ApplicationID, r.Kind = profile, app, domain.DocumentKindResume
		var head sql.NullString
		err = w.row(`SELECT a."updatedAt",a.sections,a.frozen,d.id,d."updatedAt",d.units,d.trimmed,d."writtenWith",
 (SELECT id FROM "DocumentVersion" WHERE "documentId"=d.id ORDER BY "createdAt" DESC,id DESC LIMIT 1)
 FROM "Document" d JOIN "Application" a ON d."applicationId"=a.id WHERE a.id=? AND a."profileId"=? AND d.kind='RESUME'`, app, profile).
			Scan(&w.appRevision, &w.sections, &w.frozen, &r.DocumentID, &w.docRevision, &w.rawUnits, &w.rawTrimmed, &w.generator, &head)
		if err != nil {
			return err
		}
		if op == domain.ImportSection && w.frozen.Valid && !snapshotRawNull(w.frozen.Raw) {
			if edit != nil {
				return ErrConflict
			}
			result.Revision = layout.Revision
			return nil
		}
		if head.Valid {
			r.ExpectedLatestVersionID = &head.String
		}
		r.ExpectedApplicationRevision, r.ExpectedDocumentRevision = w.appRevision.Time, w.docRevision.Time
		doc := state.draft
		raw, err := json.Marshal(doc.Profile)
		if err != nil {
			return err
		}
		if len(raw)+len(w.rawUnits.Raw)+len(w.rawTrimmed.Raw) > 16<<20 {
			return ErrConflict
		}
		if header {
			return w.draftHeader(doc.Profile, layout.Revision, head, edit, &result)
		}
		if entry {
			return w.draftEntry(state, layout.Revision, head, format, op, edit, &result)
		}
		if custom {
			source, err := json.Marshal([]any{layout.Revision, doc.Language, raw, head, w.rawUnits.Raw, w.rawTrimmed.Raw, w.generator, w.frozen.Raw})
			if err != nil {
				return err
			}
			prefix := "draft-custom:"
			if op == domain.AddCustomItem {
				prefix = "draft-item:"
				result.Choices, err = customItemChoices(doc)
				if err != nil {
					return err
				}
			}
			result.Revision = auth.HashToken(prefix + string(source))
			if edit == nil {
				return nil
			}
			if edit.Revision != result.Revision {
				return ErrConflict
			}
			if err := w.checkRevision(); err != nil {
				return err
			}
			if op == domain.AddCustomItem && !slices.ContainsFunc(result.Choices, func(c domain.DraftSectionChoice) bool { return c.Key == edit.Section && c.Format == edit.Custom.Format }) {
				return ErrConflict
			}
			if err := w.writeCustomItem(doc.Profile, *edit.Custom, edit.Section); err != nil {
				return err
			}
			if op == domain.CreateSection {
				return nil
			}
			return w.showSection(state, edit.Section)
		}
		units, err := format(raw, doc.Language)
		if err != nil {
			return err
		}
		source, err := json.Marshal([]any{layout.Revision, doc.Language, raw, head, w.rawUnits.Raw, w.rawTrimmed.Raw, w.generator, units})
		if err != nil {
			return err
		}
		result.Revision = auth.HashToken("section-add:" + string(source))
		groups, err := state.addableGroups(units, &result)
		if err != nil || edit == nil {
			return err
		}
		if edit.Revision != result.Revision {
			return ErrConflict
		}
		if !slices.ContainsFunc(result.Choices, func(c domain.DraftSectionChoice) bool { return c.Key == edit.Section }) {
			return ErrConflict
		}
		if err := w.checkRevision(); err != nil {
			return err
		}
		if err := s.checkDraftWriters(ctx, tx, app); err != nil {
			return err
		}
		if err := w.addProfileUnits(groups[edit.Section]); err != nil {
			return err
		}
		return w.showSection(state, edit.Section)
	})
	return result, replay && err == nil, err
}

func (w *documentWrite) showSection(state sectionState, key string) error {
	if !slices.Contains(state.layout.Off, key) && key != "references" {
		return nil
	}
	// Only materialize the inherited layout if this addition changes it.
	if state.raw["order"] == nil {
		state.raw["order"] = json.RawMessage(`[]`)
	}
	off := []string{}
	for _, k := range state.layout.Off {
		if k != key {
			off = append(off, k)
		}
	}
	state.raw["off"], _ = json.Marshal(off)
	if key == "references" {
		state.raw["withReferences"] = json.RawMessage(`true`)
	}
	encoded, err := json.Marshal(state.raw)
	if err != nil {
		return err
	}
	if _, ok := validSnapshotSectionLayoutJSON(encoded); !ok {
		return ErrConflict
	}
	return oneRow(w.exec(`UPDATE "Application" SET sections=`+w.s.jsonPlaceholder()+`,"updatedAt"=? WHERE id=? AND "profileId"=?`, string(encoded), timestampArg(w.s.dialect, nextEntryRevision(w.now, w.appRevision.Time)), w.request.ApplicationID, w.request.ProfileID))
}

func (state sectionState) addableGroups(units []domain.DocumentUnit, result *domain.DraftSectionChoices) (map[string][]domain.DocumentUnit, error) {
	doc := state.draft
	targets := doc.Profile.resumeTargets()
	groups := map[string][]domain.DocumentUnit{}
	current := map[string]string{}
	for _, u := range doc.Units {
		if _, exists := current[u.ID]; exists {
			return nil, ErrConflict
		}
		current[u.ID] = u.Text
	}
	changed := map[string]bool{}
	for _, u := range units {
		key := targets[u.ID].key
		switch u.ID {
		case "summary", "languages", "skills":
			if documentTrim(u.Text) == "" {
				continue
			}
			key = u.ID
		}
		if key == "" {
			return nil, ErrConflict
		}
		groups[key] = append(groups[key], u)
		if old, ok := current[u.ID]; !ok || documentTrim(old) == "" && documentTrim(u.Text) != "" {
			changed[key] = true
		}
	}
	custom := []string{}
	names := map[string]string{}
	for _, section := range doc.Profile.CustomSections {
		key := "custom:" + section.ID
		custom = append(custom, key)
		names[key] = documentTrim(section.Title)
	}
	titles := labelsForPrintLanguage(doc.Language).titles
	for _, key := range resumeOrder(state.layout.Order, custom) {
		hidden := slices.Contains(state.layout.Off, key)
		if key == "references" {
			if len(doc.Profile.References) == 0 || doc.Layout.IncludeReferences && !hidden {
				continue
			}
		} else if !validGeneratedUnits(groups[key]) || !hidden && !changed[key] {
			continue
		}
		name := names[key]
		if name == "" {
			name = titles[key]
		}
		if name == "" {
			name = "Untitled section"
		}
		if snapshotSchemaLength(key) <= 100 {
			result.Choices = append(result.Choices, domain.DraftSectionChoice{Key: key, Name: name})
		}
	}
	return groups, nil
}

func (w *documentWrite) addProfileUnits(fresh []domain.DocumentUnit) error {
	indexes := map[string]int{}
	for i, u := range w.units {
		indexes[u.ID] = i
	}
	added := map[string]bool{}
	merged := slices.Clone(w.units)
	changed := false
	for _, u := range fresh {
		added[u.ID] = true
		if i, ok := indexes[u.ID]; !ok {
			merged = append(merged, u)
			changed = true
		} else if documentTrim(merged[i].Text) == "" && documentTrim(u.Text) != "" {
			merged[i] = u
			changed = true
		}
	}
	cuts := slices.DeleteFunc(slices.Clone(w.trimmed), func(c domain.TrimmedEntry) bool {
		return c.Unit != nil && added[c.Unit.ID] || c.UnitID != nil && added[*c.UnitID]
	})
	trimChanged := len(cuts) != len(w.trimmed)
	if !changed && !trimChanged {
		return nil
	}
	encoded, err := json.Marshal(merged)
	if err != nil || len(encoded) > 16<<20 || rewriteUnits(encoded) == nil {
		return ErrConflict
	}
	if err := w.beginDraftParts(); err != nil {
		return err
	}
	w.units, w.trimmed = merged, cuts
	return w.finish(domain.VersionCauseByHand, "Added a résumé section from the profile", w.state(), changed, trimChanged)
}
