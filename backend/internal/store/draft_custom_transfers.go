package store

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

type customIndex struct {
	sections map[string]snapshotCustomSection
	parent   map[string]string
	items    map[string]snapshotCustomItem
}

func indexCustom(p snapshotProfile) (customIndex, error) {
	x := customIndex{map[string]snapshotCustomSection{}, map[string]string{}, map[string]snapshotCustomItem{}}
	for _, s := range p.CustomSections {
		if s.ID == "" || x.sections[s.ID].ID != "" {
			return x, ErrConflict
		}
		x.sections[s.ID] = s
		for _, i := range s.Items {
			if i.ID == "" || x.parent[i.ID] != "" {
				return x, ErrConflict
			}
			x.items[i.ID], x.parent[i.ID] = i, s.ID
		}
	}
	return x, nil
}

type customTransfer struct {
	section snapshotCustomSection
	item    snapshotCustomItem
	create  bool
	export  domain.CustomSection
}

func (t customTransfer) put(p *snapshotProfile) {
	p.CustomSections = slices.Clone(p.CustomSections)
	for j := range p.CustomSections {
		s := &p.CustomSections[j]
		if s.ID != t.section.ID {
			continue
		}
		s.Items = slices.Clone(s.Items)
		for i := range s.Items {
			if s.Items[i].ID == t.item.ID {
				s.Items[i] = t.item
				return
			}
		}
		s.Items = append(s.Items, t.item)
		return
	}
	s := t.section
	s.Items = []snapshotCustomItem{t.item}
	p.CustomSections = append(p.CustomSections, s)
}

func customPull(u domain.DocumentUnit, own, live customIndex, before versionCopy, added map[string]bool) (customTransfer, domain.DocumentUnit, bool) {
	var t customTransfer
	prefix, id, _ := strings.Cut(u.ID, ":")
	if prefix != "custom-entry" && prefix != "custom-line" {
		return t, u, false
	}
	sid := live.parent[id]
	s := live.sections[sid]
	mark := "custom-item:" + id
	if sid == "" || added[mark] || added["custom:"+sid] || own.parent[id] != "" && own.parent[id] != sid {
		return t, u, false
	}
	if held, ok := own.sections[sid]; ok {
		if held.Format != s.Format {
			return t, u, false
		}
		s = held
	}
	item := live.items[id]
	if slices.Contains(before.Edited, mark) {
		item = own.items[id]
		if item.ID == "" {
			return t, u, false
		}
		if prefix == "custom-entry" {
			u.Label = documentTrim(item.Title)
			if u.Label == "" {
				u.Label = s.Title
			}
		}
	}
	t.section, t.item = s, item
	return t, u, true
}

func customPush(u domain.DocumentUnit, own, live customIndex, added map[string]bool) (customTransfer, string, bool) {
	var t customTransfer
	prefix, id, _ := strings.Cut(u.ID, ":")
	sid := own.parent[id]
	if prefix == "custom-inline" {
		sid = id
	}
	s := own.sections[sid]
	t.section = s
	t.create = added["custom:"+sid]
	parent, exists := live.sections[sid]
	if sid == "" || exists == t.create || exists && (parent.Format != s.Format || len(parent.Items) >= domain.MaxCustomItems) {
		return t, "", false
	}
	if t.create {
		if !validCustomEdit(domain.CustomCommand{Action: "CREATE", Title: s.Title, Format: s.Format, CountsAs: s.CountsAs}) {
			return t, "", false
		}
		parent = s
	}
	t.export.CustomHeading = domain.CustomHeading{ID: sid, Title: parent.Title, Format: s.Format, CountsAs: parent.CountsAs}
	if prefix == "custom-inline" {
		if !t.create || s.Format != "INLINE" {
			return t, "", false
		}
		var lines []string
		for _, line := range strings.Split(u.Text, "\n") {
			line = documentTrim(line)
			if line == "" {
				continue
			}
			if !validBasicText(line, 3000) || len(lines) >= domain.MaxCustomItems {
				return t, "", false
			}
			lines = append(lines, line)
			t.export.Items = append(t.export.Items, domain.CustomItem{Title: line, OnResumes: true})
		}
		return t, strings.Join(lines, "\n"), len(lines) > 0
	}
	if !added["custom-item:"+id] || live.parent[id] != "" {
		return t, "", false
	}
	var v domain.CustomItem
	raw, err := json.Marshal(own.items[id])
	if err != nil || json.Unmarshal(raw, &v) != nil {
		return t, "", false
	}
	switch {
	case prefix == "custom-entry" && s.Format == "ENTRIES":
		v.Details = u.Text
	case prefix == "custom-line" && s.Format == "LINES":
		v.Title = u.Text
	default:
		return t, "", false
	}
	if !validCustomItem(&v) {
		return t, "", false
	}
	t.export.Items = []domain.CustomItem{v}
	item := own.items[id]
	item.Title = v.Title
	detail := entryPreview(item, v.Details)
	return t, detail, detail != ""
}

func (w *documentWrite) shareCustom(t customTransfer, after *versionCopy) error {
	s := t.export
	remove := map[string]bool{"custom:" + s.ID: true}
	if s.Format == "INLINE" {
		for _, i := range t.section.Items {
			remove["custom-item:"+i.ID] = true
		}
		for j := range s.Items {
			id, err := randomid.New("item_")
			if err != nil {
				return err
			}
			s.Items[j].ID = id
		}
	} else {
		remove["custom-item:"+s.Items[0].ID] = true
	}
	after.Added = slices.DeleteFunc(after.Added, func(k string) bool { return remove[k] })
	profile := w.request.ProfileID
	if t.create {
		return w.s.insertCustomSection(w.ctx, w.tx, domain.CustomWrite{Profile: profile, Now: w.now}, s)
	}
	current, clock, err := w.s.loadCustomSection(w.ctx, w.tx, profile, s.ID)
	if err != nil {
		return err
	}
	stamp := timestampArg(w.s.dialect, nextEntryRevision(w.now, clock))
	cmd := domain.CustomCommand{Action: "RESTORE_ITEM", Item: &s.Items[0]}
	if err := w.s.changeCustomItems(w.ctx, w.tx, current, cmd, s.Items[0].ID, stamp); err != nil {
		return err
	}
	_, err = w.tx.ExecContext(w.ctx, w.s.rebind(`UPDATE "CustomSection" SET "updatedAt"=?`+entryScope), stamp, profile, s.ID)
	return err
}
