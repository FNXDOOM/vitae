package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const WriteMessage DocumentOperation = "writeMessage"
const MessageScope domain.DocumentKind = "MESSAGE_DRAFT"

func (s *Store) WithMessageWriting() *Store {
	scoped := *s
	scoped.messageWriting = true
	return &scoped
}

type MessageCommand struct {
	Kind     string `json:"kind"`
	Revision string `json:"revision"`
}

func (c *MessageCommand) valid() bool {
	if c == nil || (c.Kind != "follow-up" && c.Kind != "accept" && c.Kind != "more" && c.Kind != "decline") {
		return false
	}
	return c.Revision == "" || len(c.Revision) == 64 && strings.Trim(c.Revision, "0123456789abcdef") == ""
}

type MessageInputs struct {
	Command                                  MessageCommand
	Title, Role, Sent, Salary, Start, Posted string
	Recipient, SourceHash                    string
}

func messageJob(id string) bool {
	return strings.HasPrefix(id, "job_msg_") || strings.HasPrefix(id, "job_web_msg_")
}

func (in documentJobInput) validMessage(id string) bool {
	return messageJob(id) && in.MobileScope.Kind == MessageScope && in.MobileScope.Original == nil && in.Message.valid() && len(in.MessageHash) == 64 &&
		string(in.Kind) == in.Message.Kind && in.Request == "" && in.Target == nil && in.Mode == "" && in.Viewing == "" && in.MessageID == "" && in.Originals == nil && in.DocumentsHash == "" && in.HistoryHash == "" && in.EmailHash == "" && in.InterviewHash == "" && in.InterviewID == ""
}

func (s *Store) lockMessageSources(ctx context.Context, tx *sql.Tx) error {
	if s.dialect != DialectPostgres {
		return nil
	}
	if err := s.lockEmailWriters(ctx, tx); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `LOCK TABLE "Offer","Document","Setting" IN SHARE MODE NOWAIT`)
	return emailLockError(err)
}

func (s *Store) messageInputs(ctx context.Context, tx *sql.Tx, scope domain.DocumentJobScope, cmd *MessageCommand, now time.Time) (MessageInputs, error) {
	var m MessageInputs
	if !s.messageWriting || scope.Kind != MessageScope || !cmd.valid() {
		return m, ErrUnauthorized
	}
	m.Command = *cmd
	var updated timestamp
	var sent nullTimestamp
	var status, zone, posted string
	var frozen, extracted jsonColumn
	var language, company, location, posting string
	var busy bool
	app := scope.ApplicationID
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT frozen,extracted,language,company,location,"postingText",
 status,title,role,salary,"sentAt","updatedAt",COALESCE((SELECT value FROM "Setting" WHERE "key"='browserTimeZone'),''),
 EXISTS(SELECT 1 FROM "Job" WHERE ("applicationId"=? OR "key"=?) AND id<>? AND type='write-message' AND status IN ('QUEUED','RUNNING'))
 OR EXISTS(SELECT 1 FROM "GmailReplyDelivery" WHERE "incomingHash"=? AND ("sentId" IS NULL OR TRIM("sentId")=''))
 FROM "Application" WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false`),
		app, "message:"+app, scope.JobID, "follow-up:"+auth.HashToken(app), app, scope.ProfileID).Scan(
		&frozen, &extracted, &language, &company, &location, &posting,
		&status, &m.Title, &m.Role, &posted, &sent, &updated, &zone, &busy)
	if err != nil {
		return m, notFoundOrWrap("message application", err)
	}
	if busy || cmd.Kind == "follow-up" && status != "SENT" && status != "SCREENING" || cmd.Kind != "follow-up" && status != "OFFER" {
		return m, ErrConflict
	}
	view, _, err := s.readMessageDraft(ctx, tx, scope.ProfileID, app, updated.Time)
	if err != nil {
		return m, err
	}
	if view.Revision != cmd.Revision {
		return m, ErrConflict
	}
	if sent.Valid {
		loc := time.Local
		if zone != "" {
			if l, err := time.LoadLocation(zone); err == nil {
				loc = l
			}
		}
		layout := "Mon 2 Jan"
		if sent.Time.In(loc).Year() != now.In(loc).Year() {
			layout += " 2006"
		}
		m.Sent = sent.Time.In(loc).Format(layout)
	}
	var offer *domain.OfferView
	if status == "OFFER" {
		m.Posted = posted
		offer, err = s.readOffer(ctx, tx, domain.Application{ID: app, Salary: posted}, false)
		if err != nil {
			return m, err
		}
		if terms := offer.Terms; terms != nil {
			m.Salary = *terms.Salary
			if *terms.StartDate != "" {
				day, err := time.Parse("2006-01-02", *terms.StartDate)
				if err != nil {
					return m, ErrConflict
				}
				m.Start = day.Format("2 Jan 2006")
			}
		}
	}
	var units jsonColumn
	var id string
	var stamp timestamp
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT id,units,"updatedAt" FROM "Document" WHERE "applicationId"=? AND kind='EMAIL'`), app).Scan(&id, &units, &stamp)
	if err == nil {
		parts := rewriteUnits(units.Raw)
		if parts == nil {
			return m, ErrConflict
		}
		if to, ok := findUnit(parts, "to"); ok && validDraftAddress(to.Text) {
			m.Recipient = to.Text
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return m, err
	}
	// Bind the approved prompt before enqueue. A profile or fact edit need
	// not advance the application clock while the request waits for a worker.
	if frozen.Valid {
		if _, _, _, ok := readExistingSnapshot(frozen); !ok {
			return m, ErrConflict
		}
	}
	profile, err := s.loadDocumentRawProfile(ctx, tx, DocumentExecution{ProfileID: scope.ProfileID, Frozen: frozen.Raw})
	if err != nil {
		return m, err
	}
	facts, err := s.currentDocumentFacts(ctx, tx, app)
	if err != nil {
		return m, err
	}
	m.SourceHash, err = scoreHash([]any{status, sent.Pointer(), zone, offer, id, stamp.Time, units.Raw,
		profile, facts, frozen.Raw, extracted.Raw, language, company, location, posting})
	return m, err
}

func (s *Store) completeMessage(ctx context.Context, tx *sql.Tx, e DocumentExecution, current checkedDocument, answer DocumentAnswer, now time.Time) error {
	if answer.PromptVersion != "write-message@2" && answer.PromptVersion != "write-message@2+own" || !validBasicText(answer.Subject, 500) || !validBasicText(answer.Body, 20000) || strings.TrimSpace(answer.Subject) == "" || strings.TrimSpace(answer.Body) == "" || strings.ContainsAny(answer.Subject, "\r\n") {
		return ErrValidation
	}
	raw, err := json.Marshal(map[string]string{"kind": e.Message.Command.Kind, "to": current.message.Recipient, "subject": answer.Subject, "body": answer.Body, "writtenWith": answer.PromptVersion, "at": documentRevisionUTC(now)})
	if err != nil || len(raw) > 256<<10 {
		return ErrValidation
	}
	if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET "messageDraft"=`+s.jsonPlaceholder()+`,"updatedAt"=? WHERE id=? AND "profileId"=?`), string(raw), timestampArg(s.dialect, nextEntryRevision(now, current.appRevision)), e.Scope.ApplicationID, e.Scope.ProfileID)); err != nil {
		return err
	}
	return s.commitDocumentAttempt(ctx, tx, e, raw, now)
}
