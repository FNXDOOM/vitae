package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type sentLayout struct {
	edit   *domain.ResumeSectionEdit
	result domain.DraftSections
}

// SentSections shares the sent editor's ownership, snapshot and receipt checks.
// Layout changes update application preferences only, as for draft sections.
func (s *Store) SentSections(ctx context.Context, token, profile, app, key string, edit *domain.ResumeSectionEdit, now time.Time) (domain.DraftSections, bool, error) {
	layout := sentLayout{edit: edit}
	_, replay, err := s.sentCopyEdit(ctx, token, profile, app, key, nil, now, nil, "sentSections", &layout)
	return layout.result, replay, err
}

func (l *sentLayout) apply(w *documentWrite, doc *DocumentRenderContext, revision string) error {
	var state sectionState
	if !w.sections.Valid || snapshotRawNull(w.sections.Raw) || json.Unmarshal(w.sections.Raw, &state.raw) != nil {
		return ErrConflict
	}
	if doc.Layout.Sections.WithReferences != nil && *doc.Layout.Sections.WithReferences {
		doc.Layout.IncludeReferences = true
	}
	if err := state.project(w.request.ProfileID, doc, true); err != nil {
		return err
	}
	state.Revision = revision
	l.result = domain.DraftSections{ApplicationID: w.request.ApplicationID, ResumeSections: state.ResumeSections}
	if l.edit == nil {
		return nil
	}
	if l.edit.Revision != revision {
		return ErrConflict
	}
	if err := w.checkRevision(); err != nil {
		return err
	}
	if err := w.s.checkDraftWriters(w.ctx, w.tx, w.request.ApplicationID); err != nil {
		return err
	}
	if err := state.apply(*l.edit); err != nil {
		return err
	}
	raw, err := json.Marshal(state.raw)
	if err != nil {
		return err
	}
	if _, ok := validSnapshotSectionLayoutJSON(raw); !ok {
		return ErrConflict
	}
	return oneRow(w.exec(`UPDATE "Application" SET sections=`+w.s.jsonPlaceholder()+`,"updatedAt"=? WHERE id=? AND "profileId"=?`,
		string(raw), timestampArg(w.s.dialect, nextEntryRevision(w.now, w.appRevision.Time)), w.request.ApplicationID, w.request.ProfileID))
}
