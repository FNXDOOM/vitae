//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestFirstSendCreatesSnapshot(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	updated, err := environment.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID:     "app-other",
		ProfileID:         "profile-2",
		To:                domain.StatusSent,
		ExpectedUpdatedAt: environment.Now.Add(-24 * time.Hour),
		Now:               environment.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.SentAt == nil || updated.Status != domain.StatusSent {
		t.Fatalf("updated application = %+v", updated)
	}
	var frozen []byte
	if err := environment.DB.QueryRowContext(
		t.Context(),
		`SELECT "frozen" FROM "Application" WHERE "id" = 'app-other'`,
	).Scan(&frozen); err != nil {
		t.Fatal(err)
	}
	if len(frozen) == 0 || string(frozen) == "null" {
		t.Fatalf("frozen snapshot = %s", frozen)
	}
}
