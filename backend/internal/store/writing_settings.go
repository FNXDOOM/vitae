package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Reject malformed strings before re-encoding a shared language list.
func writingString(raw json.RawMessage) (string, bool) {
	units, ok := snapshotDecodeJSONString(raw)
	if !ok {
		return "", false
	}
	runes := utf16.Decode(units)
	return string(runes), slices.Equal(units, utf16.Encode(runes))
}

func validWritingValue(key, value string) bool {
	switch key {
	case "aiTimeoutSeconds":
		n, err := strconv.Atoi(value)
		return value == "" || err == nil && n >= 5 && n <= 3600 && strconv.Itoa(n) == value
	case "aiThinking":
		return value == "auto" || value == "off"
	case "creativity":
		return value == "FAITHFUL" || value == "BALANCED" || value == "EXPRESSIVE"
	case "strict", "entrySkills", "includeRefs":
		return value == "true" || value == "false"
	case "paper":
		return value == "A4" || value == "LETTER"
	case "dateFormat":
		return value == "DAY_MONTH_YEAR" || value == "MONTH_DAY_YEAR" || value == "NUMERIC"
	case "docLanguage":
		return value == "" || documentTrim(value) != "" && validBasicText(value, 60) && strings.IndexFunc(value, unicode.IsControl) < 0
	}
	return false
}

func readWritingSettings(ctx context.Context, tx *sql.Tx) (domain.WritingSettings, []string, error) {
	out := domain.WritingSettings{
		Languages: []string{"English", "Dutch", "German", "French", "Spanish", "Italian", "Portuguese", "Polish", "Swedish", "Danish", "Norwegian", "Finnish", "Czech", "Greek", "Turkish", "Arabic", "Persian", "Hindi", "Chinese (Simplified)", "Japanese", "Korean"},
		Values:    map[string]string{"aiTimeoutSeconds": "", "aiThinking": "auto", "creativity": "BALANCED", "strict": "true", "docLanguage": "", "paper": "A4", "dateFormat": "DAY_MONTH_YEAR", "includeRefs": "false", "entrySkills": "true"},
	}
	// Never load provider credentials or arbitrary settings into this projection.
	rows, err := tx.QueryContext(ctx, `SELECT "key",value,"updatedAt" FROM "Setting" WHERE "key" IN
		('aiTimeoutSeconds','aiThinking','creativity','strict','docLanguage','customLanguages','paper','dateFormat','includeRefs','entrySkills')`)
	if err != nil {
		return out, nil, err
	}
	defer rows.Close()
	stamps := map[string]time.Time{}
	custom := []string{}
	for rows.Next() {
		var key, value string
		var stamp timestamp
		if err := rows.Scan(&key, &value, &stamp); err != nil {
			return out, nil, err
		}
		stamps[key] = stamp.Time.UTC()
		if key == "customLanguages" {
			var names []json.RawMessage
			if len(value) > 128<<10 || json.Unmarshal([]byte(value), &names) != nil || names == nil {
				return out, nil, ErrConflict
			}
			for _, raw := range names {
				language, ok := writingString(raw)
				if !ok || language == "" || !validWritingValue("docLanguage", language) {
					return out, nil, ErrConflict
				}
				custom = append(custom, language)
			}
			continue
		}
		if !validWritingValue(key, value) {
			return out, nil, ErrConflict
		}
		out.Values[key] = value
	}
	if err := rows.Err(); err != nil {
		return out, nil, err
	}
	raw, err := json.Marshal([]any{out.Values, custom, stamps})
	if err != nil {
		return out, nil, err
	}
	out.Revision = auth.HashToken("writing-settings:" + string(raw))
	seen := map[string]bool{}
	for _, v := range out.Languages {
		seen[v] = true
	}
	for _, v := range append(custom[:len(custom):len(custom)], out.Values["docLanguage"]) {
		if v != "" && !seen[v] {
			seen[v] = true
			out.Languages = append(out.Languages, v)
		}
	}
	return out, custom, nil
}

// A nil command is a read. Lock before the snapshot, including for missing
// settings, and commit the scoped receipt together with the preference.
func (s *Store) browserSettingsTx(ctx context.Context, session, key, namespace string, command any, now time.Time, apply func(*sql.Tx) error) (bool, error) {
	var replay bool
	if !strings.HasPrefix(session, "web_") {
		return false, ErrUnauthorized
	}
	var locks transactionLocks
	var binding, operation string
	if command != nil {
		var err error
		binding, operation, err = writeReceipt(session, "", "", key, namespace, command)
		if err != nil {
			return false, err
		}
		if s.dialect == DialectPostgres {
			// Serialize missing rows as well as updates before taking a snapshot.
			locks = func(ctx context.Context, tx *sql.Tx) error {
				statement := `LOCK TABLE "Setting" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
				switch command.(type) {
				case channelReceipt:
					statement = `LOCK TABLE "NotificationChannel", "NotificationDelivery" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
				case domain.NotificationEdit, domain.WebhookReview:
					statement = `LOCK TABLE "NotificationChannel" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
				}
				_, err := tx.ExecContext(ctx, statement)
				return emailLockError(err)
			}
		}
	}
	err := s.applicationTransactionWithLocks(ctx, locks, func(tx *sql.Tx) error {
		replay = false
		if err := s.requireActiveToken(ctx, tx, session, now, command != nil); err != nil {
			return err
		}
		if command != nil {
			var err error
			replay, err = s.bindMobileReceipt(ctx, tx, session, binding, operation, namespace, now)
			if err != nil || replay {
				return err
			}
		}
		return apply(tx)
	})
	return replay, err
}

func (s *Store) WritingSettings(ctx context.Context, session, key string, edit *domain.WritingEdit, now time.Time) (domain.WritingSettings, bool, error) {
	var out domain.WritingSettings
	var command any
	changes := map[string]string{}
	if edit != nil {
		if !edit.Confirm || len(edit.Changes) == 0 {
			return out, false, ErrValidation
		}
		for name, raw := range edit.Changes {
			value, ok := writingString(raw)
			if !ok || !validWritingValue(name, value) {
				return out, false, ErrValidation
			}
			changes[name] = value
		}
		command = *edit
	}
	replay, err := s.browserSettingsTx(ctx, session, key, "writingSettings", command, now, func(tx *sql.Tx) error {
		var err error
		var custom []string
		out, custom, err = readWritingSettings(ctx, tx)
		if err != nil || edit == nil {
			return err
		}
		if edit.Revision != out.Revision {
			return ErrConflict
		}
		save := func(name, value string) error {
			if value == "" {
				_, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM "Setting" WHERE "key"=?`), name)
				return err
			}
			_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES (?,?,?) ON CONFLICT ("key") DO UPDATE SET value=excluded.value,"updatedAt"=excluded."updatedAt"`), name, value, timestampArg(s.dialect, now))
			return err
		}
		for name, value := range changes {
			if name == "docLanguage" && value != "" {
				value = documentTrim(value)
				found := false
				for _, language := range out.Languages {
					if strings.EqualFold(language, value) {
						value, found = language, true
						break
					}
				}
				if !found {
					list, err := json.Marshal(append(custom, value))
					if err != nil || len(list) > 128<<10 {
						return ErrValidation
					}
					if err := save("customLanguages", string(list)); err != nil {
						return err
					}
				}
			}
			if name == "aiThinking" {
				if err := save("aiTest", ""); err != nil {
					return err
				}
			}
			if err := save(name, value); err != nil {
				return err
			}
		}
		return nil
	})
	return out, replay, err
}
