package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

const baselineDetail = "Kept it as it was, with what was changed by hand until then"

// A rewrite re-serializes the whole array, including unrelated units.
func rewriteUnits(raw []byte) []domain.DocumentUnit {
	units := domain.ParseDocumentUnits(raw)
	if !knownDocumentData(raw, units, jsonColumn{}, nil) {
		return nil
	}
	return units
}

// Multiple manual versions can leave the history clock ahead of the document.
func (s *Store) rewriteVersionTime(ctx context.Context, tx *sql.Tx, id string, revision time.Time) (time.Time, error) {
	var latest nullTimestamp
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT (SELECT "createdAt" FROM "DocumentVersion"
		WHERE "documentId"=? ORDER BY "createdAt" DESC LIMIT 1)`), id).Scan(&latest)
	if err != nil {
		return time.Time{}, err
	}
	if latest.Valid && latest.Time.After(revision) {
		revision = latest.Time
	}
	return revision.Add(time.Millisecond), nil
}

// documentWrite exists for one transaction attempt only. Re-read both
// revisions and all version state after a serialization failure.
type documentWrite struct {
	sentCopy                 bool
	s                        *Store
	tx                       *sql.Tx
	ctx                      context.Context
	request                  domain.DocumentChangeRequest
	now                      time.Time
	appRevision, docRevision timestamp
	sections, frozen         jsonColumn
	rawUnits, rawTrimmed     jsonColumn
	units                    []domain.DocumentUnit
	trimmed                  []domain.TrimmedEntry
	layout                   snapshotSectionLayout
	ownLayout                bool
	versionTime              time.Time
	groupBaseline            time.Time
	generator                *string
	updateWrittenWith        bool
	latestUnits              []domain.DocumentUnit
	latestState              versionState
}

func (s *Store) ChangeDocument(ctx context.Context, token string, r domain.DocumentChangeRequest, now time.Time) (bool, error) {
	key, operation, err := r.Receipt(token)
	if err != nil {
		return false, err
	}
	var replayed bool
	var locks transactionLocks
	if r.Kind == domain.DocumentKindEmail {
		locks = s.lockEmailWriters
	}
	err = s.applicationTransactionWithLocks(ctx, locks, func(tx *sql.Tx) error {
		w := documentWrite{s: s, tx: tx, ctx: ctx, request: r, now: now}
		if err := w.lockTarget(token); err != nil {
			return err
		}
		var err error
		replayed, err = s.bindMobileReceipt(ctx, tx, token, key, operation, r.DocumentID, now)
		if err != nil || replayed {
			return err
		}
		if err := w.checkRevision(); err != nil {
			return err
		}
		if r.Kind == domain.DocumentKindEmail && r.Change.Operation != "undoEmailRewrite" {
			if err := s.checkDraftWriters(ctx, tx, r.ApplicationID); err != nil {
				return err
			}
		}
		switch r.Change.Operation {
		case "edit":
			return w.edit()
		case "restore":
			if err := w.restore(); err != errAlreadyCurrent {
				return err
			}
			return ErrConflict
		case "undoRewrite":
			return w.undoRewrite(token)
		case "undoEmailRewrite":
			return w.undoEmailRewrite(token)
		case "leaveOut", "putBack", "move", "addParagraph":
			return w.changePart()
		default:
			return ErrValidation
		}
	})
	return replayed && err == nil, err
}

func (w *documentWrite) row(query string, args ...any) *sql.Row {
	return w.tx.QueryRowContext(w.ctx, w.s.rebind(query), args...)
}

func (w *documentWrite) exec(query string, args ...any) (sql.Result, error) {
	return w.tx.ExecContext(w.ctx, w.s.rebind(query), args...)
}

// Lock in the bridge writer's order: application, identity, document.
// The receipt is committed with the write and checked before any freshness
// checks, but never before checking current ownership and visibility.
func (w *documentWrite) lockTarget(token string) error {
	r := w.request
	lock := ""
	if w.s.dialect == DialectPostgres {
		lock = " FOR UPDATE"
	} else {
		// Acquire SQLite's writer lock before reading a snapshot.
		if _, err := w.exec(`UPDATE "Application" SET id=id WHERE id=?`, r.ApplicationID); err != nil {
			return err
		}
	}
	scope := `SELECT "updatedAt",sections,frozen FROM "Application"
		WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false`
	if r.Change.DraftPart() {
		scope += ` AND status='DRAFT' AND "sentAt" IS NULL`
	}
	err := w.row(scope+lock,
		r.ApplicationID, r.ProfileID).Scan(&w.appRevision, &w.sections, &w.frozen)
	if err != nil {
		return notFoundOrWrap("application", err)
	}
	if err = w.s.requireWritableToken(w.ctx, w.tx, token, w.now); err != nil {
		return err
	}
	err = w.row(`SELECT "updatedAt",units,trimmed FROM "Document"
		WHERE id=? AND "applicationId"=? AND kind=?`+lock, r.DocumentID, r.ApplicationID, string(r.Kind)).Scan(&w.docRevision, &w.rawUnits, &w.rawTrimmed)
	if err != nil {
		return notFoundOrWrap("document", err)
	}
	return nil
}

func (w *documentWrite) checkRevision() error {
	r := w.request
	lock := ""
	if w.s.dialect == DialectPostgres {
		lock = " FOR UPDATE"
	}
	var phase string
	err := w.row(`SELECT phase FROM "MobileRegenerationAttempt" WHERE "applicationId"=? AND kind='DOCUMENT_AI'
		AND "unitId"='application' AND "supersededAt" IS NULL`+lock, r.ApplicationID).Scan(&phase)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if (err == nil && phase != "SUCCEEDED") || !w.appRevision.Time.Equal(r.ExpectedApplicationRevision) || !w.docRevision.Time.Equal(r.ExpectedDocumentRevision) {
		return ErrConflict
	}
	w.units = domain.ParseDocumentUnits(w.rawUnits.Raw)
	w.trimmed = domain.ParseTrimmedEntries(w.rawTrimmed.Raw)
	if !knownDocumentData(w.rawUnits.Raw, w.units, w.rawTrimmed, w.trimmed) {
		return ErrConflict
	}
	w.layout, w.ownLayout = validSnapshotSectionLayoutJSON(w.sections.Raw)
	if r.Kind == domain.DocumentKindResume && w.sections.Valid && !snapshotRawNull(w.sections.Raw) && !w.ownLayout {
		return ErrConflict
	}
	if r.Change.DraftPart() && !w.editableCopy() {
		return ErrConflict
	}
	return w.readLatest()
}

func (w *documentWrite) readLatest() error {
	r := w.request
	var latestID string
	var created timestamp
	var units, state jsonColumn
	var previous nullTimestamp
	err := w.row(`SELECT id,"createdAt",units,state,
		(SELECT "createdAt" FROM "DocumentVersion" WHERE "documentId"=? ORDER BY "createdAt" DESC LIMIT 1 OFFSET 1) AS previous
		FROM "DocumentVersion" WHERE "documentId"=? ORDER BY "createdAt" DESC LIMIT 1`, r.DocumentID, r.DocumentID).
		Scan(&latestID, &created, &units, &state, &previous)
	if errors.Is(err, sql.ErrNoRows) {
		if r.ExpectedLatestVersionID != nil {
			return ErrConflict
		}
		return nil
	}
	if err != nil {
		return err
	}
	if r.ExpectedLatestVersionID == nil || latestID != *r.ExpectedLatestVersionID || (previous.Valid && created.Time.Equal(previous.Time)) {
		return ErrConflict
	}
	w.versionTime = created.Time
	w.latestUnits = domain.ParseDocumentUnits(units.Raw)
	if w.latestUnits == nil {
		return ErrConflict
	}
	w.latestState = readVersionState(state)
	return nil
}

const unitSpace = `[\t\v\f\r \p{Z}\x{feff}]`

var bulletMarker = regexp.MustCompile(`^` + unitSpace + `*(?:[-*•·]|[0-9]+[.)])` + unitSpace + `+`)
var paragraphSuffix = regexp.MustCompile(`\bparagraph$`)

func cleanUnitText(id, text string) string {
	if !strings.HasPrefix(id, "experience:") && !strings.HasPrefix(id, "project:") && !strings.HasPrefix(id, "custom-entry:") {
		return documentTrim(text)
	}
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if clean := documentTrim(bulletMarker.ReplaceAllString(line, "")); clean != "" {
			lines = append(lines, clean)
		}
	}
	return strings.Join(lines, "\n")
}

func unitName(unit domain.DocumentUnit) string {
	label := documentTrim(unit.Label)
	for _, prefix := range []string{"experience:", "project:", "education:", "certification:", "publication:", "custom-"} {
		if strings.HasPrefix(unit.ID, prefix) {
			if label == "" {
				return "entry"
			}
			return label
		}
	}
	label = strings.ToLower(label)
	if strings.HasPrefix(unit.ID, "paragraph:") {
		if label == "" {
			return "paragraph"
		}
		if !paragraphSuffix.MatchString(label) {
			return label + " paragraph"
		}
	}
	if label == "" {
		return "part"
	}
	return label
}

func (w *documentWrite) edit() error {
	c := w.request.Change
	if c.Text == nil || c.Expected == nil || c.UnitID == "" {
		return ErrValidation
	}
	clean := cleanUnitText(c.UnitID, *c.Text)
	if clean == "" && !(w.request.Kind == domain.DocumentKindEmail && c.UnitID == "to") {
		return ErrValidation
	}
	for i, u := range w.units {
		if u.ID != c.UnitID {
			continue
		}
		if u.Text != *c.Expected {
			return ErrConflict
		}
		if u.Text == clean && u.Unverified == nil {
			return nil
		}
		state := w.state()
		if !reflect.DeepEqual(w.latestUnits, w.units) {
			if err := w.save(domain.VersionCauseByHand, baselineDetail, state); err != nil {
				return err
			}
		}
		w.units[i].Text = clean
		w.units[i].Unverified = nil
		return w.finish(domain.VersionCauseByHand, "Edited the "+unitName(u), state, true, false)
	}
	return ErrNotFound
}

func (w *documentWrite) state() map[string]any {
	state := map[string]any{"trimmed": w.trimmed}
	if w.request.Kind == domain.DocumentKindResume {
		state["skillsOf"] = w.layout.SkillsOf
	}
	return state
}

func (w *documentWrite) save(cause domain.VersionCause, detail string, state map[string]any) error {
	id, err := randomid.New("ver_")
	if err != nil {
		return err
	}
	units, err := json.Marshal(w.units)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	detail, _ = snapshotTruncateJSONUnits(utf16.Encode([]rune(documentTrim(detail))), 200)
	w.versionTime = nextEntryRevision(w.now, w.versionTime)
	j := w.s.jsonPlaceholder()
	_, err = w.exec(`INSERT INTO "DocumentVersion" (id,"documentId",units,cause,detail,state,"createdAt","writtenWith")
		VALUES (?, ?, `+j+`, ?, ?, `+j+`, ?,?)`, id, w.request.DocumentID, string(units), string(cause), detail, string(encoded), timestampArg(w.s.dialect, w.versionTime), w.generator)
	return err
}

// First-send approval binds the application revision. Use the revision read
// under the application lock, even if a restore has already advanced it.
func (s *Store) advanceUnsentRevision(ctx context.Context, tx *sql.Tx, app, profile string, previous, now time.Time) error {
	_, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET "updatedAt"=? WHERE id=? AND "profileId"=? AND "sentAt" IS NULL`),
		timestampArg(s.dialect, nextEntryRevision(now, previous)), app, profile)
	return err
}

func (w *documentWrite) finish(cause domain.VersionCause, detail string, state map[string]any, unitsChanged, trimChanged bool) error {
	if err := w.s.advanceUnsentRevision(w.ctx, w.tx, w.request.ApplicationID, w.request.ProfileID, w.appRevision.Time, w.now); err != nil {
		return err
	}
	j := w.s.jsonPlaceholder()
	query := `UPDATE "Document" SET "updatedAt"=?`
	args := []any{timestampArg(w.s.dialect, nextEntryRevision(w.now, w.docRevision.Time))}
	if w.updateWrittenWith {
		query += `,"writtenWith"=?`
		args = append(args, w.generator)
	}
	if unitsChanged {
		units, err := json.Marshal(w.units)
		if err != nil {
			return err
		}
		query += `,units=` + j
		args = append(args, string(units))
	}
	if trimChanged {
		query += `,trimmed=` + j
		var value any
		if len(w.trimmed) > 0 {
			raw, err := json.Marshal(w.trimmed)
			if err != nil {
				return err
			}
			value = string(raw)
		}
		args = append(args, value)
	}
	id := w.request.DocumentID
	if err := checkProfileInsert(w.exec(query+` WHERE id=?`, append(args, id)...)); err != nil {
		return err
	}
	if err := w.save(cause, detail, state); err != nil {
		return err
	}
	_, err := w.exec(`DELETE FROM "DocumentVersion" WHERE "documentId"=? AND id NOT IN
		(SELECT id FROM "DocumentVersion" WHERE "documentId"=? ORDER BY "createdAt" DESC,id DESC LIMIT 50)`, id, id)
	return err
}
