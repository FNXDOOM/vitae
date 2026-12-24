//go:build integration

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestCreateIdempotencyAndStatus(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	ctx := t.Context()
	input := domain.TrackedApplication{
		TokenID:        "token-1",
		IdempotencyKey: "create-1",
		ProfileID:      "profile-1",
		Company:        "Acme",
		Role:           "Designer",
		Status:         domain.StatusDraft,
		Note:           "  Private note  ",
	}
	created, replayed, err := environment.Store.CreateTrackedApplication(ctx, input, environment.Now)
	if err != nil {
		t.Fatal(err)
	}
	if replayed || created.Status != domain.StatusDraft || created.Title != "Designer · Acme" {
		t.Fatalf("created = %+v, replayed %v", created, replayed)
	}
	repeated, replayed, err := environment.Store.CreateTrackedApplication(ctx, input, environment.Now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !replayed || repeated.ID != created.ID {
		t.Fatalf("replay = %+v, %v", repeated, replayed)
	}
	var count int
	if err := environment.DB.QueryRow(`SELECT COUNT(*) FROM "Application" WHERE "company" = 'Acme'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("application count = %d", count)
	}
	changed := input
	changed.Company = "Different"
	if _, _, err := environment.Store.CreateTrackedApplication(ctx, changed, environment.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("changed idempotency payload error = %v", err)
	}
	statusInput := domain.StatusChangeInput{
		ApplicationID:     created.ID,
		ProfileID:         "profile-1",
		To:                domain.StatusDeclined,
		ExpectedUpdatedAt: created.UpdatedAt,
		Now:               environment.Now.Add(time.Minute),
	}
	declined, err := environment.Store.ChangeApplicationStatus(ctx, statusInput)
	if err != nil {
		t.Fatal(err)
	}
	if declined.Status != domain.StatusDeclined || declined.SentAt != nil || declined.FurthestStage != nil {
		t.Errorf("declined application = %+v", declined)
	}
	if _, err := environment.Store.ChangeApplicationStatus(ctx, statusInput); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale revision error = %v", err)
	}
}

func TestAlreadySentStatusKeepsHistory(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	input := domain.StatusChangeInput{
		ApplicationID:     "app-sent",
		ProfileID:         "profile-1",
		To:                domain.StatusInterview,
		ExpectedUpdatedAt: environment.Now.Add(-24 * time.Hour),
		Now:               environment.Now.Add(time.Minute),
	}
	updated, err := environment.Store.ChangeApplicationStatus(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != domain.StatusInterview || updated.FurthestStage == nil || *updated.FurthestStage != domain.StageInterview {
		t.Errorf("updated application = %+v", updated)
	}
	if updated.SentAt == nil || !updated.SentAt.Equal(environment.Now.Add(-24*time.Hour)) {
		t.Errorf("sentAt changed: %v", updated.SentAt)
	}
	var previousBoardSort int
	if err := environment.DB.QueryRow(`SELECT "previousBoardSort" FROM "StatusEvent" WHERE "applicationId" = 'app-sent'`).Scan(&previousBoardSort); err != nil {
		t.Fatal(err)
	}
	if previousBoardSort != 4 {
		t.Errorf("previous board sort = %d", previousBoardSort)
	}
	input.ExpectedUpdatedAt = updated.UpdatedAt
	input.Now = updated.UpdatedAt.Add(time.Microsecond)
	input.To = domain.StatusOffer
	updated, err = environment.Store.ChangeApplicationStatus(t.Context(), input)
	if err != nil || !updated.UpdatedAt.Equal(input.ExpectedUpdatedAt.Add(time.Millisecond)) {
		t.Fatalf("sub-millisecond update: %v, %v", updated.UpdatedAt, err)
	}
	input.ProfileID = "profile-2"
	input.ExpectedUpdatedAt = updated.UpdatedAt
	if _, err := environment.Store.ChangeApplicationStatus(t.Context(), input); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cross-profile status error = %v", err)
	}
}

func TestStatusEventKeepsOccurrenceTime(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	occurrence := environment.Now.Add(-48 * time.Hour)
	updated, err := environment.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID:     "app-sent",
		ProfileID:         "profile-1",
		To:                domain.StatusInterview,
		ExpectedUpdatedAt: environment.Now.Add(-24 * time.Hour),
		Now:               occurrence,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantRevision := environment.Now.Add(-24*time.Hour + time.Millisecond)
	if !updated.UpdatedAt.Equal(wantRevision) {
		t.Errorf("updatedAt = %s, want monotonic revision %s", updated.UpdatedAt, wantRevision)
	}
	var raw any
	if err := environment.DB.QueryRow(`SELECT "at" FROM "StatusEvent" WHERE "applicationId" = 'app-sent'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if at := snapshotTestTimestamp(t, raw); !at.Equal(occurrence) {
		t.Errorf("event at = %s, want occurrence time %s", at, occurrence)
	}
}

func TestPaginationSearchAndScope(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	ctx := t.Context()
	companies := []string{"100% Remote", "Acme", "Globex"}
	for index, company := range companies {
		input := domain.TrackedApplication{
			TokenID:        "token-page",
			IdempotencyKey: "page-" + string(rune('a'+index)),
			ProfileID:      "profile-1",
			Company:        company,
			Role:           "Designer",
			Status:         domain.StatusDraft,
		}
		if _, _, err := environment.Store.CreateTrackedApplication(ctx, input, environment.Now.Add(time.Duration(index+1)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	first, err := environment.Store.ListApplications(ctx, domain.ApplicationFilter{ProfileID: "profile-1", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 2 || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	cursor, err := domain.DecodeCursor(*first.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	second, err := environment.Store.ListApplications(ctx, domain.ApplicationFilter{
		ProfileID: "profile-1",
		Limit:     2,
		Cursor:    &cursor,
	})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, application := range append(first.Items, second.Items...) {
		if seen[application.ID] {
			t.Errorf("duplicate application %s across pages", application.ID)
		}
		seen[application.ID] = true
	}
	if len(seen) != 4 {
		t.Errorf("paginated IDs = %v", seen)
	}
	literal, err := environment.Store.ListApplications(ctx, domain.ApplicationFilter{ProfileID: "profile-1", Search: "%"})
	if err != nil {
		t.Fatal(err)
	}
	if len(literal.Items) != 1 || literal.Items[0].Company != "100% Remote" {
		t.Errorf("literal search = %+v", literal.Items)
	}
	otherProfile, err := environment.Store.ListApplications(ctx, domain.ApplicationFilter{ProfileID: "profile-2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(otherProfile.Items) != 1 || otherProfile.Items[0].ID != "app-other" {
		t.Errorf("other profile = %+v", otherProfile.Items)
	}
}
