package store

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Keep local overrides and rows since deleted from the profile. Units, not
// snapshot row positions, determine the order on the application.
func syncRows[T any](old, live []T, keep map[string]bool, key func(T) string) []T {
	prior := map[string]T{}
	for _, v := range old {
		prior[key(v)] = v
	}
	result := slices.Clone(live)
	for i, v := range result {
		k := key(v)
		if held, ok := prior[k]; ok && keep[k] {
			result[i] = held
		}
		delete(prior, k)
	}
	for _, v := range old {
		if _, ok := prior[key(v)]; ok {
			result = append(result, v)
		}
	}
	return result
}

func syncCopy(old, live snapshotProfile, keep map[string]bool) snapshotProfile {
	p := live
	if keep["header"] {
		p.Basics = old.Basics
		p.Basics.Summary = live.Basics.Summary
	}
	p.Skills = syncRows(old.Skills, live.Skills, keep, func(v snapshotSkill) string { return v.ID })
	p.Languages = syncRows(old.Languages, live.Languages, keep, func(v snapshotLanguage) string { return v.ID })
	p.Experience = syncRows(old.Experience, live.Experience, keep, func(v snapshotExperience) string { return "experience:" + v.ID })
	p.Projects = syncRows(old.Projects, live.Projects, keep, func(v snapshotProject) string { return "project:" + v.ID })
	p.Education = syncRows(old.Education, live.Education, keep, func(v snapshotEducation) string { return "education:" + v.ID })
	p.Certifications = syncRows(old.Certifications, live.Certifications, keep, func(v snapshotCertification) string { return "certification:" + v.ID })
	p.Publications = syncRows(old.Publications, live.Publications, keep, func(v snapshotPublication) string { return "publication:" + v.ID })
	p.References = syncRows(old.References, live.References, keep, func(v snapshotReference) string { return "reference:" + v.ID })
	p.CustomSections = slices.Clone(old.CustomSections)
	for i, s := range old.CustomSections {
		for _, now := range live.CustomSections {
			if now.ID != s.ID {
				continue
			}
			if !keep["custom:"+s.ID] {
				now.Format = s.Format
				p.CustomSections[i] = now
			}
			p.CustomSections[i].Items = syncRows(s.Items, now.Items, keep, func(v snapshotCustomItem) string { return "custom-item:" + v.ID })
			break
		}
	}
	return p
}

// Compare only the editable fields. Never put body text or verification
// notes into a profile comparison.
func syncDifference(a, b domain.JSONObject, local string) string {
	var changes []string
	display := func(raw json.RawMessage) string {
		var text string
		if string(raw) == "null" {
			return "Not set"
		}
		if json.Unmarshal(raw, &text) == nil {
			if text == "" {
				return "Empty"
			}
			return text
		}
		var links []domain.HeaderLink
		if json.Unmarshal(raw, &links) == nil {
			var values []string
			for _, l := range links {
				values = append(values, strings.TrimSpace(l.Label+" "+l.URL))
			}
			if len(values) == 0 {
				return "None"
			}
			return strings.Join(values, ", ")
		}
		return string(raw)
	}
	for k, left := range a {
		if string(left) == string(b[k]) {
			continue
		}
		label := map[string]string{"startYear": "Start year", "startMonth": "Start month", "endYear": "End year", "endMonth": "End month", "expiryYear": "Expiry year", "expiryMonth": "Expiry month", "credentialId": "Credential ID"}[k]
		if label == "" {
			label = strings.ToUpper(k[:1]) + k[1:]
		}
		changes = append(changes, label+"\n"+local+": "+display(left)+"\nProfile: "+display(b[k]))
	}
	slices.Sort(changes)
	return strings.Join(changes, "\n\n")
}

func syncOverrides(doc *DocumentRenderContext, live snapshotProfile, before versionCopy, out *domain.DraftSectionChoices, local string) (map[string]bool, error) {
	here, err := detailTargets(&doc.Profile)
	if err != nil {
		return nil, err
	}
	there, err := detailTargets(&live)
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	offer := func(key, name string, a, b domain.JSONObject) {
		if reflect.DeepEqual(a, b) || slices.Contains(before.Added, key) || allowed[key] {
			return
		}
		mode := "UPDATE"
		if slices.Contains(before.Edited, key) {
			allowed[key] = true
			mode = "TAKE"
		} else {
			key = "update:" + key
		}
		out.Choices = append(out.Choices, domain.DraftSectionChoice{Key: key, Name: name, Format: mode, Detail: syncDifference(a, b, local)})
	}
	header := func(p snapshotProfile) domain.JSONObject {
		raw, _ := json.Marshal(headerOf(p.Basics))
		var fields domain.JSONObject
		_ = json.Unmarshal(raw, &fields)
		return fields
	}
	offer("header", "Name and contact details", header(doc.Profile), header(live))
	for _, u := range doc.Units {
		a, ok := here[u.ID]
		b, found := there[u.ID]
		if !ok || !found {
			continue
		}
		x, err := a.fields(u.ID)
		if err != nil {
			return nil, err
		}
		y, err := b.fields(u.ID)
		if err != nil {
			return nil, err
		}
		offer(a.mark, a.name+": "+u.Label, x, y)
	}
	return allowed, nil
}

func syncUnits(doc *DocumentRenderContext, p snapshotProfile, format ProfileUnitFormatter, out *domain.DraftSectionChoices) ([]domain.DocumentUnit, error) {
	raw, err := json.Marshal(p)
	if err != nil || len(raw) > 16<<20 {
		return nil, ErrConflict
	}
	parts, err := format(raw, doc.Language)
	if err != nil {
		return nil, err
	}
	targets := p.resumeTargets()
	held, sections, cut := map[string]bool{}, map[string]bool{}, map[string]bool{}
	next := slices.Clone(doc.Units)
	for _, u := range next {
		if held[u.ID] {
			return nil, ErrConflict
		}
		held[u.ID] = true
		sections[targets[u.ID].key] = true
	}
	for _, c := range doc.Trimmed {
		id := ""
		if c.Unit != nil {
			id = c.Unit.ID
		} else if c.UnitID != nil {
			id = *c.UnitID
		}
		held[id], cut[id], sections[targets[id].key] = true, true, true
	}
	positions := map[string]int{}
	for i, u := range parts {
		positions[u.ID] = i + 1
	}
	for _, u := range parts {
		section := targets[u.ID].key
		if section == "" || !sections[section] || cut[u.ID] {
			continue
		}
		if strings.HasPrefix(u.ID, "custom-inline:") {
			i := slices.IndexFunc(next, func(v domain.DocumentUnit) bool { return v.ID == u.ID })
			if i < 0 {
				continue
			}
			lines := strings.Split(next[i].Text, "\n")
			for _, line := range strings.Split(u.Text, "\n") {
				if !slices.Contains(lines, line) {
					lines = append(lines, line)
				}
			}
			text := strings.Join(lines, "\n")
			if text == next[i].Text {
				continue
			}
			if !validBasicText(text, 50000) {
				return nil, ErrConflict
			}
			next[i].Text = text
		} else {
			if held[u.ID] {
				continue
			}
			at := 0
			for j, v := range next {
				if targets[v.ID].key != section {
					continue
				}
				if positions[v.ID] > positions[u.ID] {
					at = j
					break
				}
				at = j + 1
			}
			next = slices.Insert(next, at, u)
			held[u.ID] = true
		}
		out.Choices = append(out.Choices, domain.DraftSectionChoice{Key: "add:" + u.ID, Name: "Add: " + u.Label, Format: "ADD"})
	}
	return next, nil
}

func (w *documentWrite) syncProfile(doc *DocumentRenderContext, live snapshotProfile, format ProfileUnitFormatter, edit *domain.DraftSectionAddition, out *domain.DraftSectionChoices) error {
	before := currentCopy(w.frozen)
	local := "Draft"
	if w.sentCopy {
		local = "Saved copy"
		// These private fields are outside the sent résumé review. A header
		// replacement must not import them or expose new reference contacts.
		old := doc.Profile
		live.Basics.Address, live.Basics.DOB, live.Basics.ShowAge = old.Basics.Address, old.Basics.DOB, old.Basics.ShowAge
		live.Basics.Summary, live.Facts, live.References = old.Basics.Summary, old.Facts, old.References
	}
	allowed, err := syncOverrides(doc, live, before, out, local)
	if err != nil {
		return err
	}
	take := map[string]bool{}
	if edit != nil {
		for _, k := range edit.Selection {
			if !allowed[k] {
				return ErrValidation
			}
			take[k] = true
		}
	}
	after := before
	p := doc.Profile
	if before.Own {
		keep := map[string]bool{}
		after.Edited = []string{}
		for _, k := range before.Edited {
			if !take[k] {
				keep[k] = true
				after.Edited = append(after.Edited, k)
			}
		}
		for _, k := range before.Added {
			keep[k] = true
		}
		p = syncCopy(doc.Profile, live, keep)
		after.Profile = &p
		if _, err := detailTargets(&p); err != nil {
			return err
		}
	}
	next, err := syncUnits(doc, p, format, out)
	if err != nil {
		return err
	}
	// Compare rendered sections without treating unprinted profile facts or
	// changed source bullets as a reason to overwrite a private copy.
	changed := !reflect.DeepEqual(next, doc.Units) || slices.ContainsFunc(out.Choices, func(c domain.DraftSectionChoice) bool { return c.Format == "UPDATE" })
	if before.Own && !changed && len(take) == 0 {
		updated := *doc
		updated.Profile = p
		updated.ResumeColumns = nil
		if doc.printResumeHTML(0) != updated.printResumeHTML(0) {
			changed = true
			out.Choices = append(out.Choices, domain.DraftSectionChoice{Key: "refresh", Name: "Refresh profile details on this résumé", Format: "UPDATE"})
		}
	}
	if edit == nil {
		return nil
	}
	if !changed && len(take) == 0 {
		return ErrConflict
	}
	if err := w.checkRevision(); err != nil {
		return err
	}
	if err := w.beginOwnedEdit(doc.Profile, before); err != nil {
		return err
	}
	w.units = next
	return w.finishOwnedEdit(before, after, "Updated résumé from profile", false)
}
