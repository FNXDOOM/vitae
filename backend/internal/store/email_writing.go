package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Only paragraphs are included in the prompt. The startup address is used
// locally after completion and is never part of the provider request.
type EmailInputs struct {
	Paragraphs     []string
	StartupAddress string
	PriorGenerator *string
}

func (input EmailInputs) hash(original []byte) (string, error) {
	return domain.CanonicalMobileJSONHash([]any{input, string(original)})
}

func validEmailTrimmed(trimmed jsonColumn) bool {
	return !trimmed.Valid || snapshotRawNull(trimmed.Raw) || bytes.Equal(bytes.TrimSpace(trimmed.Raw), []byte("[]"))
}

func (s *Store) lockEmailSources(ctx context.Context, tx *sql.Tx) error {
	if err := s.lockEmailWriters(ctx, tx); err != nil {
		return err
	}
	if s.dialect == DialectPostgres {
		// Also fence inserts when the letter or startup link is absent.
		_, err := tx.ExecContext(ctx, `LOCK TABLE "Document","Startup" IN SHARE MODE NOWAIT`)
		if err != nil {
			return emailLockError(err)
		}
	}
	return nil
}

func (s *Store) emailInputs(ctx context.Context, tx *sql.Tx, scope domain.DocumentJobScope) (EmailInputs, error) {
	var input EmailInputs
	var letter, addresses jsonColumn
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT units FROM "Document" WHERE "applicationId"=? AND kind='COVER_LETTER'`), scope.ApplicationID).Scan(&letter)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return input, err
	}
	if err == nil {
		units := rewriteUnits(letter.Raw)
		if units == nil {
			return input, ErrConflict
		}
		for _, u := range units {
			if strings.HasPrefix(u.ID, "paragraph:") {
				input.Paragraphs = append(input.Paragraphs, u.Text)
			}
		}
	}
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT "writtenWith" FROM "Document" WHERE "applicationId"=? AND kind='EMAIL'`), scope.ApplicationID).Scan(&input.PriorGenerator)
	if err == nil {
		// Existing drafts keep their recipient. Do not load startup contacts.
		return input, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return input, err
	}
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT emails FROM "Startup" WHERE "applicationId"=? AND ("profileId" IS NULL OR "profileId"=?)`), scope.ApplicationID, scope.ProfileID).Scan(&addresses)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return input, err
	}
	if err == nil {
		input.StartupAddress = startupAddress(addresses.Raw)
	}
	return input, nil
}

var draftAddress = regexp.MustCompile(`^[a-zA-Z0-9.!#$%&'*+/=?^_{|}~-]{1,64}@([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,63}$`)
var postingTokens = regexp.MustCompile(`[^\s\p{Z}<>()[\],;:"]+`)

func validDraftAddress(address string) bool {
	return len(address) <= 254 && !strings.HasPrefix(address, ".") && !strings.Contains(address, "..") &&
		!strings.Contains(address, ".@") && draftAddress.MatchString(address)
}

func startupAddress(raw []byte) string {
	var entries []struct{ Email, Label string }
	if json.Unmarshal(raw, &entries) != nil {
		return ""
	}
	best, chosen := 4, ""
	for _, entry := range entries {
		if len(entry.Email) > 200 || !validDraftAddress(entry.Email) {
			return ""
		}
		rank := 2
		switch entry.Label {
		case "Hiring":
			rank = 0
		case "Founders":
			rank = 1
		case "Person":
			rank = 3
		}
		if rank < best {
			best, chosen = rank, entry.Email
		}
	}
	return chosen
}

// Compare a complete address token, not a suffix of another mailbox.
func postedRecipient(name, address, posting string) string {
	address = strings.TrimSpace(address)
	if len(address) >= 7 && strings.EqualFold(address[:7], "mailto:") {
		address = address[7:]
	}
	if !validDraftAddress(address) {
		return ""
	}
	for _, token := range postingTokens.FindAllString(posting, -1) {
		token = strings.TrimSuffix(token, ".")
		if !strings.EqualFold(address, token) || !validDraftAddress(token) {
			continue
		}
		name = strings.Join(strings.Fields(name), " ")
		if name != "" && validBasicText(name, 200) && !strings.ContainsAny(name, "<>\",;@") && strings.Contains(strings.ToLower(posting), strings.ToLower(name)) {
			return name + " <" + token + ">"
		}
		return token
	}
	return ""
}

func (s *Store) completeEmail(ctx context.Context, tx *sql.Tx, execution DocumentExecution, source checkedDocument, answer DocumentAnswer, now time.Time, result *DocumentOutcome) error {
	if execution.Scope.Kind != domain.DocumentKindEmail || len(answer.Units) != 2 || answer.Units[0].ID != "subject" || answer.Units[1].ID != "body" ||
		answer.ThemeID != "" || len(answer.Trimmed) != 0 || answer.Tone != "" || len(answer.Edits) != 0 || !bytes.Equal(source.units.Raw, execution.OriginalUnits) {
		return ErrConflict
	}
	for _, u := range answer.Units {
		if !validEmailEdit(u.ID, u.Text) || documentTrim(u.Text) == "" || u.Serves != nil {
			return ErrValidation
		}
	}
	recipient := domain.DocumentUnit{ID: "to", Label: "Recipient"}
	if execution.Original == nil {
		recipient.Text = postedRecipient(answer.ContactName, answer.ContactEmail, execution.PostingText)
		if recipient.Text == "" {
			recipient.Text = execution.Email.StartupAddress
		}
		answer.Units = append([]domain.DocumentUnit{recipient}, answer.Units...)
		return s.completeDocumentCreate(ctx, tx, execution, source, answer, now, result)
	}
	// A rewrite keeps the saved recipient, including an intentionally blank
	// field, and the previous version can be restored through normal history.
	before := rewriteUnits(source.units.Raw)
	if !editableEmail(before) || !validEmailTrimmed(source.trimmed) {
		return ErrConflict
	}
	recipient, _ = findUnit(before, "to")
	id := execution.Original.ID
	revision, err := domain.ParseDocumentRevision(execution.Original.Revision)
	if err != nil {
		return err
	}
	state := map[string]any{"trimmed": nil}
	if err := s.preserveEmailDraft(ctx, tx, id, before, state, revision); err != nil {
		return err
	}
	head, err := s.rewriteVersionTime(ctx, tx, id, revision)
	if err != nil {
		return err
	}
	w := documentWrite{s: s, ctx: ctx, tx: tx, now: now, versionTime: head, appRevision: timestamp{source.appRevision}, docRevision: timestamp{revision},
		request: domain.DocumentChangeRequest{DocumentID: id, Kind: domain.DocumentKindEmail, ApplicationID: execution.Scope.ApplicationID, ProfileID: execution.Scope.ProfileID},
		units:   append([]domain.DocumentUnit{recipient}, answer.Units...), generator: &answer.PromptVersion, updateWrittenWith: true}
	if err := w.finish(domain.VersionCauseWritten, "", state, true, false); err != nil {
		return err
	}
	pair, err := w.emailVersionPair()
	if err != nil {
		return err
	}
	digest, err := pair.binding(execution.Scope.JobID, execution.Email.PriorGenerator)
	if err != nil {
		return err
	}
	data, err := json.Marshal(emailRewriteResult{ApplicationID: execution.Scope.ApplicationID, UndoBinding: digest, PriorGenerator: execution.Email.PriorGenerator})
	if err != nil {
		return err
	}
	if err := s.commitDocumentAttempt(ctx, tx, execution, data, now); err != nil {
		return err
	}
	result.DocumentID = id
	return nil
}
