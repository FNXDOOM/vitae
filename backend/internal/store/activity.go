package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// Read each section from the same snapshot as the profile and visibility check.
func (s *Store) Activity(ctx context.Context, app, profile string, now time.Time, includePrep bool, history string) (domain.Activity, error) {
	var data domain.Activity
	offset := 0
	if history != "" {
		raw, hash, ok := strings.Cut(history, ".")
		n, err := strconv.Atoi(raw)
		if !ok || err != nil || n < 50 || n > 2147483600 || n%50 != 0 || len(hash) != 64 {
			return data, ErrValidation
		}
		offset = n
	}
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		a, err := s.queryApplication(ctx, tx, app, profile, false)
		if err != nil {
			return err
		}
		data = domain.Activity{ApplicationID: app, ProfileID: profile, Revision: a.UpdatedAt, Events: []domain.StageEvent{}, Rounds: []domain.InterviewRound{}, Notes: []domain.PrivateNote{}}
		if s.requirements && offset == 0 {
			var posting string
			var from, to sql.NullString
			if err := tx.QueryRowContext(ctx, s.rebind(`SELECT a."postingText",p."levelFrom",p."levelTo" FROM "Application" a JOIN "Profile" p ON p.id=a."profileId" WHERE a.id=? AND p.id=?`), app, profile).Scan(&posting, &from, &to); err != nil {
				return err
			}
			if strings.TrimSpace(posting) != "" {
				data.RequirementsCheck = "READY"
				if profileLevels(from.String, to.String) == nil {
					data.RequirementsCheck = "LEVELS_REQUIRED"
				}
			}
		}
		data.Match, err = s.activityMatch(ctx, tx, app)
		if err != nil {
			return err
		}
		if a.Status == domain.StatusOffer {
			data.Offer, err = s.readOffer(ctx, tx, a, false)
			if err != nil {
				return err
			}
		}
		// Include the previous boundary row in each section. An insert or
		// deletion that shifts a page forces a fresh read instead of skipping rows.
		var previous, next [3]string
		more := false
		read := func(section int, query string, scan func(*sql.Rows, *string) error) error {
			start, limit := offset, 51
			if offset > 0 {
				start--
				limit++
			}
			rows, err := tx.QueryContext(ctx, s.rebind(query+` LIMIT ? OFFSET ?`), app, limit, start)
			if err != nil {
				return err
			}
			defer rows.Close()
			i := start
			for rows.Next() {
				if i == offset+50 {
					more = true
					break
				}
				var id string
				if err := scan(rows, &id); err != nil {
					return err
				}
				if i < offset {
					previous[section] = id
				}
				if i == offset+49 {
					next[section] = id
				}
				i++
			}
			return rows.Err()
		}
		// This timeline shows occurrence dates. Undo uses the separate write order.
		err = read(0, `SELECT id,"from","to","at" FROM "StatusEvent" WHERE "applicationId"=? ORDER BY "at" DESC,id DESC`, func(rows *sql.Rows, id *string) error {
			var event domain.StageEvent
			var at timestamp
			if err := rows.Scan(id, &event.From, &event.To, &at); err != nil {
				return err
			}
			event.At = at.Time
			data.Events = append(data.Events, event)
			return nil
		})
		if err != nil {
			return err
		}
		err = read(1, `SELECT id,body,"createdAt","updatedAt" FROM "Note" WHERE "applicationId"=? ORDER BY "createdAt" DESC,id DESC`, func(rows *sql.Rows, id *string) error {
			var n domain.PrivateNote
			var created, revision timestamp
			if err := rows.Scan(&n.ID, &n.Text, &created, &revision); err != nil {
				return err
			}
			n.Created, n.Revision = created.Time, revision.Time
			*id = n.ID
			data.Notes = append(data.Notes, n)
			return nil
		})
		if err != nil {
			return err
		}
		prepColumn := "NULL"
		if includePrep {
			prepColumn = `prep`
		}
		err = read(2, `SELECT id,round,"at",minutes,place,people,notes,"updatedAt",`+prepColumn+` FROM "Interview" WHERE "applicationId"=? ORDER BY round DESC,id DESC`, func(rows *sql.Rows, id *string) error {
			var r domain.InterviewRound
			var prep []byte
			var at nullTimestamp
			var revision timestamp
			if err := rows.Scan(&r.ID, &r.Round, &at, &r.Minutes, &r.Place, &r.People, &r.Text, &revision, &prep); err != nil {
				return err
			}
			r.At, r.Revision = at.Pointer(), revision.Time
			*id = r.ID
			r.Prep, _ = parsePrep(prep)
			data.Rounds = append(data.Rounds, r)
			return nil
		})
		if err != nil {
			return err
		}
		cursor := func(n int, ids [3]string) string {
			raw, _ := json.Marshal([]any{app, profile, a.UpdatedAt, n, ids})
			return strconv.Itoa(n) + "." + auth.HashToken(string(raw))
		}
		if more {
			data.HistoryAfter = cursor(offset+50, next)
		}
		if offset > 0 {
			if history != cursor(offset, previous) {
				return ErrConflict
			}
			if previous[0] != "" {
				data.Events = data.Events[1:]
			}
			if previous[1] != "" {
				data.Notes = data.Notes[1:]
			}
			if previous[2] != "" {
				data.Rounds = data.Rounds[1:]
			}
			return nil
		}
		var last *domain.InterviewRound
		if len(data.Rounds) > 0 {
			last = &data.Rounds[0]
		}
		data.NextRound, err = s.nextRoundNumber(ctx, tx, a, last, now)
		return err
	})
	return data, err
}

// Mirror upcomingRound in interview-rounds.ts. Also fail closed while a
// Calendar reservation or future dashboard date could occupy the new round.
func (s *Store) nextRoundNumber(ctx context.Context, tx *sql.Tx, a domain.Application, last *domain.InterviewRound, now time.Time) (int, error) {
	if a.NextInterviewAt != nil && a.NextInterviewAt.After(now) {
		return 0, nil
	}
	if last != nil && (last.Round < 1 || last.Round >= 2147483647 || last.At == nil || last.At.After(now)) {
		return 0, nil
	}
	var pending bool
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COALESCE("interviewEventId",'') LIKE 'pending:%' FROM "Application" WHERE id=?`), a.ID).Scan(&pending); err != nil || pending {
		return 0, err
	}
	if last == nil {
		return 1, nil
	}
	return last.Round + 1, nil
}

func (s *Store) addNextRound(ctx context.Context, tx *sql.Tx, a domain.Application, c domain.ActivityChange, now time.Time) error {
	if c.Details == nil || (c.ID == "") != (c.ItemRevision == nil) {
		return ErrValidation
	}
	query := `SELECT id,round,"at","updatedAt" FROM "Interview" WHERE "applicationId"=? ORDER BY round DESC LIMIT 1`
	if s.dialect == DialectPostgres {
		query += ` FOR UPDATE`
	}
	last := &domain.InterviewRound{}
	var at nullTimestamp
	var revision timestamp
	err := tx.QueryRowContext(ctx, s.rebind(query), a.ID).Scan(&last.ID, &last.Round, &at, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		if c.ID != "" {
			return ErrConflict
		}
		last = nil
	} else if err != nil {
		return err
	} else {
		if c.ItemRevision == nil || last.ID != c.ID || !revision.Time.Equal(*c.ItemRevision) {
			return ErrConflict
		}
		last.At = at.Pointer()
	}
	number, err := s.nextRoundNumber(ctx, tx, a, last, now)
	if err != nil {
		return err
	}
	if number == 0 {
		return ErrConflict
	}
	id, err := randomid.New("round_")
	if err != nil {
		return err
	}
	d, stamp := c.Details, timestampArg(s.dialect, now)
	result, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "Interview" (id,"applicationId",round,place,people,minutes,notes,"createdAt","updatedAt")
		VALUES (?,?,?,?,?,NULLIF(?,0),?,?,?) ON CONFLICT ("applicationId",round) DO NOTHING`), id, a.ID, number, d.Place, d.People, d.Minutes, c.Text, stamp, stamp)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrConflict
	}
	return nil
}

func writeReceipt(token, profile, app, key, namespace string, c any) (string, string, error) {
	payload, err := json.Marshal([]any{profile, app, c})
	if err != nil {
		return "", "", err
	}
	binding := auth.HashToken(token + "\n" + namespace + "\n" + key)
	operation := namespace + ":" + auth.HashToken(string(payload))
	return binding, operation, nil
}

// Recheck the device and scope before replay. The receipt and write always
// commit together; an exact retry may arrive after the revision advanced.
func (s *Store) applicationWrite(ctx context.Context, token, profile, app, key, namespace string, c any, revision, now time.Time, apply func(*sql.Tx, domain.Application) error) (bool, error) {
	binding, operation, err := writeReceipt(token, profile, app, key, namespace, c)
	if err != nil {
		return false, err
	}
	replay := false
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		replay = false
		// Take the lock before the repeatable-read snapshot. A concurrent
		// insert would otherwise escape the whole-list revision check.
		var lock string
		switch namespace {
		case "inbox":
			if edit, ok := c.(domain.MailChange); ok && (edit.Action == "MOVE" || edit.Action == "LINK" || edit.Action == "UNLINK") {
				lock = `LOCK TABLE "EmailMessage","GmailReplyDelivery" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
			}
		case "entryOrder":
			edit, ok := c.(domain.EntryOrderEdit)
			if !ok {
				return ErrValidation
			}
			section, err := orderedSection(edit.Section)
			if err != nil {
				return err
			}
			lock = `LOCK TABLE ` + section.table + ` IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		case "skills":
			lock = `LOCK TABLE "Skill" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		case "basics", "photo":
			lock = `LOCK TABLE "ProfileField" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		case "languages":
			lock = `LOCK TABLE "Language" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		case "askedSkills":
			if edit, ok := c.(domain.AskedSkillEdit); ok && edit.Action == "ADD" {
				lock = `LOCK TABLE "Skill", "Experience", "ExperienceSkill" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
			}
		case "experienceManage", "experienceRestore":
			// Web link changes do not advance the role timestamp. Stabilize
			// membership and sort bounds before opening the write snapshot.
			lock = `LOCK TABLE "Skill", "Experience", "ExperienceSkill" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		case "projects", "projectsRestore":
			lock = `LOCK TABLE "Skill", "Project", "ProjectSkill" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		case "education", "educationRestore":
			lock = `LOCK TABLE "Education" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		case "certifications", "certificationsRestore":
			lock = `LOCK TABLE "Certification" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		case "publications", "publicationsRestore":
			lock = `LOCK TABLE "Publication" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		case "resumeSections":
			lock = `LOCK TABLE "CustomSection" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		case "themeLibrary":
			// Acquire before the snapshot so two catalog edits serialize and
			// the second writer can replay the first writer's receipt.
			lock = `LOCK TABLE "Theme" IN SHARE ROW EXCLUSIVE MODE`
		case "customSections", "customSectionsRestore":
			lock = `LOCK TABLE "CustomSection", "CustomItem" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		case "customFormat":
			// A new draft, new version or a first send must not slip between
			// the confirmed batch and its write snapshot. Fail fast on contention.
			// Exclude pending FOR UPDATE readers as well: they could otherwise
			// hold an application row while waiting to upgrade their table lock.
			lock = `LOCK TABLE "CustomSection","CustomItem","Application","Document","DocumentVersion" IN EXCLUSIVE MODE NOWAIT`
		case "references", "referencesRestore":
			lock = `LOCK TABLE "Reference" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
		}
		if lock != "" && s.dialect == DialectPostgres {
			if _, err := tx.ExecContext(ctx, lock); err != nil {
				var state interface{ SQLState() string }
				if errors.As(err, &state) && state.SQLState() == "55P03" {
					return ErrConflict
				}
				return err
			}
		}
		profileWriter := namespace == "entryOrder" || namespace == "askedSkills" || namespace == "profileTarget" || namespace == "resumeSettings" || namespace == "resumeSections" || namespace == "themeLibrary"
		if err := s.requireProfileAccess(ctx, tx, token, profile, now, profileWriter); err != nil {
			return err
		}
		var a domain.Application
		var err error
		// Profile edits and explicitly unlinked inbox dismissals have no application.
		profileEdit := namespace == "skills" || namespace == "basics" || namespace == "photo" || namespace == "languages" ||
			namespace == "experience" || namespace == "experienceManage" || namespace == "experienceRestore" ||
			namespace == "projects" || namespace == "projectsRestore" || namespace == "education" || namespace == "educationRestore" ||
			namespace == "certifications" || namespace == "certificationsRestore" ||
			namespace == "publications" || namespace == "publicationsRestore" ||
			namespace == "customSections" || namespace == "customSectionsRestore" || namespace == "customFormat" ||
			namespace == "references" || namespace == "referencesRestore" || profileWriter
		if app != "" || (namespace != "inbox" && !profileEdit) {
			a, err = s.queryApplication(ctx, tx, app, profile, true)
			if err != nil {
				return err
			}
		}
		var previous string
		err = tx.QueryRowContext(ctx, s.rebind(`SELECT operation FROM "MobileRequest" WHERE "key"=? AND "tokenId"=?`), binding, token).Scan(&previous)
		if err == nil {
			if previous != operation {
				return ErrConflict
			}
			replay = true
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !a.UpdatedAt.Equal(revision) {
			return ErrConflict
		}
		stamp := timestampArg(s.dialect, now)
		receipt, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt") VALUES (?,?,?,?,?) ON CONFLICT ("key") DO NOTHING`), binding, token, operation, app, stamp)
		if err != nil {
			return err
		}
		if n, err := receipt.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrConflict
		}
		return apply(tx, a)
	})
	return replay, err
}

// Activity edits leave the application clock, scheduling and documents alone.
func (s *Store) ChangeActivity(ctx context.Context, token, profile, app, key string, c domain.ActivityChange, now time.Time) (bool, error) {
	namespace := "activity"
	if c.Kind == "RESTORE_NOTE" {
		namespace = "restoreNote"
	}
	return s.applicationWrite(ctx, token, profile, app, key, namespace, c, c.Revision, now, func(tx *sql.Tx, a domain.Application) error {
		switch c.Kind {
		case "DELETE_NOTE", "RESTORE_NOTE":
			return s.changeDeletedNote(ctx, tx, token, profile, app, key, c)
		case "TICK_PREP":
			return s.tickPrep(ctx, tx, app, c, now)
		}
		stamp := timestampArg(s.dialect, now)
		if c.Kind == "ADD_SKILL" {
			return s.addMatchSkill(ctx, tx, profile, a, c, now)
		}
		if c.Kind == "MARK_GAP" || c.Kind == "FORGET_GAP" {
			return s.changeKnownGap(ctx, tx, app, c, now)
		}
		if c.Kind == "OFFER" {
			return s.saveOffer(ctx, tx, a, c, now)
		}
		if c.Kind == "NEXT_ROUND" {
			return s.addNextRound(ctx, tx, a, c, now)
		}
		if c.Kind == "NOTE" && c.ID == "" {
			id, err := randomid.New("note_")
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "Note" (id,"applicationId",body,"createdAt","updatedAt") VALUES (?,?,?,?,?)`), id, app, c.Text, stamp, stamp)
			return err
		}
		table, column := `"Note"`, `body`
		if c.Kind == "ROUND" {
			table, column = `"Interview"`, `notes`
		} else if c.Kind != "NOTE" {
			return ErrValidation
		}
		where := ` WHERE id=? AND "applicationId"=?`
		lock := `SELECT "updatedAt" FROM ` + table + where
		if s.dialect == DialectPostgres {
			lock += ` FOR UPDATE`
		}
		var current timestamp
		err := tx.QueryRowContext(ctx, s.rebind(lock), c.ID, app).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if c.ItemRevision == nil || !current.Time.Equal(*c.ItemRevision) {
			return ErrConflict
		}
		if !now.Truncate(time.Millisecond).After(current.Time) {
			stamp = timestampArg(s.dialect, current.Time.Add(time.Millisecond))
		}
		if d := c.Details; d != nil && c.Kind == "ROUND" {
			_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Interview" SET place=?,people=?,minutes=NULLIF(?,0),notes=?,"updatedAt"=?`+where), d.Place, d.People, d.Minutes, c.Text, stamp, c.ID, app)
			return err
		}
		_, err = tx.ExecContext(ctx, s.rebind(`UPDATE `+table+` SET `+column+`=?, "updatedAt"=?`+where), c.Text, stamp, c.ID, app)
		return err
	})
}
