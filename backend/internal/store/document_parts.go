package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// Only return editor controls and the displayed letter defaults, never the
// underlying profile, snapshot or render context. They can change independently
// of the document revision, so recompute them in the write transaction.
type DraftParts struct {
	Defaults []domain.DocumentUnit `json:"defaults,omitempty"`
	Moves    map[string][]string   `json:"moves"`
}

type DocumentEditor struct {
	UndoEmailJobID string            `json:"undoEmailJobId,omitempty"`
	Parts          *DraftParts       `json:"parts,omitempty"`
	UndoRewrites   map[string]string `json:"undoRewrites,omitempty"`
}

type EditorOptions struct {
	Parts     bool
	UndoToken string
}

func (s *Store) GetEditorDocument(ctx context.Context, app, profile string, kind domain.DocumentKind, options EditorOptions, now time.Time) (domain.Document, DocumentEditor, error) {
	var doc domain.Document
	var editor DocumentEditor
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		editor = DocumentEditor{}
		var err error
		doc, err = s.getDocument(ctx, tx, app, profile, kind)
		if err != nil || doc.Units == nil {
			return err
		}
		w := documentWrite{ctx: ctx, tx: tx, s: s, now: now, units: doc.Units, trimmed: doc.Trimmed, request: domain.DocumentChangeRequest{ApplicationID: app, ProfileID: profile, Kind: kind, DocumentID: doc.ID}}
		if options.UndoToken != "" {
			if err := s.requireWritableToken(ctx, tx, options.UndoToken, now); err != nil {
				return err
			}
			if kind == domain.DocumentKindEmail {
				candidate, err := w.emailUndoCandidate(options.UndoToken)
				if err == ErrConflict {
					return nil
				}
				if err == nil {
					editor.UndoEmailJobID = candidate.job
				}
				return err
			}
			candidates, err := w.availableRewrites(options.UndoToken)
			if err != nil {
				return err
			}
			editor.UndoRewrites = make(map[string]string, len(candidates))
			for id, c := range candidates {
				editor.UndoRewrites[id] = c.job
			}
		}
		if !options.Parts || kind == domain.DocumentKindEmail {
			return nil
		}
		var draft bool
		if err := w.row(`SELECT status='DRAFT' AND "sentAt" IS NULL,frozen FROM "Application" WHERE id=? AND "profileId"=?`, app, profile).Scan(&draft, &w.frozen); err != nil {
			return err
		}
		if !draft || !w.editableCopy() {
			return nil
		}
		parts := &DraftParts{Moves: map[string][]string{}}
		editor.Parts = parts
		if kind == domain.DocumentKindCoverLetter {
			parts.Defaults, err = w.frameDefaults()
			if err != nil {
				return err
			}
		}
		groups, err := w.partGroups()
		if err != nil {
			return err
		}
		last := map[string]string{}
		for _, u := range doc.Units {
			if group := groups[u.ID]; group != "" {
				if previous := last[group]; previous != "" {
					parts.Moves[previous] = append(parts.Moves[previous], "later")
					parts.Moves[u.ID] = []string{"earlier"}
				}
				last[group] = u.ID
			}
		}
		return nil
	})
	return doc, editor, err
}

func (w *documentWrite) editableCopy() bool {
	if !w.frozen.Valid || snapshotRawNull(w.frozen.Raw) {
		return true
	}
	copy, valid := validSnapshotCopyJSON(w.frozen.Raw)
	return valid && copy.object["themes"] == nil
}

func (w *documentWrite) frameDefaults() ([]domain.DocumentUnit, error) {
	var render DocumentRenderContext
	if err := w.s.documentRenderTx(w.ctx, w.tx, w.request.ApplicationID, w.request.ProfileID, domain.DocumentKindCoverLetter, w.now, PDFStyle{}, &render); err != nil {
		return nil, err
	}
	labels := map[string]string{"sender": "Sender", "date": "Date", "recipient": "Recipient", "greeting": "Greeting", "sign-off": "Sign-off", "signature": "Signature"}
	saved := map[string]bool{}
	for _, u := range w.units {
		saved[u.ID] = true
	}
	var defaults []domain.DocumentUnit
	for _, part := range render.letterParts() {
		if label := labels[part.ID]; label != "" && !saved[part.ID] {
			text := render.defaultLetterPart(part.ID)
			if text != "" && len(utf16.Encode([]rune(text))) <= 2000 {
				defaults = append(defaults, domain.DocumentUnit{ID: part.ID, Label: label, Text: text})
			}
		}
	}
	return defaults, nil
}

// The read projection tolerates unknown fields. Before rewriting, check every
// object against the fields retained by that projection, including nested cuts.
func knownDocumentData(raw []byte, units []domain.DocumentUnit, trimmed jsonColumn, cuts []domain.TrimmedEntry) bool {
	knownUnit := func(fields domain.JSONObject, unit domain.DocumentUnit) bool {
		count := 3
		if unit.Unverified != nil {
			count++
		}
		if unit.Serves != nil {
			count++
			var lines []domain.JSONObject
			if json.Unmarshal(fields["serves"], &lines) != nil {
				return false
			}
			for _, line := range lines {
				if len(line) != 2 {
					return false
				}
			}
		}
		return len(fields) == count
	}
	var fields []domain.JSONObject
	if units == nil || json.Unmarshal(raw, &fields) != nil || len(fields) != len(units) {
		return false
	}
	for i, item := range fields {
		if !knownUnit(item, units[i]) {
			return false
		}
	}
	if !trimmed.Valid {
		return true
	}
	var omissions []domain.JSONObject
	if json.Unmarshal(trimmed.Raw, &omissions) != nil || len(omissions) != len(cuts) {
		return false
	}
	for i, item := range omissions {
		cut := cuts[i]
		if cut.Kind == "bullets" {
			if len(item) != 4 {
				return false
			}
			continue
		}
		count := 3
		if cut.ByHand != nil {
			count++
		}
		if cut.LessRelevant != nil {
			count++
		}
		var unit domain.JSONObject
		if len(item) != count || json.Unmarshal(item["unit"], &unit) != nil || !knownUnit(unit, *cut.Unit) {
			return false
		}
	}
	return true
}

func (w *documentWrite) beginDraftParts() error {
	if err := w.s.checkDraftWriters(w.ctx, w.tx, w.request.ApplicationID); err != nil {
		return err
	}
	if !reflect.DeepEqual(w.latestUnits, w.units) || !w.latestState.hasTrimmed || !reflect.DeepEqual(w.latestState.trimmed, w.trimmed) ||
		w.request.Kind == domain.DocumentKindResume && (!w.latestState.hasSkills || !reflect.DeepEqual(w.latestState.skills, w.layout.SkillsOf)) {
		return w.save(domain.VersionCauseByHand, baselineDetail, w.state())
	}
	return nil
}

func (w *documentWrite) changePart() error {
	if w.request.Kind != domain.DocumentKindResume && w.request.Kind != domain.DocumentKindCoverLetter {
		return ErrValidation
	}
	if err := w.beginDraftParts(); err != nil {
		return err
	}
	c := w.request.Change
	at := slices.IndexFunc(w.units, func(u domain.DocumentUnit) bool { return u.ID == c.UnitID })
	var detail string
	var err error
	switch c.Operation {
	case "leaveOut":
		var unit domain.DocumentUnit
		if at >= 0 && c.Expected == nil {
			unit = w.units[at]
		} else if at < 0 && c.Expected != nil && w.request.Kind == domain.DocumentKindCoverLetter {
			defaults, e := w.frameDefaults()
			if e != nil {
				return e
			}
			for _, u := range defaults {
				if u.ID == c.UnitID && u.Text == *c.Expected {
					unit = u
					break
				}
			}
			if unit.ID == "" {
				return ErrConflict
			}
		} else {
			return ErrConflict
		}
		if slices.ContainsFunc(w.trimmed, func(cut domain.TrimmedEntry) bool { return cut.Unit != nil && cut.Unit.ID == unit.ID }) {
			return ErrConflict
		}
		index := max(0, at)
		if w.request.Kind == domain.DocumentKindCoverLetter && paragraph(unit) {
			index = 0
			for _, u := range w.units[:at] {
				if paragraph(u) {
					index++
				}
			}
		}
		byHand := true
		w.trimmed = append(w.trimmed, domain.TrimmedEntry{Kind: "unit", Index: &index, Unit: &unit, ByHand: &byHand})
		if at >= 0 {
			w.units = append(w.units[:at], w.units[at+1:]...)
		}
		detail = "Left out the " + unitName(unit)
	case "putBack":
		detail, err = w.putBack(at)
	case "move":
		if at < 0 {
			return ErrConflict
		}
		detail = "Moved the " + unitName(w.units[at])
		err = w.movePart(at)
	case "addParagraph":
		if w.request.Kind != domain.DocumentKindCoverLetter || c.Text == nil || documentTrim(*c.Text) == "" || !validBasicText(*c.Text, 5000) {
			return ErrValidation
		}
		if c.UnitID == "greeting" {
			at = slices.IndexFunc(w.units, paragraph)
			if at < 0 {
				at = len(w.units)
			}
		} else if at >= 0 && paragraph(w.units[at]) {
			at++
		} else {
			return ErrConflict
		}
		id, e := randomid.New("paragraph:")
		if e != nil {
			return e
		}
		w.insertPart(at, domain.DocumentUnit{ID: id, Label: "Paragraph", Text: documentTrim(*c.Text)})
		w.orderLetter()
		detail = "Added a paragraph"
	default:
		return ErrValidation
	}
	if err != nil {
		return err
	}
	return w.finish(domain.VersionCauseByHand, detail, w.state(), true, c.Operation == "leaveOut" || c.Operation == "putBack")
}

func paragraph(unit domain.DocumentUnit) bool { return strings.HasPrefix(unit.ID, "paragraph:") }

func (w *documentWrite) insertPart(at int, unit domain.DocumentUnit) {
	w.units = append(w.units, domain.DocumentUnit{})
	copy(w.units[at+1:], w.units[at:])
	w.units[at] = unit
}

// Keep legacy, unprefixed body units and metadata when rebuilding the frame.
func (w *documentWrite) orderLetter() {
	var groups [7][]domain.DocumentUnit
	order := map[string]int{"sender": 0, "date": 1, "recipient": 2, "greeting": 3, "sign-off": 5, "signature": 6}
	for _, u := range w.units {
		i, ok := order[u.ID]
		if !ok {
			i = 4
		}
		groups[i] = append(groups[i], u)
	}
	w.units = w.units[:0]
	for _, group := range groups {
		w.units = append(w.units, group...)
	}
}

func (w *documentWrite) putBack(at int) (string, error) {
	c := w.request.Change
	if c.Index == nil || *c.Index < 0 || *c.Index >= len(w.trimmed) {
		return "", ErrConflict
	}
	i := *c.Index
	cut := w.trimmed[i]
	var detail string
	if u := cut.Unit; u != nil {
		if u.ID != c.UnitID || at >= 0 && !reflect.DeepEqual(*u, w.units[at]) {
			return "", ErrConflict
		}
		if at < 0 {
			index := min(*cut.Index, len(w.units))
			if w.request.Kind == domain.DocumentKindCoverLetter {
				index = len(w.units)
				if paragraph(*u) {
					place := 0
					for j, current := range w.units {
						if paragraph(current) {
							if place == *cut.Index {
								index = j
								break
							}
							place++
						}
					}
				}
			}
			w.insertPart(index, *u)
			if w.request.Kind == domain.DocumentKindCoverLetter {
				w.orderLetter()
			}
		}
		detail = "Put back the " + unitName(*u)
	} else {
		if at < 0 || *cut.UnitID != c.UnitID {
			return "", ErrConflict
		}
		u := &w.units[at]
		lines := []string{}
		seen := map[string]bool{"": true}
		for _, line := range strings.Split(u.Text, "\n") {
			if line != "" {
				lines = append(lines, line)
			}
			seen[line] = true
		}
		for _, line := range *cut.Lines {
			if !seen[line] {
				lines = append(lines, line)
			}
		}
		u.Text = strings.Join(lines, "\n")
		count := "a bullet"
		if len(*cut.Lines) > 1 {
			count = fmt.Sprintf("%d bullets", len(*cut.Lines))
		}
		detail = "Put back " + count + " in the " + unitName(*u)
	}
	w.trimmed = append(w.trimmed[:i], w.trimmed[i+1:]...)
	if len(w.trimmed) == 0 {
		w.trimmed = nil
	}
	return detail, nil
}

// The client does not decide whether two roles or custom items belong to
// the same section. Resolve that from the draft's own profile or the live one.
func (w *documentWrite) partGroups() (map[string]string, error) {
	groups := map[string]string{}
	var roles, custom bool
	for _, unit := range w.units {
		if w.request.Kind == domain.DocumentKindCoverLetter {
			if paragraph(unit) {
				groups[unit.ID] = "paragraph"
			}
			continue
		}
		prefix, _, ok := strings.Cut(unit.ID, ":")
		if !ok {
			continue
		}
		switch prefix {
		case "project", "education", "certification", "publication":
			groups[unit.ID] = prefix
		case "experience":
			roles = true
			groups[unit.ID] = prefix
		case "custom-inline", "custom-entry", "custom-line":
			custom = true
		}
	}
	if !roles && !custom {
		return groups, nil
	}
	profile, _, _, own := readExistingSnapshot(w.frozen)
	if !own {
		var err error
		if roles {
			profile.Experience, err = w.s.loadSnapshotExperienceTx(w.ctx, w.tx, w.request.ProfileID)
			if err != nil {
				return nil, err
			}
		}
		if custom {
			profile.CustomSections, err = w.s.loadSnapshotCustomSectionsTx(w.ctx, w.tx, w.request.ProfileID)
			if err != nil {
				return nil, err
			}
		}
	}
	for _, role := range profile.Experience {
		if role.Volunteering {
			groups["experience:"+role.ID] = "volunteering"
		}
	}
	for _, section := range profile.CustomSections {
		key := "custom:" + section.ID
		groups["custom-inline:"+section.ID] = key
		for _, item := range section.Items {
			groups["custom-entry:"+item.ID] = key
			groups["custom-line:"+item.ID] = key
		}
	}
	return groups, nil
}

func (w *documentWrite) movePart(at int) error {
	unit := w.units[at]
	groups, err := w.partGroups()
	if err != nil {
		return err
	}
	group := groups[unit.ID]
	same := func(u domain.DocumentUnit) bool { return groups[u.ID] == group }
	if group == "" {
		return ErrConflict
	}
	step := 1
	if w.request.Change.Direction == "earlier" {
		step = -1
	} else if w.request.Change.Direction != "later" {
		return ErrValidation
	}
	for j := at + step; j >= 0 && j < len(w.units); j += step {
		if !same(w.units[j]) {
			continue
		}
		if step < 0 {
			copy(w.units[j+1:at+1], w.units[j:at])
		} else {
			// As in unitMoved, insert before the following peer, or just
			// after the last one. Unrelated sections can be interleaved.
			for next := j + 1; next < len(w.units); next++ {
				if same(w.units[next]) {
					j = next - 1
					break
				}
			}
			copy(w.units[at:j], w.units[at+1:j+1])
		}
		w.units[j] = unit
		return nil
	}
	return ErrConflict
}
