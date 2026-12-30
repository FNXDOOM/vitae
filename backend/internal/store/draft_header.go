package store

import (
	"database/sql"
	"encoding/json"
	"reflect"
	"slices"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func validDraftHeader(h domain.DraftHeader) bool {
	if h.Links == nil || len(h.Links) > 8 {
		return false
	}
	for _, l := range h.Links {
		if !validBasicText(l.Label, 40) || !validBasicText(l.URL, 500) {
			return false
		}
	}
	for k, v := range map[string]string{"name": h.Name, "headline": h.Headline, "phone": h.Phone, "email": h.Email, "city": h.City, "country": h.Country} {
		if !validBasicText(v, basicTextLimits[k]) {
			return false
		}
	}
	return true
}

func headerOf(b snapshotBasics) *domain.DraftHeader {
	h := &domain.DraftHeader{Name: b.Name, Headline: b.Headline, Email: b.Email, Phone: b.Phone, City: b.City, Country: b.Country, Links: []domain.HeaderLink{}}
	for _, link := range b.Links {
		h.Links = append(h.Links, domain.HeaderLink{Label: link.Label, URL: link.URL})
	}
	return h
}

func (w *documentWrite) draftHeader(profile snapshotProfile, revision string, head sql.NullString, edit *domain.DraftSectionAddition, out *domain.DraftSectionChoices) error {
	before := currentCopy(w.frozen)
	out.Header = headerOf(profile.Basics)
	if before.Own && !w.sentCopy {
		fields, err := w.s.loadSnapshotProfileFieldsTx(w.ctx, w.tx)
		if err != nil {
			return err
		}
		var headline string
		if err := w.row(`SELECT headline FROM "Profile" WHERE id=?`, w.request.ProfileID).Scan(&headline); err != nil {
			return err
		}
		shared := headerOf(snapshotBasicsFromFields(fields, headline, ""))
		if validDraftHeader(*shared) && (!reflect.DeepEqual(shared, out.Header) || slices.Contains(before.Edited, "header")) {
			out.ProfileHeader = shared
		}
	}
	binding, err := json.Marshal([]any{domain.EditHeader, w.request.ProfileID, w.request.ApplicationID, revision, head, profile, out.ProfileHeader, w.rawUnits.Raw, w.rawTrimmed.Raw, w.generator, w.frozen.Raw, w.docRevision.Time, w.appRevision.Time})
	if err != nil {
		return err
	}
	out.Revision = auth.HashToken(string(binding))
	if edit == nil {
		return nil
	}
	if edit.Revision != out.Revision {
		return ErrConflict
	}
	if err := w.checkRevision(); err != nil {
		return err
	}
	if err := w.beginOwnedEdit(profile, before); err != nil {
		return err
	}
	after := versionCopy{Own: true, Profile: &profile, Added: before.Added, Edited: slices.Clone(before.Edited)}
	next := edit.Header
	detail := "Edited the name and contact details"
	if edit.UseProfile {
		next = out.ProfileHeader
		if next == nil {
			return ErrConflict
		}
		detail = "Copied the résumé header from the profile"
		after.Edited = slices.DeleteFunc(after.Edited, func(id string) bool { return id == "header" })
	} else if !slices.Contains(after.Edited, "header") {
		after.Edited = append(after.Edited, "header")
	}
	// Only replace the seven reviewed fields. Keep summary, address and age settings.
	b := &profile.Basics
	b.Name, b.Headline, b.Email, b.Phone, b.City, b.Country = next.Name, next.Headline, next.Email, next.Phone, next.City, next.Country
	links, err := json.Marshal(next.Links)
	if err != nil {
		return err
	}
	b.Links = snapshotLinksFromJSON(map[string]json.RawMessage{"links": links})
	if !edit.UseProfile && reflect.DeepEqual(headerOf(*b), out.Header) {
		return ErrConflict
	}
	return w.finishOwnedEdit(before, after, detail, false)
}
