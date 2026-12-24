//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestFirstSendConcurrentProfileCommit(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_POSTGRES_URL") == "" {
		t.Skip("requires PostgreSQL relation locks")
	}
	for _, name := range []string{"transition", "create and replay"} {
		t.Run(name, func(t *testing.T) {
			e := storetest.New(t)
			draft := seedSnapshotApplication(t, e)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			writer, err := e.DB.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Rollback()
			// Go reads the headline before ProfileField and skills after it.
			// This lock lets the edit commit exactly between those reads.
			for _, statement := range []string{
				`LOCK TABLE "ProfileField" IN ACCESS EXCLUSIVE MODE`,
				`UPDATE "Profile" SET headline = 'New headline' WHERE id = 'profile-1'`,
				`UPDATE "Skill" SET name = 'New skill' WHERE id = 'skill-1'`,
			} {
				if _, err := writer.ExecContext(ctx, statement); err != nil {
					t.Fatal(err)
				}
			}
			type result struct {
				app    domain.Application
				replay bool
				err    error
			}
			results := make(chan result, 2)
			send := func() {
				if name == "transition" {
					app, err := e.Store.ChangeApplicationStatus(ctx, domain.StatusChangeInput{
						ApplicationID: draft.ID, ProfileID: "profile-1", To: domain.StatusSent,
						ExpectedUpdatedAt: draft.UpdatedAt, Now: e.Now.Add(time.Minute),
					})
					results <- result{app: app, err: err}
					return
				}
				app, replay, err := e.Store.CreateTrackedApplication(ctx, domain.TrackedApplication{
					TokenID: "token-snapshot", IdempotencyKey: "concurrent", ProfileID: "profile-1",
					Company: "Concurrent", Status: domain.StatusSent, SentOn: &e.Now,
				}, e.Now)
				results <- result{app, replay, err}
			}
			waitForLock := func(kind string) {
				t.Helper()
				for {
					var waiting bool
					err := writer.QueryRowContext(ctx, `SELECT EXISTS (
						SELECT 1 FROM pg_locks WHERE NOT granted AND locktype = $1
						AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
						AND ($1 = 'advisory' OR relation = '"ProfileField"'::regclass)
					)`, kind).Scan(&waiting)
					if err != nil {
						t.Fatalf("wait for %s lock: %v", kind, err)
					}
					if waiting {
						return
					}
					select {
					case early := <-results:
						t.Fatalf("send finished before %s lock: %v", kind, early.err)
					case <-time.After(10 * time.Millisecond):
					}
				}
			}
			go send()
			waitForLock("relation")
			go send()
			waitForLock("advisory")
			if err := writer.Commit(); err != nil {
				t.Fatal(err)
			}
			first := <-results
			second := <-results
			if first.err != nil {
				first, second = second, first
			}
			if first.err != nil {
				t.Fatal(first.err)
			}
			if name == "transition" {
				if !errors.Is(second.err, store.ErrConflict) {
					t.Fatalf("expected stale revision conflict, got %v", second.err)
				}
			} else if second.err != nil || first.replay == second.replay || first.app.ID != second.app.ID {
				t.Fatalf("expected one creation and one replay: %v", second.err)
			}
			var events, creations int
			err = e.DB.QueryRowContext(ctx, `SELECT
				(SELECT count(*) FROM "StatusEvent" WHERE "applicationId" = $1),
				(SELECT count(*) FROM "Application" WHERE company = 'Concurrent')`, first.app.ID).Scan(&events, &creations)
			if err != nil || events != 1 || (name != "transition" && creations != 1) {
				t.Fatalf("events=%d creations=%d err=%v", events, creations, err)
			}
			raw, _ := readSnapshotColumns(t, e, first.app.ID)
			var copy struct {
				Profile struct {
					Basics struct{ Headline string }
					Skills []struct{ Name string }
				}
			}
			if err := json.Unmarshal(raw, &copy); err != nil {
				t.Fatal(err)
			}
			if copy.Profile.Basics.Headline != "Snapshot headline" || len(copy.Profile.Skills) != 1 || copy.Profile.Skills[0].Name != "Go" {
				t.Fatalf("inconsistent frozen profile: %+v", copy.Profile)
			}
		})
	}
}
