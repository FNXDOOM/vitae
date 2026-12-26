package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// Read each section from the same snapshot as the profile and visibility check.
func (s *Store) Activity(ctx context.Context, app, profile string, now time.Time, includePrep bool) (domain.Activity, error) {
	var data domain.Activity
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		a, err := s.queryApplication(ctx, tx, app, profile, false)
		if err != nil {
			return err
		}
		data = domain.Activity{ApplicationID: app, ProfileID: profile, Revision: a.UpdatedAt, Events: []domain.StageEvent{}, Rounds: []domain.InterviewRound{}, Notes: []domain.PrivateNote{}}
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
		read := func(query string, scan func(*sql.Rows) error) error {
			rows, err := tx.QueryContext(ctx, s.rebind(query), app)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				if err := scan(rows); err != nil {
					return err
				}
			}
			return rows.Err()
		}
		// This timeline shows occurrence dates. Undo uses the separate write order.
		err = read(`SELECT "from","to","at" FROM "StatusEvent" WHERE "applicationId"=? ORDER BY "at" DESC,id DESC LIMIT 50`, func(rows *sql.Rows) error {
			var event domain.StageEvent
			var at timestamp
			if err := rows.Scan(&event.From, &event.To, &at); err != nil {
				return err
			}
			event.At = at.Time
			data.Events = append(data.Events, event)
			return nil
		})
		if err != nil {
			return err
		}
		err = read(`SELECT id,body,"createdAt","updatedAt" FROM "Note" WHERE "applicationId"=? ORDER BY "createdAt" DESC,id DESC LIMIT 50`, func(rows *sql.Rows) error {
			var n domain.PrivateNote
			var created, revision timestamp
			if err := rows.Scan(&n.ID, &n.Text, &created, &revision); err != nil {
				return err
			}
			n.Created, n.Revision = created.Time, revision.Time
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
		err = read(`SELECT id,round,"at",minutes,place,people,notes,"updatedAt",`+prepColumn+` FROM "Interview" WHERE "applicationId"=? ORDER BY round DESC LIMIT 50`, func(rows *sql.Rows) error {
			var r domain.InterviewRound
			var prep []byte
			var at nullTimestamp
			var revision timestamp
			if err := rows.Scan(&r.ID, &r.Round, &at, &r.Minutes, &r.Place, &r.People, &r.Text, &revision, &prep); err != nil {
				return err
			}
			r.At, r.Revision = at.Pointer(), revision.Time
			r.Prep, _ = parsePrep(prep)
			data.Rounds = append(data.Rounds, r)
			return nil
		})
		if err != nil || len(data.Rounds) == 0 {
			return err
		}
		data.NextRound, err = s.nextRoundNumber(ctx, tx, a, data.Rounds[0], now)
		return err
	})
	return data, err
}

// Mirror upcomingRound in interview-rounds.ts. Also fail closed while a
// Calendar reservation or future dashboard date could occupy the new round.
func (s *Store) nextRoundNumber(ctx context.Context, tx *sql.Tx, a domain.Application, last domain.InterviewRound, now time.Time) (int, error) {
	if last.Round < 1 || last.Round >= 2147483647 || last.At == nil || last.At.After(now) || (a.NextInterviewAt != nil && a.NextInterviewAt.After(now)) {
		return 0, nil
	}
	var pending bool
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COALESCE("interviewEventId",'') LIKE 'pending:%' FROM "Application" WHERE id=?`), a.ID).Scan(&pending); err != nil || pending {
		return 0, err
	}
	return last.Round + 1, nil
}

func (s *Store) addNextRound(ctx context.Context, tx *sql.Tx, a domain.Application, c domain.ActivityChange, now time.Time) error {
	if c.Details == nil || c.ItemRevision == nil {
		return ErrValidation
	}
	query := `SELECT id,round,"at","updatedAt" FROM "Interview" WHERE "applicationId"=? ORDER BY round DESC LIMIT 1`
	if s.dialect == DialectPostgres {
		query += ` FOR UPDATE`
	}
	var last domain.InterviewRound
	var at nullTimestamp
	var revision timestamp
	err := tx.QueryRowContext(ctx, s.rebind(query), a.ID).Scan(&last.ID, &last.Round, &at, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if last.ID != c.ID || !revision.Time.Equal(*c.ItemRevision) {
		return ErrConflict
	}
	last.At = at.Pointer()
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
		case "customSections", "customSectionsRestore":
			lock = `LOCK TABLE "CustomSection", "CustomItem" IN SHARE ROW EXCLUSIVE MODE NOWAIT`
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
		profileWriter := namespace == "entryOrder" || namespace == "askedSkills" || namespace == "profileTarget"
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
			namespace == "customSections" || namespace == "customSectionsRestore" ||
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
