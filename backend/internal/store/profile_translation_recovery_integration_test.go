//go:build integration

package store_test

import (
	"errors"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestProfileTranslationRecoveryKeepsQueuedAndClassifiesOutcomes(t *testing.T) {
	e, command := storetest.SeedTranslationCommand(t)
	begin := func(key string) store.TranslationReceipt {
		next := command
		next.Key = key
		current, err := e.Store.ProfileManagement(t.Context(), command.SourceID)
		if err != nil {
			t.Fatal(err)
		}
		next.Revision = current.Revision
		start, err := e.Store.BeginProfileTranslation(t.Context(), next, e.Now)
		if err != nil {
			t.Fatal(err)
		}
		return start
	}
	queued := begin("translate-queued")
	if _, err := e.Store.ProfileTranslationStatus(t.Context(), command.TokenID, command.SourceID, queued.ProfileID, e.Now); err != nil {
		t.Fatal(err)
	}
	prepared := begin("translate-prepared")
	if _, claimed, err := e.Store.ClaimProfileTranslation(t.Context(), prepared.ProfileID); err != nil || !claimed {
		t.Fatalf("prepared claim = %v %v", claimed, err)
	}
	started := begin("translate-started")
	execution, claimed, err := e.Store.ClaimProfileTranslation(t.Context(), started.ProfileID)
	if err != nil || !claimed {
		t.Fatalf("started claim = %v %v", claimed, err)
	}
	if err := e.Store.ReserveProfileTranslation(t.Context(), execution); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.RecoverProfileTranslations(t.Context(), e.Now); err != nil {
		t.Fatal(err)
	}
	checks := map[string]string{queued.ProfileID: "QUEUED", prepared.ProfileID: "FAILED", started.ProfileID: "UNKNOWN"}
	for id, want := range checks {
		state, err := e.Store.ProfileTranslationStatus(t.Context(), command.TokenID, command.SourceID, id, e.Now)
		if err != nil || state.Status != want {
			t.Errorf("status %s = %q %v, want %s", id, state.Status, err, want)
		}
	}
	if ids, err := e.Store.QueuedProfileTranslationIDs(t.Context(), 20); err != nil || len(ids) != 1 || ids[0] != queued.ProfileID {
		t.Fatalf("recovery changed queued dispatch: %v %v", ids, err)
	}
}

func TestProfileTranslationSharedEditsInvalidateReservationAndSave(t *testing.T) {
	e, command := storetest.SeedTranslationCommand(t)
	started, err := e.Store.BeginProfileTranslation(t.Context(), command, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimProfileTranslation(t.Context(), started.ProfileID)
	if err != nil || !claimed {
		t.Fatalf("claim = %v %v", claimed, err)
	}
	e.Exec(`UPDATE "Language" SET level='C2' WHERE id='language-1'`)
	var sharedLevel string
	if err := e.DB.QueryRow(unitSQLParam(`SELECT level FROM "Language" WHERE id=?`), "language-1").Scan(&sharedLevel); err != nil || sharedLevel != "C2" {
		t.Fatalf("shared language edit did not occur: %q %v", sharedLevel, err)
	}
	if err := e.Store.ReserveProfileTranslation(t.Context(), execution); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("shared language edit before provider = %v", err)
	}
	if _, err := e.Store.ProfileTranslationStatus(t.Context(), command.TokenID, command.SourceID, started.ProfileID, e.Now); err != nil {
		t.Fatal(err)
	}
	before, err := e.Store.ProfileManagement(t.Context(), command.SourceID)
	if err != nil {
		t.Fatal(err)
	}
	command.Key = "translate-before-save-shared-input"
	command.Revision = before.Revision
	started, err = e.Store.BeginProfileTranslation(t.Context(), command, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err = e.Store.ClaimProfileTranslation(t.Context(), started.ProfileID)
	if err != nil || !claimed {
		t.Fatalf("fresh claim = %v %v", claimed, err)
	}
	if err := e.Store.ReserveProfileTranslation(t.Context(), execution); err != nil {
		t.Fatal(err)
	}
	e.Exec(`INSERT INTO "ProfileField" (key,value,"updatedAt") VALUES ('city','After reservation',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, e.Now)
	parts, _, err := store.DecodeProfileTranslationSource(execution.Source)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.CompleteProfileTranslation(t.Context(), execution, parts); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("shared field edit before final save = %v", err)
	}
}
