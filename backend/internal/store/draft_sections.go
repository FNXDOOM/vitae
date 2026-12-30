package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Called after checking the draft, pairing and printable documents. Preserve
// unexposed layout fields, including per-entry skills and manual references.
func (s *Store) draftSectionState(ctx context.Context, tx *sql.Tx, appearance domain.DraftAppearance, now time.Time, write bool) (sectionState, domain.DraftSections, error) {
	var state sectionState
	app, profile := appearance.ApplicationID, appearance.ProfileID
	data := domain.DraftSections{ApplicationID: app}
	if !appearance.Resume {
		return state, data, ErrNotFound
	}
	var sections, settings jsonColumn
	query := `SELECT a.sections,p.settings FROM "Application" a JOIN "Profile" p ON a."profileId"=p.id WHERE a.id=? AND p.id=?`
	if write && s.dialect == DialectPostgres {
		query += " FOR SHARE OF p"
	}
	if err := tx.QueryRowContext(ctx, s.rebind(query), app, profile).Scan(&sections, &settings); err != nil {
		return state, data, err
	}
	var prefs map[string]json.RawMessage
	if settings.Valid && json.Unmarshal(settings.Raw, &prefs) != nil {
		return state, data, ErrConflict
	}
	var base string
	if encoded, ok := prefs["resumeSections"]; ok {
		if json.Unmarshal(encoded, &base) != nil {
			return state, data, ErrConflict
		}
		if _, ok := validSnapshotSectionLayoutJSON([]byte(base)); !ok {
			return state, data, ErrConflict
		}
	}
	data.FollowsBase = !sections.Valid || snapshotRawNull(sections.Raw)
	raw := sections.Raw
	if data.FollowsBase {
		raw = []byte(base)
	}
	state.raw = map[string]json.RawMessage{}
	if len(raw) > 0 {
		if _, ok := validSnapshotSectionLayoutJSON(raw); !ok || json.Unmarshal(raw, &state.raw) != nil {
			return state, data, ErrConflict
		}
	}
	var doc DocumentRenderContext
	if err := s.documentRenderTx(ctx, tx, app, profile, domain.DocumentKindResume, now, PDFStyle{}, &doc); err != nil {
		return state, data, err
	}
	if err := state.project(profile, &doc, true); err != nil {
		return state, data, err
	}
	data.ResumeSections = state.ResumeSections
	state.draft = &doc
	// Include the target of FOLLOW even when the draft owns its current order.
	encoded, err := json.Marshal([]any{appearance.Revision, base, state.raw, data})
	if err != nil {
		return state, data, err
	}
	data.Revision = auth.HashToken("draft-sections:" + string(encoded))
	return state, data, nil
}

func (s *Store) DraftSections(ctx context.Context, token, profile, app string, now time.Time) (domain.DraftSections, error) {
	var result domain.DraftSections
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		appearance, _, _, err := s.draftAppearanceTx(ctx, tx, token, profile, app, now, false)
		if err != nil {
			return err
		}
		_, result, err = s.draftSectionState(ctx, tx, appearance, now, false)
		return err
	})
	return result, err
}

func (s *Store) ChangeDraftSections(ctx context.Context, token, profile, app, key string, edit domain.ResumeSectionEdit, now time.Time) (bool, error) {
	binding, operation, err := writeReceipt(token, profile, app, key, "draftSections", edit)
	if err != nil {
		return false, err
	}
	var replay bool
	err = s.applicationTransactionWithLocks(ctx, s.lockDraftLayout, func(tx *sql.Tx) error {
		appearance, _, updated, err := s.draftAppearanceTx(ctx, tx, token, profile, app, now, true)
		if err != nil {
			return err
		}
		if !appearance.Resume {
			return ErrNotFound
		}
		replay, err = s.bindMobileReceipt(ctx, tx, token, binding, operation, app, now)
		if err != nil || replay {
			return err
		}
		if err := s.checkDraftWriters(ctx, tx, app); err != nil {
			return err
		}
		state, data, err := s.draftSectionState(ctx, tx, appearance, now, true)
		if err != nil {
			return err
		}
		if edit.Revision != data.Revision {
			return ErrConflict
		}
		var value any
		if edit.Action == "FOLLOW" {
			if data.FollowsBase {
				return ErrConflict
			}
		} else {
			if err := state.apply(edit); err != nil {
				return err
			}
			raw, err := json.Marshal(state.raw)
			if err != nil {
				return err
			}
			if _, ok := validSnapshotSectionLayoutJSON(raw); !ok {
				return ErrConflict
			}
			value = string(raw)
		}
		return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET sections=`+s.jsonPlaceholder()+`,"updatedAt"=? WHERE id=? AND "profileId"=?`), value, timestampArg(s.dialect, nextEntryRevision(now, updated)), app, profile))
	})
	return replay && err == nil, err
}
