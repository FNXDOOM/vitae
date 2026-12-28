//go:build integration

package store_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func seedTranslationSource(t *testing.T) (*storetest.Env, store.TranslationCommand) {
	return storetest.SeedTranslationCommand(t)
}

func TestProfileTranslationCopiesByIDAndRefusesDuplicateOrStaleWork(t *testing.T) {
	e, command := seedTranslationSource(t)
	start, err := e.Store.BeginProfileTranslation(t.Context(), command, e.Now)
	if err != nil || start.Replayed || start.Status != "QUEUED" || start.ProfileID == command.SourceID {
		t.Fatalf("start = %+v %v", start, err)
	}
	var raw string
	if err := e.DB.QueryRow(unitSQLParam(`SELECT source FROM "GoProfileTranslation" WHERE id=?`), start.ProfileID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "private@fixture.invalid") || strings.Contains(raw, "private-phone") || strings.Contains(raw, "Fixture Candidate") {
		t.Fatalf("translation source contains private data")
	}
	if !strings.Contains(raw, "Product designer") || !strings.Contains(raw, "Awards") {
		t.Fatalf("translatable text missing from scoped profile")
	}
	var copied string
	if err := e.DB.QueryRow(`SELECT "profileId" FROM "Skill" LIMIT 1 OFFSET 2`).Scan(&copied); err != nil {
		t.Fatal(err)
	}
	if copied != start.ProfileID {
		t.Fatalf("wrong copied profile ID: %s", copied)
	}
	e.Exec(`UPDATE "Profile" SET name='Source changed' WHERE id='profile-1'`)
	replayed, err := e.Store.BeginProfileTranslation(t.Context(), command, e.Now)
	if err != nil || !replayed.Replayed || replayed.ProfileID != start.ProfileID || replayed.Status != "QUEUED" {
		t.Fatalf("replay = %+v %v", replayed, err)
	}
	conflict := command
	conflict.Name = "Different payload"
	changed, err := e.Store.BeginProfileTranslation(t.Context(), conflict, e.Now)
	if err == nil || changed.ProfileID != "" {
		t.Fatalf("idempotency mismatch was accepted: %+v %v", changed, err)
	}
	fresh := command
	fresh.Key = "different-request-123456"
	fresh.Revision = "obsolete"
	if _, err := e.Store.BeginProfileTranslation(t.Context(), fresh, e.Now); err == nil {
		t.Fatal("stale source revision was accepted")
	}
}

func TestProfileTranslationReservesAndCommitsAllDeclaredFields(t *testing.T) {
	e, command := seedTranslationSource(t)
	started, err := e.Store.BeginProfileTranslation(t.Context(), command, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimProfileTranslation(t.Context(), started.ProfileID)
	if err != nil || !claimed {
		t.Fatalf("claim = %v %v", claimed, err)
	}
	_, duplicate, err := e.Store.ClaimProfileTranslation(t.Context(), started.ProfileID)
	if err != nil || duplicate {
		t.Fatalf("second claim = %v %v", duplicate, err)
	}
	if err := e.Store.ReserveProfileTranslation(t.Context(), execution); err != nil {
		t.Fatal(err)
	}
	execution.ProviderStarted = true
	parts, _, err := store.DecodeProfileTranslationSource(execution.Source)
	if err != nil {
		t.Fatal(err)
	}
	parts.Headline, parts.Summary = "Diseñador de producto", "Herramientas backend tranquilas."
	parts.Skills[0].Name, parts.Skills[0].Group = "Pruebas", "Métodos"
	parts.Skills[1].Name = "pruebas"
	parts.Experience[0].Role = "Diseñador"
	parts.Experience[0].Bullets = "Dirigí la investigación\nEntregué tokens"
	parts.CustomSections[0].Title = "Premios"
	parts.CustomSections[0].Items[0].Title = "Mejor app"
	section := &parts.CustomSections[0]
	sectionID, itemID := section.ID, section.Items[0].ID
	section.ID, section.Items[0].ID = "awards", "award-one"
	if err := e.Store.CompleteProfileTranslation(t.Context(), execution, parts); err == nil {
		t.Fatal("foreign item accepted")
	}
	var original string
	if err := e.DB.QueryRow(`SELECT title FROM "CustomItem" WHERE id='award-one'`).Scan(&original); err != nil || original != "Best app" {
		t.Fatalf("source item=%q err=%v", original, err)
	}
	section.ID, section.Items[0].ID = sectionID, itemID
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id='translation-token'`)
	if err := e.Store.CompleteProfileTranslation(t.Context(), execution, parts); err == nil {
		t.Fatal("read-only write accepted")
	}
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=false WHERE id='translation-token'`)
	if err := e.Store.CompleteProfileTranslation(t.Context(), execution, parts); err != nil {
		t.Fatal(err)
	}
	var cleared string
	if err := e.DB.QueryRow(`SELECT source FROM "GoProfileTranslation"`).Scan(&cleared); err != nil || cleared != "{}" {
		t.Fatal("terminal source retained", err)
	}
	if _, ok, err := e.Store.ClaimProfileTranslation(t.Context(), execution.ID); err != nil || ok {
		t.Fatal("terminal re-claim", err)
	}
	scope, err := e.Store.ProfileTranslationStatus(t.Context(), command.TokenID, command.SourceID, started.ProfileID, e.Now)
	if err != nil || scope.Status != "DONE" {
		t.Fatalf("status = %+v %v", scope, err)
	}
	details, err := e.Store.ProfileManagement(t.Context(), started.ProfileID)
	if err != nil || details.Name != "Español" || details.Revision == "" {
		t.Fatalf("clone details = %+v %v", details, err)
	}
	var settings string
	if err := e.DB.QueryRow(unitSQLParam(`SELECT settings FROM "Profile" WHERE id=?`), started.ProfileID).Scan(&settings); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(settings), &decoded); err != nil || decoded["resumeLanguage"] != "Spanish" {
		t.Fatalf("resume language = %+v %v", decoded, err)
	}
	var role, name, groupName string
	if err := e.DB.QueryRow(`SELECT role FROM "Experience" WHERE "profileId"='` + started.ProfileID + `'`).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.QueryRow(`SELECT name,"group" FROM "Skill" WHERE "profileId"='`+started.ProfileID+`' ORDER BY sort`).Scan(&name, &groupName); err != nil {
		t.Fatal(err)
	}
	if role != "Diseñador" || name != "Pruebas" || groupName != "Métodos" {
		t.Fatalf("translated fields = %s %s %s", role, name, groupName)
	}
	var originalRole string
	if err := e.DB.QueryRow(`SELECT role FROM "Experience" WHERE id='experience-one'`).Scan(&originalRole); err != nil || originalRole != "Designer" {
		t.Fatalf("original changed: %q %v", originalRole, err)
	}
	var derivedSkill string
	if err := e.DB.QueryRow(`SELECT "skillId" FROM "ExperienceSkill" WHERE "experienceId"='` + parts.Experience[0].ID + `'`).Scan(&derivedSkill); err != nil || derivedSkill == "skill-research" {
		t.Fatalf("copied skill link = %q %v", derivedSkill, err)
	}
	stopped, err := e.Store.StopProfileTranslation(t.Context(), execution.ID, e.Now)
	if err != nil || stopped {
		t.Fatalf("committed outcome was changed by stale stop: %v %v", stopped, err)
	}
}
