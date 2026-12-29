package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Keep generator metadata server-side. Bind it to the revision even when the
// visible wording and the application's millisecond clock are unchanged.
func (s *Store) readMessageDraft(ctx context.Context, tx *sql.Tx, profile, app string, updated time.Time) (domain.ApplicationMessage, domain.JSONObject, error) {
	view := domain.ApplicationMessage{ApplicationID: app, ProfileID: profile}
	var raw jsonColumn
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT "messageDraft" FROM "Application" WHERE id=? AND "profileId"=?`), app, profile).Scan(&raw); err != nil {
		return view, nil, err
	}
	if !raw.Valid {
		return view, nil, nil
	}
	var fields domain.JSONObject
	if len(raw.Raw) > 256<<10 || json.Unmarshal(raw.Raw, &fields) != nil || len(fields) != 6 {
		return view, nil, ErrConflict
	}
	var draft domain.MessageDraft
	var at, writtenWith string
	for key, dest := range map[string]*string{"kind": &draft.Kind, "to": &draft.To, "subject": &draft.Subject, "body": &draft.Body, "at": &at, "writtenWith": &writtenWith} {
		v := fields[key]
		if len(v) == 0 || v[0] != '"' || json.Unmarshal(v, dest) != nil || containsNUL(*dest) {
			return view, nil, ErrConflict
		}
	}
	if !slices.Contains([]string{"accept", "more", "decline", "follow-up"}, draft.Kind) {
		return view, nil, ErrConflict
	}
	binding, err := json.Marshal([]any{profile, app, updated.UTC(), draft, at, writtenWith})
	if err != nil {
		return view, nil, err
	}
	view.Revision = auth.HashToken("message-draft:" + string(binding))
	view.Draft = &draft
	return view, fields, nil
}

func (s *Store) ApplicationMessage(ctx context.Context, token, profile, app string, now time.Time) (domain.ApplicationMessage, error) {
	var result domain.ApplicationMessage
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, token, now, false); err != nil {
			return err
		}
		a, err := s.queryApplication(ctx, tx, app, profile, false)
		if err != nil {
			return err
		}
		result, _, err = s.readMessageDraft(ctx, tx, profile, app, a.UpdatedAt)
		return err
	})
	return result, err
}

func (s *Store) ChangeApplicationMessage(ctx context.Context, token, profile, app, key string, change domain.MessageDraftChange, now time.Time) (bool, error) {
	switch change.Action {
	case "save":
		if change.Subject == nil || change.Body == nil || !validBasicText(*change.Subject, 500) || !validBasicText(*change.Body, 20000) {
			return false, ErrValidation
		}
	case "discard", "markSent":
		if change.Subject != nil || change.Body != nil {
			return false, ErrValidation
		}
	default:
		return false, ErrValidation
	}
	binding, operation, err := writeReceipt(token, profile, app, key, "applicationMessage", change)
	if err != nil {
		return false, err
	}
	var replay bool
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		replay = false
		// Legacy writers can insert jobs or reserve delivery without changing
		// the application revision. Stabilize both sets before the snapshot.
		if s.dialect == DialectPostgres {
			if _, err := tx.ExecContext(ctx, `LOCK TABLE "Job","GmailReplyDelivery" IN SHARE MODE NOWAIT`); err != nil {
				if state, ok := err.(interface{ SQLState() string }); ok && state.SQLState() == "55P03" {
					return ErrConflict
				}
				return err
			}
		}
		if err := s.requireProfileWriter(ctx, tx, token, profile, now); err != nil {
			return err
		}
		a, err := s.queryApplication(ctx, tx, app, profile, true)
		if err != nil {
			return err
		}
		replay, err = s.bindMobileReceipt(ctx, tx, token, binding, operation, app, now)
		if err != nil || replay {
			return err
		}
		view, fields, err := s.readMessageDraft(ctx, tx, profile, app, a.UpdatedAt)
		if err != nil {
			return err
		}
		if view.Draft == nil || view.Revision != change.Revision {
			return ErrConflict
		}
		var busy bool
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "Job" WHERE "applicationId"=? AND type='write-message' AND status IN ('QUEUED','RUNNING'))
			OR EXISTS(SELECT 1 FROM "GmailReplyDelivery" WHERE "incomingHash"=? AND ("sentId" IS NULL OR TRIM("sentId")=''))`), app, "follow-up:"+auth.HashToken(app)).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ErrConflict
		}
		var value any
		if change.Action == "save" {
			fields["subject"], err = json.Marshal(*change.Subject)
			if err != nil {
				return err
			}
			fields["body"], err = json.Marshal(*change.Body)
			if err != nil {
				return err
			}
			encoded, err := json.Marshal(fields)
			if err != nil {
				return err
			}
			if len(encoded) > 256<<10 {
				return ErrValidation
			}
			value = string(encoded)
		}
		query := `UPDATE "Application" SET "messageDraft"=` + s.jsonPlaceholder() + `,"updatedAt"=?`
		args := []any{value, timestampArg(s.dialect, nextEntryRevision(now, a.UpdatedAt))}
		if change.Action == "markSent" {
			query += `,"contactedAt"=?`
			args = append(args, timestampArg(s.dialect, now))
		}
		query += ` WHERE id=? AND "profileId"=?`
		return oneRow(tx.ExecContext(ctx, s.rebind(query), append(args, app, profile)...))
	})
	return replay && err == nil, err
}
