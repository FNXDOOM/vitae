package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// Serialize messages even when multiple transactions share a millisecond or
// the worker clock trails the HTTP server. Call with the application locked.
func (s *Store) nextChatTime(ctx context.Context, tx *sql.Tx, app string, now time.Time) (time.Time, error) {
	var last timestamp
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT "createdAt" FROM "ChatMessage" WHERE "applicationId"=? ORDER BY "createdAt" DESC,id DESC LIMIT 1`), app).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, err
	}
	return nextEntryRevision(now.UTC(), last.Time), nil
}

type QuestionTurn struct{ Role, Text string }

// Only public chat wording is eligible. The latest user message must still
// match the command; no previous edit records, notes or documents are read.
func (s *Store) questionHistory(ctx context.Context, tx *sql.Tx, input documentJobInput) ([]QuestionTurn, string, error) {
	query := `SELECT id,role,text,COALESCE("targetUnit",'') FROM "ChatMessage" WHERE "applicationId"=? ORDER BY "createdAt" DESC,id DESC LIMIT 11`
	if s.dialect == DialectPostgres {
		query += " FOR SHARE"
	}
	rows, err := tx.QueryContext(ctx, s.rebind(query), input.ApplicationID)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var turns []QuestionTurn
	found := false
	total := 0
	for rows.Next() {
		var id, role, text, label string
		if err := rows.Scan(&id, &role, &text, &label); err != nil {
			return nil, "", err
		}
		if !found {
			if id != input.MessageID || role != "USER" || text != input.Request || label != "" {
				return nil, "", ErrConflict
			}
			found = true
			continue
		}
		switch role {
		case "USER":
			role = "user"
			if label != "" {
				text = "About " + label + ": " + text
			}
		case "AI":
			role = "assistant"
		default:
			return nil, "", ErrConflict
		}
		total += len(text)
		if total > 256<<10 || containsNUL(text) {
			return nil, "", ErrConflict
		}
		turns = append(turns, QuestionTurn{role, text})
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if !found {
		return nil, "", ErrConflict
	}
	slices.Reverse(turns)
	hash, err := domain.CanonicalMobileJSONHash(turns)
	return turns, hash, err
}

func (s *Store) completeQuestion(ctx context.Context, tx *sql.Tx, execution DocumentExecution, answer DocumentAnswer, now time.Time, result *DocumentOutcome) error {
	if documentTrim(answer.Reply) == "" || len(answer.Reply) > 64<<10 || containsNUL(answer.Reply) || len(answer.Edits) != 0 ||
		len(answer.Units) != 0 || len(answer.Trimmed) != 0 || answer.Tone != "" || answer.PreviousTone != "" || answer.ThemeID != "" || !strings.HasPrefix(answer.PromptVersion, "answer-question@") {
		return ErrConflict
	}
	id, err := randomid.New("chat_")
	if err != nil {
		return err
	}
	app := execution.Scope.ApplicationID
	stamp, err := s.nextChatTime(ctx, tx, app, now)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "ChatMessage"(id,"applicationId",role,text,"writtenWith","createdAt") VALUES (?,?,'AI',?,?,?)`), id, app, answer.Reply, answer.PromptVersion, timestampArg(s.dialect, stamp)); err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{"messageId": id, "edited": []refinedReference{}})
	if err != nil {
		return err
	}
	if err := s.commitDocumentAttempt(ctx, tx, execution, payload, now); err != nil {
		return err
	}
	result.MessageID = id
	return nil
}

const postingReply = "I can change the resume, the cover letter or the email. Switch to one of them, or hover a section and pick “Ask AI”."

func (s *Store) PostingReply(ctx context.Context, token, profile, app, key, revision, text string, now time.Time) (bool, error) {
	text = documentTrim(text)
	expected, err := domain.ParseDocumentRevision(revision)
	if err != nil || text == "" || utf16Units(text) > 2000 || containsNUL(text) {
		return false, ErrValidation
	}
	binding, operation, err := writeReceipt(token, profile, app, key, "postingReply", []string{revision, text})
	if err != nil {
		return false, err
	}
	var replay bool
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		scope, err := s.chatScopeTx(ctx, tx, token, profile, app, now, true)
		if err != nil {
			return err
		}
		replay, err = s.bindMobileReceipt(ctx, tx, token, binding, operation, app, now)
		if err != nil || replay {
			return err
		}
		if scope.updated.Time.UnixMilli() != expected.UnixMilli() {
			return ErrConflict
		}
		if err := s.checkOtherWriters(ctx, tx, app, "", false); err != nil {
			return err
		}
		stamp, err := s.nextChatTime(ctx, tx, app, now)
		if err != nil {
			return err
		}
		for _, turn := range []QuestionTurn{{"USER", text}, {"AI", postingReply}} {
			id, err := randomid.New("chat_")
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "ChatMessage"(id,"applicationId",role,text,"createdAt") VALUES (?,?,?,?,?)`), id, app, turn.Role, turn.Text, timestampArg(s.dialect, stamp)); err != nil {
				return err
			}
			stamp = stamp.Add(time.Millisecond)
		}
		return nil
	})
	return replay, err
}
