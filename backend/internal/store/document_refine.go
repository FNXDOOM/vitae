package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

func (s *Store) completeDocumentRefine(ctx context.Context, tx *sql.Tx, execution DocumentExecution, source checkedDocument, answer DocumentAnswer, now time.Time, result *DocumentOutcome) error {
	if execution.Original == nil || !source.units.Valid || documentTrim(answer.Reply) == "" || containsNUL(answer.Reply) || answer.Tone != "" && (execution.Scope.Kind != domain.DocumentKindCoverLetter || execution.TargetUnitID != "") {
		return ErrValidation
	}
	var previousTone string
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT tone FROM "Application" WHERE id=?`), execution.Scope.ApplicationID).Scan(&previousTone); err != nil {
		return err
	}
	if answer.Tone != "" && !validDocumentTone(answer.Tone) {
		return ErrValidation
	}
	if answer.Tone == previousTone {
		answer.Tone = ""
	}
	var docRevision timestamp
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT "updatedAt" FROM "Document" WHERE id=? AND "applicationId"=? AND kind=?`), execution.Original.ID, execution.Scope.ApplicationID, string(execution.Scope.Kind)).Scan(&docRevision); err != nil {
		return err
	}
	if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "ChatMessage" SET id=id WHERE id=? AND "applicationId"=? AND role='USER' AND text=?`), execution.MessageID, execution.Scope.ApplicationID, execution.Request)); err != nil {
		return err
	}
	units := rewriteUnits(source.units.Raw)
	original := rewriteUnits(execution.OriginalUnits)
	if units == nil || original == nil {
		return ErrConflict
	}
	claimed := make(map[string]domain.DocumentUnit, len(original))
	for _, u := range original {
		claimed[u.ID] = u
	}
	before, err := json.Marshal(units)
	if err != nil {
		return err
	}
	var leftAlone []string
	appliedReferences := make([]refinedReference, 0, len(answer.Edits))
	appliedEdits := make([]savedChatEdit, 0, len(answer.Edits))
	seen := map[string]bool{}
	for _, edit := range answer.Edits {
		if edit.Document != execution.Scope.Kind || seen[edit.UnitID] || !EditableRefinementUnit(edit.UnitID) || execution.TargetUnitID != "" && edit.UnitID != execution.TargetUnitID {
			return ErrConflict
		}
		seen[edit.UnitID] = true
		found := -1
		for index := range units {
			if units[index].ID == edit.UnitID {
				found = index
				break
			}
		}
		if found < 0 {
			continue
		}
		// An unchanged suggestion must not clear verification or line metadata,
		// create a version, or make this reply eligible for undo.
		edit.Text = documentTrim(edit.Text)
		if edit.Text == "" || edit.Text == edit.PreviousText {
			continue
		}
		if !validBasicText(edit.Text, 50000) {
			return ErrValidation
		}
		if edit.Document == domain.DocumentKindEmail && !validEmailEdit(edit.UnitID, edit.Text) {
			return ErrValidation
		}
		// A verification or line-mapping change is also a concurrent edit,
		// even if an older writer left the document timestamp untouched.
		if units[found].Text != edit.PreviousText || !reflect.DeepEqual(units[found], claimed[edit.UnitID]) {
			leftAlone = append(leftAlone, unitName(units[found]))
			continue
		}
		appliedReferences = append(appliedReferences, refinedReference{Document: edit.Document, UnitID: edit.UnitID})
		appliedEdits = append(appliedEdits, applyRefinementEdit(&units[found], edit))
	}
	note := ""
	if len(leftAlone) > 0 {
		note = " I left " + humanSeries(leftAlone) + " as " + map[bool]string{true: "it is: it", false: "they are: they"}[len(leftAlone) == 1] + " changed while I was working."
	}
	after, err := json.Marshal(units)
	if err != nil {
		return err
	}
	changed := string(before) != string(after)
	if changed {
		revision := nextEntryRevision(now, docRevision.Time)
		// CompleteDocument already holds the SQLite writer lock when
		// checkDocumentSource compares the decoded revision. A text predicate
		// here would reject equivalent Z, offset and Unix millisecond rows.
		query := `UPDATE "Document" SET units=` + s.jsonPlaceholder() + `,"updatedAt"=? WHERE id=? AND "applicationId"=? AND kind=?`
		args := []any{string(after), timestampArg(s.dialect, revision), execution.Original.ID, execution.Scope.ApplicationID, string(execution.Scope.Kind)}
		if s.dialect == DialectPostgres {
			query += ` AND "updatedAt"=?`
			args = append(args, docRevision.Time)
		}
		if err := oneRow(tx.ExecContext(ctx, s.rebind(query), args...)); err != nil {
			return err
		}
		state := map[string]any{"trimmed": nil}
		if source.trimmed.Valid && len(strings.TrimSpace(string(source.trimmed.Raw))) > 0 && string(source.trimmed.Raw) != "[]" {
			state["trimmed"] = json.RawMessage(source.trimmed.Raw)
		}
		if execution.Scope.Kind == domain.DocumentKindResume {
			layout, _ := validSnapshotSectionLayoutJSON(source.sections.Raw)
			state["skillsOf"] = layout.SkillsOf
		}
		stateJSON, err := json.Marshal(state)
		if err != nil {
			return err
		}
		if execution.Scope.Kind == domain.DocumentKindEmail {
			if err := s.preserveEmailDraft(ctx, tx, execution.Original.ID, rewriteUnits(before), state, revision); err != nil {
				return err
			}
		}
		versionID, err := randomid.New("ver_")
		if err != nil {
			return err
		}
		detail, _ := snapshotTruncateJSONUnits(utf16.Encode([]rune(execution.Request)), 200)
		versionTime, err := s.rewriteVersionTime(ctx, tx, execution.Original.ID, revision)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "DocumentVersion" (id,"documentId",units,cause,detail,state,"writtenWith","createdAt")
			VALUES (?,?,`+s.jsonPlaceholder()+`,'REFINED',?,`+s.jsonPlaceholder()+`,?,?)`), versionID, execution.Original.ID, string(after), detail, string(stateJSON), answer.PromptVersion, timestampArg(s.dialect, versionTime)); err != nil {
			return err
		}
	}
	if answer.Tone != "" {
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET tone=? WHERE id=?`), answer.Tone, execution.Scope.ApplicationID); err != nil {
			return err
		}
	}
	if changed || (answer.Tone != "" && answer.Tone != previousTone) {
		if err := s.advanceUnsentRevision(ctx, tx, execution.Scope.ApplicationID, execution.Scope.ProfileID, source.appRevision, now); err != nil {
			return err
		}
	}
	if changed {
		if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM "DocumentVersion" WHERE "documentId"=? AND id NOT IN
			(SELECT id FROM "DocumentVersion" WHERE "documentId"=? ORDER BY "createdAt" DESC,id DESC LIMIT 50)`), execution.Original.ID, execution.Original.ID); err != nil {
			return err
		}
	}
	answer.Reply += note
	return s.saveRefinementReply(ctx, tx, execution, answer, now, result, appliedReferences, appliedEdits, previousTone)
}

func applyRefinementEdit(unit *domain.DocumentUnit, edit DocumentEdit) savedChatEdit {
	edit.PreviousUnverified = unit.Unverified
	lines := &chatLineHistory{Before: unit.Serves}
	updateServesAfterEdit(unit, edit.Text, edit.Serves)
	lines.After = unit.Serves
	unit.Text, unit.Unverified = edit.Text, edit.Unverified
	return savedChatEdit{DocumentEdit: edit, Lines: lines}
}

func (s *Store) saveRefinementReply(ctx context.Context, tx *sql.Tx, execution DocumentExecution, answer DocumentAnswer, now time.Time, result *DocumentOutcome, appliedReferences []refinedReference, appliedEdits []savedChatEdit, previousTone string) error {
	editsJSON, err := json.Marshal(appliedEdits)
	if err != nil {
		return err
	}
	var editPayload any
	if len(appliedEdits) > 0 {
		if parseChatEdits(editsJSON) == nil {
			return ErrValidation
		}
		editPayload = string(editsJSON)
	}
	prefix := "chat_"
	if execution.Scope.Kind == domain.DocumentKindEmail {
		prefix = emailReplyPrefix
	} else if execution.Scope.Kind == DocumentSetScope {
		prefix = setReplyPrefix
	}
	messageID, err := randomid.New(prefix)
	if err != nil {
		return err
	}
	var undoTone any
	if answer.Tone != "" {
		undoTone = previousTone
	}
	stamp, err := s.nextChatTime(ctx, tx, execution.Scope.ApplicationID, now)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "ChatMessage" (id,"applicationId",role,text,edits,"previousTone","writtenWith","createdAt")
		VALUES (?,?,'AI',?,`+s.jsonPlaceholder()+`,?,?,?)`), messageID, execution.Scope.ApplicationID, answer.Reply, editPayload, undoTone, answer.PromptVersion, timestampArg(s.dialect, stamp)); err != nil {
		return err
	}
	response, err := json.Marshal(struct {
		MessageID string             `json:"messageId"`
		Edited    []refinedReference `json:"edited"`
	}{messageID, appliedReferences})
	if err != nil {
		return err
	}
	if err := s.commitDocumentAttempt(ctx, tx, execution, response, now); err != nil {
		return err
	}
	result.MessageID, result.Edited = messageID, len(appliedReferences)
	return nil
}

type refinedReference struct {
	Document domain.DocumentKind `json:"document"`
	UnitID   string              `json:"unitId"`
}

func validDocumentTone(value string) bool {
	switch value {
	case "WARM", "DIRECT", "FORMAL":
		return true
	default:
		return false
	}
}

// updateServesAfterEdit retains requirements only for lines that remain and
// applies new mappings only to lines that did not exist before the edit.
func updateServesAfterEdit(unit *domain.DocumentUnit, text string, mappings *[]string) {
	newLines := map[string]bool{}
	for _, line := range cleanLines(text) {
		newLines[line] = true
	}
	oldLines := map[string]bool{}
	for _, line := range cleanLines(unit.Text) {
		oldLines[line] = true
	}
	serves := []domain.DocumentUnitServes{}
	if unit.Serves != nil {
		for _, item := range *unit.Serves {
			if newLines[item.Line] {
				serves = append(serves, item)
			}
		}
	}
	if mappings != nil {
		for _, line := range cleanLines(text) {
			if len(*mappings) > 0 && !oldLines[line] {
				serves = append(serves, domain.DocumentUnitServes{Line: line, Requirements: append([]string(nil), (*mappings)...)})
			}
		}
	}
	if len(serves) > 0 {
		unit.Serves = &serves
	} else {
		unit.Serves = nil
	}
}

func cleanLines(raw string) []string {
	result := []string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimFunc(line, func(r rune) bool { return r == '\ufeff' || r == '\t' || r == '\r' || r == ' ' || r == '\u00a0' })
		if line != "" {
			result = append(result, line)
		}
	}
	return result
}

func humanSeries(values []string) string {
	if len(values) == 1 {
		return "the " + values[0]
	}
	return "the " + strings.Join(values[:len(values)-1], ", the ") + " and the " + values[len(values)-1]
}
