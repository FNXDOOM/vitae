package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// CustomSectionUnits is shared by initial generation and a format change.
// A blank title can still have printable entry details, but never a line.
func CustomSectionUnits(section domain.CustomSection) []domain.DocumentUnit {
	title := documentTrim(section.Title)
	units := []domain.DocumentUnit{}
	var lines []string
	for _, item := range section.Items {
		name, details := documentTrim(item.Title), documentTrim(item.Details)
		if !item.OnResumes || name == "" && (section.Format != "ENTRIES" || details == "") {
			continue
		}
		if section.Format == "INLINE" {
			lines = append(lines, name)
			continue
		}
		prefix, label, text := "custom-entry:", name, details
		if section.Format == "LINES" {
			prefix, label, text = "custom-line:", CitationExcerpt(name), name
		}
		if label == "" {
			label = title
		}
		units = append(units, domain.DocumentUnit{ID: prefix + item.ID, Label: label, Text: text})
	}
	if len(lines) > 0 {
		units = append(units, domain.DocumentUnit{ID: "custom-inline:" + section.ID, Label: title, Text: strings.Join(lines, "\n")})
	}
	return units
}

type formatDraft struct {
	write documentWrite
	first int
	other []domain.DocumentUnit
	cuts  []domain.TrimmedEntry
}

// Refuse to drop fields from a newer document schema during a bulk rewrite.
func knownFormatData(raw []byte, value any) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(value) == nil
}

func (d *formatDraft) selectParts(ids map[string]bool) bool {
	d.first = -1
	for _, unit := range d.write.units {
		if ids[unit.ID] {
			if d.first < 0 {
				d.first = len(d.other)
			}
		} else {
			d.other = append(d.other, unit)
		}
	}
	for _, cut := range d.write.trimmed {
		if cut.Unit != nil && ids[cut.Unit.ID] || cut.UnitID != nil && ids[*cut.UnitID] {
			continue
		}
		d.cuts = append(d.cuts, cut)
	}
	return d.first >= 0 || len(d.cuts) != len(d.write.trimmed)
}

// Preview and mutation enumerate the same bounded, ordered set. Copies that
// carry their own profile do not render from the live custom section.
func (s *Store) formatDrafts(ctx context.Context, tx *sql.Tx, profile string, section domain.CustomSection, now time.Time) ([]formatDraft, string, error) {
	ids := map[string]bool{"custom-inline:" + section.ID: true}
	for _, item := range section.Items {
		ids["custom-entry:"+item.ID] = true
		ids["custom-line:"+item.ID] = true
	}
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT a.id,a."updatedAt",a.sections,d.id,d."updatedAt",d.units,d.trimmed,
		(SELECT id FROM "DocumentVersion" WHERE "documentId"=d.id ORDER BY "createdAt" DESC,id DESC LIMIT 1)
		FROM "Application" a JOIN "Document" d ON d."applicationId"=a.id
		WHERE a."profileId"=? AND a.status='DRAFT' AND a."sentAt" IS NULL AND a."archivedAt" IS NULL
		AND a."awaitingReview"=false AND (a.frozen IS NULL OR CAST(a.frozen AS TEXT)='null')
		AND d.kind='RESUME' ORDER BY a.id,d.id LIMIT 501`), profile)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var drafts []formatDraft
	revision := auth.HashToken("format:" + section.Revision)
	remaining := 16 << 20
	for count := 1; rows.Next(); count++ {
		var units, trimmed jsonColumn
		var latest sql.NullString
		d := formatDraft{write: documentWrite{ctx: ctx, s: s, tx: tx, now: now}}
		w := &d.write
		r := &w.request
		r.Kind, r.ProfileID = domain.DocumentKindResume, profile
		if err := rows.Scan(&r.ApplicationID, &w.appRevision, &w.sections, &r.DocumentID, &w.docRevision, &units, &trimmed, &latest); err != nil {
			return nil, "", err
		}
		remaining -= len(units.Raw) + len(trimmed.Raw) + len(w.sections.Raw)
		if count > 500 || remaining < 0 {
			return nil, "", ErrConflict
		}
		w.units = domain.ParseDocumentUnits(units.Raw)
		w.trimmed = domain.ParseTrimmedEntries(trimmed.Raw)
		if w.units == nil {
			return nil, "", ErrConflict
		}
		if trimmed.Valid && w.trimmed == nil {
			var empty []json.RawMessage
			if json.Unmarshal(trimmed.Raw, &empty) != nil || len(empty) != 0 {
				return nil, "", ErrConflict
			}
		}
		if !d.selectParts(ids) {
			continue
		}
		if len(drafts) >= 100 || !knownFormatData(units.Raw, &[]domain.DocumentUnit{}) ||
			trimmed.Valid && !knownFormatData(trimmed.Raw, &[]domain.TrimmedEntry{}) {
			return nil, "", ErrConflict
		}
		w.layout, w.ownLayout = validSnapshotSectionLayoutJSON(w.sections.Raw)
		if w.sections.Valid && !snapshotRawNull(w.sections.Raw) && !w.ownLayout {
			return nil, "", ErrConflict
		}
		if latest.Valid {
			r.ExpectedLatestVersionID = &latest.String
		}
		raw, err := json.Marshal([]any{revision, r.ApplicationID, w.appRevision.Time.UTC(), r.DocumentID, w.docRevision.Time.UTC(),
			r.ExpectedLatestVersionID, w.sections.Raw, units.Raw, trimmed.Raw})
		if err != nil {
			return nil, "", err
		}
		revision = auth.HashToken(string(raw))
		drafts = append(drafts, d)
	}
	return drafts, revision, rows.Err()
}

func (s *Store) CustomFormatPreview(ctx context.Context, token, profile, id string, now time.Time) (domain.CustomFormatPreview, error) {
	data := domain.CustomFormatPreview{ProfileID: profile, SectionID: id}
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, token, now, false); err != nil {
			return err
		}
		section, _, err := s.loadCustomSection(ctx, tx, profile, id)
		if err != nil {
			return err
		}
		drafts, revision, err := s.formatDrafts(ctx, tx, profile, section, now)
		if err != nil {
			return err
		}
		data.Revision, data.DraftRevision, data.Drafts = section.Revision, revision, len(drafts)
		return nil
	})
	return data, err
}

func (s *Store) ChangeCustomFormat(ctx context.Context, token, profile, key string, edit domain.CustomFormatEdit, now time.Time) (bool, error) {
	if !edit.ConfirmDrafts || !validCustomEdit(domain.CustomCommand{Action: "CREATE", Title: edit.Title, Format: edit.Format, CountsAs: edit.CountsAs}) {
		return false, ErrValidation
	}
	return s.applicationWrite(ctx, token, profile, "", key, "customFormat", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		if err := s.checkResumeEdit(ctx, tx, profile); err != nil {
			return err
		}
		section, clock, err := s.loadCustomSection(ctx, tx, profile, edit.SectionID)
		if err != nil {
			return err
		}
		if section.Revision != edit.Revision || section.Format == edit.Format {
			return ErrConflict
		}
		drafts, revision, err := s.formatDrafts(ctx, tx, profile, section, now)
		if err != nil {
			return err
		}
		if revision != edit.DraftRevision {
			return ErrConflict
		}
		section.Title, section.Format = documentTrim(edit.Title), edit.Format
		parts := CustomSectionUnits(section)
		raw, err := json.Marshal(parts)
		if err != nil {
			return err
		}
		remaining := 16 << 20
		for i := range drafts {
			d := &drafts[i]
			if d.first >= 0 {
				remaining -= len(raw)
			}
			if remaining < 0 {
				return ErrConflict
			}
			if err := d.apply(parts); err != nil {
				return err
			}
		}
		return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "CustomSection" SET title=?,format=?,"countsAs"=?,"updatedAt"=?`+entryScope),
			section.Title, edit.Format, edit.CountsAs, timestampArg(s.dialect, nextEntryRevision(now, clock)), profile, section.ID))
	})
}

func (d *formatDraft) apply(parts []domain.DocumentUnit) error {
	w := &d.write
	if err := w.s.checkDraftWriters(w.ctx, w.tx, w.request.ApplicationID); err != nil {
		return err
	}
	// First-send approval binds the application clock, not the document clock.
	// Advance both in this transaction so a stale review cannot freeze new text.
	if err := oneRow(w.exec(`UPDATE "Application" SET "updatedAt"=? WHERE id=? AND "profileId"=?`,
		timestampArg(w.s.dialect, nextEntryRevision(w.now, w.appRevision.Time)), w.request.ApplicationID, w.request.ProfileID)); err != nil {
		return err
	}
	if err := w.readLatest(); err != nil {
		return err
	}
	if !reflect.DeepEqual(w.latestUnits, w.units) || !w.latestState.hasTrimmed || !reflect.DeepEqual(w.latestState.trimmed, w.trimmed) ||
		!w.latestState.hasSkills || !reflect.DeepEqual(w.latestState.skills, w.layout.SkillsOf) {
		if err := w.save(domain.VersionCauseByHand, baselineDetail, w.state()); err != nil {
			return err
		}
	}
	if d.first >= 0 {
		updated := make([]domain.DocumentUnit, 0, len(d.other)+len(parts))
		updated = append(updated, d.other[:d.first]...)
		updated = append(updated, parts...)
		w.units = append(updated, d.other[d.first:]...)
	}
	trimChanged := len(d.cuts) != len(w.trimmed)
	w.trimmed = d.cuts
	return w.finish(domain.VersionCauseByHand, "Changed the custom section format", w.state(), d.first >= 0, trimChanged)
}
