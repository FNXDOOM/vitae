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

type appearanceDocument struct {
	ID, Kind, Theme string
	Updated         time.Time
}

func appearanceChoice(v sql.NullBool, yes, no string) string {
	if !v.Valid {
		return "DEFAULT"
	}
	if v.Bool {
		return yes
	}
	return no
}

func (s *Store) draftAppearanceTx(ctx context.Context, tx *sql.Tx, token, profile, app string, now time.Time, write bool) (domain.DraftAppearance, []appearanceDocument, time.Time, error) {
	var state domain.DraftAppearance
	var updated timestamp
	var photo, layout sql.NullBool
	var frozen jsonColumn
	lock := ""
	if write {
		if s.dialect == DialectPostgres {
			lock = " FOR UPDATE"
		} else if _, err := tx.ExecContext(ctx, `UPDATE "Application" SET id=id WHERE id=? AND "profileId"=?`, app, profile); err != nil {
			return state, nil, time.Time{}, err
		}
	}
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT "updatedAt","showPhoto","followThemeLayout",frozen FROM "Application"
		WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false AND status='DRAFT' AND "sentAt" IS NULL`+lock), app, profile).Scan(&updated, &photo, &layout, &frozen)
	if err != nil {
		return state, nil, time.Time{}, notFoundOrWrap("unsent draft", err)
	}
	if err := s.requireActiveToken(ctx, tx, token, now, write); err != nil {
		return state, nil, time.Time{}, err
	}
	// A draft may own a hand-edited profile. Never replace the appearance
	// preserved at first send, even if the stage was later moved backwards.
	if frozen.Valid && string(frozen.Raw) != "null" {
		copy, valid := validSnapshotCopyJSON(frozen.Raw)
		if !valid || copy.object["themes"] != nil {
			return state, nil, time.Time{}, ErrConflict
		}
	}
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT id,kind,COALESCE("themeId",''),"updatedAt" FROM "Document"
		WHERE "applicationId"=? AND kind IN ('RESUME','COVER_LETTER') ORDER BY id`+lock), app)
	if err != nil {
		return state, nil, time.Time{}, err
	}
	defer rows.Close()
	var docs []appearanceDocument
	for rows.Next() {
		var doc appearanceDocument
		var stamp timestamp
		if err := rows.Scan(&doc.ID, &doc.Kind, &doc.Theme, &stamp); err != nil {
			return state, nil, time.Time{}, err
		}
		doc.Updated = stamp.Time.UTC()
		docs = append(docs, doc)
		if doc.Kind == "RESUME" {
			state.Resume = true
		}
	}
	if err := rows.Err(); err != nil {
		return state, nil, time.Time{}, err
	}
	if len(docs) == 0 {
		return state, nil, time.Time{}, ErrNotFound
	}
	state.ProfileID, state.ApplicationID = profile, app
	state.Photo = appearanceChoice(photo, "SHOW", "HIDE")
	state.Layout = appearanceChoice(layout, "THEME", "SINGLE")
	state.ThemeID = docs[0].Theme
	if len(docs) > 1 && docs[1].Theme != state.ThemeID {
		state.ThemeID, state.Mixed = "", true
	}
	state.Themes, err = resumeThemes(ctx, tx)
	if err != nil {
		return state, nil, time.Time{}, err
	}
	raw, err := json.Marshal([]any{state, updated.Time.UTC(), docs})
	if err != nil {
		return state, nil, time.Time{}, err
	}
	state.Revision = auth.HashToken("draft-appearance:" + string(raw))
	return state, docs, updated.Time, nil
}

func (s *Store) DraftAppearance(ctx context.Context, token, profile, app string, now time.Time) (domain.DraftAppearance, error) {
	var data domain.DraftAppearance
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		data, _, _, err = s.draftAppearanceTx(ctx, tx, token, profile, app, now, false)
		return err
	})
	return data, err
}

func (s *Store) ChangeDraftAppearance(ctx context.Context, token, profile, app, key string, edit domain.DraftAppearanceEdit, now time.Time) (bool, error) {
	if edit.ThemeID == nil && edit.Layout == nil && edit.Photo == nil ||
		edit.ThemeID != nil && *edit.ThemeID != "" && !pdfResourceID.MatchString(*edit.ThemeID) ||
		edit.Photo != nil && !slices.Contains([]string{"DEFAULT", "SHOW", "HIDE"}, *edit.Photo) ||
		edit.Layout != nil && !slices.Contains([]string{"DEFAULT", "THEME", "SINGLE"}, *edit.Layout) {
		return false, ErrValidation
	}
	binding, operation, err := writeReceipt(token, profile, app, key, "draftAppearance", edit)
	if err != nil {
		return false, err
	}
	var replay bool
	err = s.applicationTransactionWithLocks(ctx, s.lockDraftLayout, func(tx *sql.Tx) error {
		state, docs, updated, err := s.draftAppearanceTx(ctx, tx, token, profile, app, now, true)
		if err != nil {
			return err
		}
		replay, err = s.bindMobileReceipt(ctx, tx, token, binding, operation, app, now)
		if err != nil || replay {
			return err
		}
		if state.Revision != edit.Revision || !state.Resume && (edit.Photo != nil || edit.Layout != nil) {
			return ErrConflict
		}
		if err := s.checkDraftWriters(ctx, tx, app); err != nil {
			return err
		}
		if edit.ThemeID != nil {
			var theme any
			if id := *edit.ThemeID; id != "" {
				if !slices.ContainsFunc(state.Themes, func(item domain.PDFChoice) bool { return item.ID == id }) {
					return ErrConflict
				}
				query := `SELECT id FROM "Theme" WHERE id=?`
				if s.dialect == DialectPostgres {
					query += " FOR SHARE"
				}
				if err := tx.QueryRowContext(ctx, s.rebind(query), id).Scan(&theme); err != nil {
					return err
				}
				theme = id
			}
			for _, doc := range docs {
				if doc.Theme == *edit.ThemeID {
					continue
				}
				if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Document" SET "themeId"=?,"updatedAt"=? WHERE id=? AND "applicationId"=?`), theme, timestampArg(s.dialect, nextEntryRevision(now, doc.Updated)), doc.ID, app)); err != nil {
					return err
				}
			}
		}
		if edit.Photo != nil {
			state.Photo = *edit.Photo
		}
		if edit.Layout != nil {
			state.Layout = *edit.Layout
		}
		nullable := func(choice, yes string) any {
			if choice == "DEFAULT" {
				return nil
			}
			return choice == yes
		}
		return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET "showPhoto"=?,"followThemeLayout"=?,"updatedAt"=? WHERE id=? AND "profileId"=?`),
			nullable(state.Photo, "SHOW"), nullable(state.Layout, "THEME"), timestampArg(s.dialect, nextEntryRevision(now, updated)), app, profile))
	})
	return replay && err == nil, err
}

// A job or delivery reservation can be inserted without touching the
// application row. Stabilize all three checks before the first snapshot.
// SHARE lets identical edits continue to serialize on the application row.
func (s *Store) lockDraftLayout(ctx context.Context, tx *sql.Tx) error {
	if s.dialect != DialectPostgres {
		return nil
	}
	_, err := tx.ExecContext(ctx, `LOCK TABLE "Job","MobileRegenerationAttempt","GmailReplyDelivery" IN SHARE MODE NOWAIT`)
	return emailLockError(err)
}

func (s *Store) checkDraftWriters(ctx context.Context, tx *sql.Tx, app string) error {
	// Legacy batch writers may predate the mobile attempt registry.
	var blocked bool
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "MobileRegenerationAttempt"
		WHERE "applicationId"=? AND "supersededAt" IS NULL AND phase NOT IN ('SUCCEEDED','FAILED_PRE_PROVIDER'))
		OR EXISTS(SELECT 1 FROM "Job" WHERE "applicationId"=? AND status IN ('QUEUED','RUNNING')
			AND type IN ('write-documents','write-document','write-email','refine','regenerate-unit'))
		OR EXISTS(SELECT 1 FROM "GmailReplyDelivery" WHERE "incomingHash" IN (?,?))`),
		app, app, "application:"+auth.HashToken(app), "follow-up:"+auth.HashToken(app)).Scan(&blocked)
	if err != nil {
		return err
	}
	if blocked {
		return ErrConflict
	}
	return nil
}
