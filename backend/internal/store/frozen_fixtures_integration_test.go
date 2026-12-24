//go:build integration

package store_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func seedSnapshotApplication(t *testing.T, environment *storetest.Env) domain.Application {
	t.Helper()
	createdAt := fixtureTime(environment.Now.Add(-48 * time.Hour))
	fields := map[string]string{
		"name":     "Ada Lovelace",
		"headline": "Wrong shared headline",
		"summary":  "Wrong shared summary",
		"email":    "ada@example.com",
		"city":     "London",
		"country":  "UK",
		"showAge":  "true",
		"links":    "[{\"url\":\"https://github.com/ada\"},{\"label\":\"Portfolio\",\"url\":\"https://example.com\"}]",
	}
	for key, value := range fields {
		environment.Exec("INSERT INTO \"ProfileField\" (\"key\", \"value\", \"updatedAt\") VALUES (?, ?, ?)", key, value, createdAt)
	}
	profileSettings, err := json.Marshal(map[string]string{
		"baseThemeId":     "theme-base",
		"resumeSections":  "{\"order\":[\"summary\",\"skills\"],\"off\":[\"skills\"],\"titles\":{\"summary\":\"Profile\"},\"entrySkills\":false}",
		"experienceOrder": "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	environment.Exec(
		"UPDATE \"Profile\" SET \"headline\" = 'Snapshot headline', \"summary\" = 'Snapshot summary', \"settings\" = "+environment.JSONPlaceholder()+" WHERE \"id\" = 'profile-1'",
		string(profileSettings),
	)
	for _, theme := range []struct {
		id       string
		name     string
		headFont string
		bodyFont string
		accent   string
		layout   string
		heading  string
	}{
		{"theme-base", "Base", "INTER", "INTER", "#111111", "SPLIT", "CAPS"},
		{"theme-resume", "Resume", "LORA", "GEIST", "#123456", "COLUMNS", "WIDE"},
	} {
		environment.Exec(
			"INSERT INTO \"Theme\" (\"id\", \"builtIn\", \"name\", \"headFont\", \"bodyFont\", \"accent\", \"layout\", \"headingStyle\", \"createdAt\", \"updatedAt\") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			theme.id, false, theme.name, theme.headFont, theme.bodyFont, theme.accent, theme.layout, theme.heading, createdAt, createdAt,
		)
	}
	for _, setting := range []struct {
		key   string
		value string
	}{{"paper", "LETTER"}, {"dateFormat", "NUMERIC"}, {"includeRefs", "true"}, {"entrySkills", "false"}} {
		environment.Exec("INSERT INTO \"Setting\" (\"key\", \"value\", \"updatedAt\") VALUES (?, ?, ?)", setting.key, setting.value, createdAt)
	}
	environment.Exec("INSERT INTO \"Skill\" (\"id\", \"profileId\", \"name\", \"sort\", \"group\", \"createdAt\") VALUES ('skill-1', 'profile-1', 'Go', 0, 'Backend', ?)", createdAt)
	environment.Exec("INSERT INTO \"Language\" (\"id\", \"name\", \"level\", \"sort\", \"createdAt\") VALUES ('language-1', 'English', 'NATIVE', 0, ?)", createdAt)
	for _, experience := range []struct {
		id        string
		role      string
		startYear int
		sort      int
	}{{"exp-manual-first", "Engineer", 2020, 1}, {"exp-newer", "Lead", 2024, 2}} {
		environment.Exec(
			"INSERT INTO \"Experience\" (\"id\", \"profileId\", \"role\", \"company\", \"startYear\", \"sort\", \"createdAt\", \"updatedAt\") VALUES (?, 'profile-1', ?, 'Acme', ?, ?, ?, ?)",
			experience.id, experience.role, experience.startYear, experience.sort, createdAt, createdAt,
		)
	}
	environment.Exec("INSERT INTO \"ExperienceSkill\" (\"experienceId\", \"skillId\") VALUES ('exp-manual-first', 'skill-1')")
	environment.Exec("INSERT INTO \"Project\" (\"id\", \"profileId\", \"name\", \"startYear\", \"sort\", \"createdAt\", \"updatedAt\") VALUES ('project-1', 'profile-1', 'Project', 2022, 0, ?, ?)", createdAt, createdAt)
	environment.Exec("INSERT INTO \"ProjectSkill\" (\"projectId\", \"skillId\") VALUES ('project-1', 'skill-1')")
	environment.Exec("INSERT INTO \"Education\" (\"id\", \"profileId\", \"degree\", \"startYear\", \"sort\", \"createdAt\", \"updatedAt\") VALUES ('education-1', 'profile-1', 'Degree', 2018, 0, ?, ?)", createdAt, createdAt)
	environment.Exec("INSERT INTO \"Certification\" (\"id\", \"profileId\", \"name\", \"createdAt\", \"updatedAt\") VALUES ('certification-1', 'profile-1', 'Certification', ?, ?)", createdAt, createdAt)
	environment.Exec("INSERT INTO \"Publication\" (\"id\", \"profileId\", \"citation\", \"createdAt\", \"updatedAt\") VALUES ('publication-1', 'profile-1', 'Publication', ?, ?)", createdAt, createdAt)
	environment.Exec("INSERT INTO \"Reference\" (\"id\", \"profileId\", \"name\", \"createdAt\", \"updatedAt\") VALUES ('reference-1', 'profile-1', 'Reference', ?, ?)", createdAt, createdAt)
	environment.Exec("INSERT INTO \"CustomSection\" (\"id\", \"profileId\", \"title\", \"format\", \"countsAs\", \"createdAt\", \"updatedAt\") VALUES ('section-1', 'profile-1', 'Awards', 'ENTRIES', 'EXTRA_ACTIVITIES', ?, ?)", createdAt, createdAt)
	environment.Exec("INSERT INTO \"CustomItem\" (\"id\", \"sectionId\", \"title\", \"sort\", \"createdAt\", \"updatedAt\") VALUES ('item-1', 'section-1', 'Award', 0, ?, ?)", createdAt, createdAt)
	environment.Exec("INSERT INTO \"Fact\" (\"id\", \"applicationId\", \"text\", \"sort\", \"createdAt\", \"updatedAt\") VALUES ('fact-1', NULL, 'Profile fact', 0, ?, ?)", createdAt, createdAt)

	application, _, err := environment.Store.CreateTrackedApplication(t.Context(), domain.TrackedApplication{
		TokenID:        "token-snapshot",
		IdempotencyKey: "snapshot-application",
		ProfileID:      "profile-1",
		Company:        "Acme",
		Role:           "Designer",
		Status:         domain.StatusDraft,
	}, environment.Now)
	if err != nil {
		t.Fatal(err)
	}
	extracted, err := json.Marshal(map[string]any{
		"title": nil, "company": "Acme", "role": "Designer", "location": nil,
		"mode": nil, "salary": nil, "deadline": nil, "requirements": []any{},
		"asksForReferences": true, "language": "English",
	})
	if err != nil {
		t.Fatal(err)
	}
	environment.Exec("UPDATE \"Application\" SET \"extracted\" = "+environment.JSONPlaceholder()+" WHERE \"id\" = '"+application.ID+"'", string(extracted))
	environment.Exec(
		"INSERT INTO \"Document\" (\"id\", \"applicationId\", \"kind\", \"units\", \"themeId\", \"updatedAt\") VALUES ('document-resume', ?, 'RESUME', "+environment.JSONPlaceholder()+", 'theme-resume', ?)",
		application.ID, "[]", createdAt,
	)
	environment.Exec(
		"INSERT INTO \"Document\" (\"id\", \"applicationId\", \"kind\", \"units\", \"themeId\", \"updatedAt\") VALUES ('document-letter', ?, 'COVER_LETTER', "+environment.JSONPlaceholder()+", NULL, ?)",
		application.ID, "[]", createdAt,
	)
	return application
}

func fixtureTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
}
