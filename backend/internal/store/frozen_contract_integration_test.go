//go:build integration

package store_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestFirstSendSnapshotMatchesWebContract(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	application := seedSnapshotApplication(t, environment)
	updated, err := environment.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID:     application.ID,
		ProfileID:         "profile-1",
		To:                domain.StatusSent,
		ExpectedUpdatedAt: application.UpdatedAt,
		Now:               environment.Now.Add(time.Minute),
		SentVia:           "PORTAL",
	})
	if err != nil {
		t.Fatal(err)
	}
	frozen, sections := readSnapshotColumns(t, environment, application.ID)
	var snapshot struct {
		Profile struct {
			Basics struct {
				Name     string `json:"name"`
				Headline string `json:"headline"`
				Summary  string `json:"summary"`
				Links    []struct {
					Label string `json:"label"`
					URL   string `json:"url"`
				} `json:"links"`
			} `json:"basics"`
			Skills []struct {
				ID string `json:"id"`
			} `json:"skills"`
			Experience []struct {
				ID       string   `json:"id"`
				SkillIDs []string `json:"skillIds"`
			} `json:"experience"`
		} `json:"profile"`
		Edited []string `json:"edited"`
		Added  []string `json:"added"`
		Themes map[string]struct {
			ID string `json:"id"`
		} `json:"themes"`
		Paper             string `json:"paper"`
		DateFormat        string `json:"dateFormat"`
		IncludeReferences bool   `json:"includeReferences"`
		EntrySkills       bool   `json:"entrySkills"`
		FollowedBase      bool   `json:"followedBase"`
	}
	if err := json.Unmarshal(frozen, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Profile.Basics.Name != "Ada Lovelace" || snapshot.Profile.Basics.Headline != "Snapshot headline" || snapshot.Profile.Basics.Summary != "Snapshot summary" {
		t.Errorf("snapshot basics = %+v", snapshot.Profile.Basics)
	}
	if len(snapshot.Profile.Basics.Links) != 2 || snapshot.Profile.Basics.Links[0].Label != "GitHub" {
		t.Errorf("snapshot links = %+v", snapshot.Profile.Basics.Links)
	}
	if len(snapshot.Profile.Skills) != 1 || len(snapshot.Profile.Experience) != 2 || snapshot.Profile.Experience[0].ID != "exp-manual-first" {
		t.Errorf("snapshot profile lists = %+v", snapshot.Profile)
	}
	if len(snapshot.Profile.Experience[0].SkillIDs) != 1 || snapshot.Profile.Experience[0].SkillIDs[0] != "skill-1" {
		t.Errorf("snapshot experience skills = %v", snapshot.Profile.Experience[0].SkillIDs)
	}
	if snapshot.Themes["RESUME"].ID != "theme-resume" || snapshot.Themes["COVER_LETTER"].ID != "theme-base" {
		t.Errorf("snapshot themes = %+v", snapshot.Themes)
	}
	if snapshot.Paper != "LETTER" || snapshot.DateFormat != "NUMERIC" || !snapshot.IncludeReferences || snapshot.EntrySkills || !snapshot.FollowedBase {
		t.Errorf("snapshot send settings = %+v", snapshot)
	}
	if len(snapshot.Edited) != 0 || len(snapshot.Added) != 0 {
		t.Errorf("snapshot own marks = %v, %v", snapshot.Edited, snapshot.Added)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(frozen, &root); err != nil {
		t.Fatal(err)
	}
	var profile map[string]json.RawMessage
	if err := json.Unmarshal(root["profile"], &profile); err != nil {
		t.Fatal(err)
	}
	if _, exists := profile["photo"]; exists {
		t.Error("snapshot contains the live photo")
	}
	var layout struct {
		Order       []string          `json:"order"`
		Off         []string          `json:"off"`
		Titles      map[string]string `json:"titles"`
		EntrySkills *bool             `json:"entrySkills"`
	}
	if err := json.Unmarshal(sections, &layout); err != nil {
		t.Fatal(err)
	}
	if len(layout.Order) != 2 || layout.Order[0] != "summary" || layout.Order[1] != "skills" || len(layout.Off) != 1 || layout.Off[0] != "skills" || layout.Titles["summary"] != "Profile" || layout.EntrySkills == nil || *layout.EntrySkills {
		t.Errorf("snapshot sections = %s", sections)
	}
	var sentVia string
	if err := environment.DB.QueryRow("SELECT \"sentVia\" FROM \"Application\" WHERE \"id\" = '" + application.ID + "'").Scan(&sentVia); err != nil {
		t.Fatal(err)
	}
	if sentVia != "PORTAL" {
		t.Errorf("sentVia = %q", sentVia)
	}
	assertStatusEvents(t, environment, application.ID, 1)

	environment.Exec("UPDATE \"Profile\" SET \"summary\" = 'Changed later' WHERE \"id\" = 'profile-1'")
	environment.Exec("UPDATE \"Setting\" SET \"value\" = 'A4' WHERE \"key\" = 'paper'")
	if _, err := environment.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID:     application.ID,
		ProfileID:         "profile-1",
		To:                domain.StatusInterview,
		ExpectedUpdatedAt: updated.UpdatedAt,
		Now:               environment.Now.Add(2 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	frozenAfter, _ := readSnapshotColumns(t, environment, application.ID)
	if string(frozenAfter) != string(frozen) {
		t.Error("a later transition rewrote the first-send snapshot")
	}
}

func TestFirstSendPreservesOwnCopy(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	existing := []byte("{\"profile\":{\"basics\":{\"name\":\"Own name\",\"headline\":\"Own headline\",\"summary\":\"Own summary\",\"showAge\":true,\"links\":[]},\"skills\":[],\"languages\":[],\"experience\":[],\"projects\":[],\"education\":[],\"certifications\":[],\"publications\":[],\"references\":[],\"customSections\":[],\"facts\":[]},\"edited\":[\"header\"],\"added\":[\"custom-item:own\"]}")
	environment.Exec("UPDATE \"Application\" SET \"frozen\" = "+environment.JSONPlaceholder()+" WHERE \"id\" = 'app-other'", string(existing))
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
	if updated.Status != domain.StatusSent {
		t.Fatalf("updated application = %+v", updated)
	}
	frozen, _ := readSnapshotColumns(t, environment, "app-other")
	var snapshot struct {
		Profile struct {
			Basics struct {
				Name string `json:"name"`
			} `json:"basics"`
		} `json:"profile"`
		Edited       []string        `json:"edited"`
		Added        []string        `json:"added"`
		FollowedBase bool            `json:"followedBase"`
		Themes       json.RawMessage `json:"themes"`
	}
	if err := json.Unmarshal(frozen, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Profile.Basics.Name != "Own name" || len(snapshot.Edited) != 1 || snapshot.Edited[0] != "header" || len(snapshot.Added) != 1 || snapshot.Added[0] != "custom-item:own" || !snapshot.FollowedBase || len(snapshot.Themes) == 0 {
		t.Errorf("own copy was not preserved: %s", frozen)
	}
}

func TestCreateTrackedApplicationReachesSentStatus(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	sentOn := environment.Now.Add(-48 * time.Hour).Truncate(time.Millisecond)
	input := domain.TrackedApplication{
		TokenID:        "token-sent-create",
		IdempotencyKey: "sent-create-key",
		ProfileID:      "profile-1",
		Company:        "Acme",
		Role:           "Designer",
		Status:         domain.StatusInterview,
		SentOn:         &sentOn,
	}
	created, replayed, err := environment.Store.CreateTrackedApplication(t.Context(), input, environment.Now)
	if err != nil {
		t.Fatal(err)
	}
	if replayed || created.Status != domain.StatusInterview || created.SentAt == nil || !created.SentAt.Equal(sentOn) || created.FurthestStage == nil || *created.FurthestStage != domain.StageInterview {
		t.Fatalf("created application = %+v, replayed %v", created, replayed)
	}
	frozen, _ := readSnapshotColumns(t, environment, created.ID)
	if len(frozen) == 0 || string(frozen) == "null" {
		t.Fatalf("created application snapshot = %s", frozen)
	}
	assertStatusEvents(t, environment, created.ID, 2)
	repeated, replayed, err := environment.Store.CreateTrackedApplication(t.Context(), input, environment.Now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !replayed || repeated.ID != created.ID {
		t.Fatalf("replay = %+v, %v", repeated, replayed)
	}
	assertStatusEvents(t, environment, created.ID, 2)
}

func TestCreateTrackedApplicationSeparatesEventAndRevisionTimes(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	sentOn := environment.Now.Add(2 * time.Hour)
	created, _, err := environment.Store.CreateTrackedApplication(t.Context(), domain.TrackedApplication{
		TokenID:        "token-future-send",
		IdempotencyKey: "future-send-key",
		ProfileID:      "profile-1",
		Company:        "Acme",
		Role:           "Designer",
		Status:         domain.StatusInterview,
		SentOn:         &sentOn,
	}, environment.Now)
	if err != nil {
		t.Fatal(err)
	}
	wantRevision := environment.Now.Add(2 * time.Millisecond)
	if !created.UpdatedAt.Equal(wantRevision) {
		t.Errorf("updatedAt = %s, want write revision %s", created.UpdatedAt, wantRevision)
	}
	if created.SentAt == nil || !created.SentAt.Equal(sentOn) {
		t.Errorf("sentAt = %v, want %s", created.SentAt, sentOn)
	}
	rows, err := environment.DB.QueryContext(t.Context(), `SELECT "id", "from", "to", "at" FROM "StatusEvent" WHERE "applicationId" = '`+created.ID+`' ORDER BY "from"`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type event struct {
		id   string
		from string
		to   string
		at   time.Time
	}
	events := []event{}
	for rows.Next() {
		var item event
		var raw any
		if err := rows.Scan(&item.id, &item.from, &item.to, &raw); err != nil {
			t.Fatal(err)
		}
		item.at = snapshotTestTimestamp(t, raw)
		events = append(events, item)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].from != "DRAFT" || events[0].to != "SENT" || events[1].from != "SENT" || events[1].to != "INTERVIEW" {
		t.Fatalf("status events = %+v", events)
	}
	for _, item := range events {
		if !item.at.Equal(sentOn) {
			t.Errorf("event %s at = %s, want occurrence time %s", item.to, item.at, sentOn)
		}
	}
	if events[0].id >= events[1].id {
		t.Errorf("same-time event IDs do not preserve write order: %q then %q", events[0].id, events[1].id)
	}
}

func snapshotTestTimestamp(t *testing.T, raw any) time.Time {
	t.Helper()
	switch value := raw.(type) {
	case time.Time:
		return value
	case int64:
		return time.UnixMilli(value).UTC()
	case float64:
		return time.UnixMilli(int64(value)).UTC()
	case []byte:
		return snapshotTestTimestamp(t, string(value))
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05"} {
			parsed, err := time.Parse(layout, value)
			if err == nil {
				return parsed
			}
		}
		t.Fatalf("invalid event timestamp %q", value)
	default:
		t.Fatalf("unsupported event timestamp type %T", raw)
	}
	return time.Time{}
}

func readSnapshotColumns(t *testing.T, environment *storetest.Env, applicationID string) ([]byte, []byte) {
	t.Helper()
	var frozen []byte
	var sections []byte
	if err := environment.DB.QueryRowContext(
		t.Context(),
		"SELECT \"frozen\", \"sections\" FROM \"Application\" WHERE \"id\" = '"+applicationID+"'",
	).Scan(&frozen, &sections); err != nil {
		t.Fatal(err)
	}
	return frozen, sections
}

func assertStatusEvents(t *testing.T, environment *storetest.Env, applicationID string, want int) {
	t.Helper()
	var count int
	if err := environment.DB.QueryRow("SELECT COUNT(*) FROM \"StatusEvent\" WHERE \"applicationId\" = '" + applicationID + "'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Errorf("status events for %s = %d, want %d", applicationID, count, want)
	}
}
