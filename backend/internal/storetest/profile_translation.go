//go:build integration

package storetest

import (
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func SeedTranslationCommand(t *testing.T) (*Env, store.TranslationCommand) {
	e := New(t)
	return e, SeedProfileTranslation(t, e)
}

// SeedProfileTranslation fills a caller-owned disposable database with small
// fixture rows. Contacts differ from fields eligible for the model.
func SeedProfileTranslation(t *testing.T, e *Env) store.TranslationCommand {
	t.Helper()
	e.Exec(`UPDATE "Profile" SET headline='Product designer',summary='Calm backend tools.' WHERE id='profile-1'`)
	e.Exec(`INSERT INTO "PersonalToken" (id,name,hash,"passwordFingerprint","readOnly","createdAt") VALUES ('translation-token','Translation fixture','0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef','fixture-fingerprint',FALSE,?)`, e.Now.Add(-time.Hour))
	e.Exec(`INSERT INTO "ProfileField" (key,value,"updatedAt") VALUES ('name','Fixture Candidate',?),('email','private@fixture.invalid',?),('phone','private-phone',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, e.Now, e.Now, e.Now)
	e.Exec(`INSERT INTO "Language" (id,name,level,sort,"createdAt") VALUES ('language-1','Spanish','B1',0,?)`, e.Now)
	e.Exec(`INSERT INTO "Skill" (id,"profileId",name,sort,"group","createdAt") VALUES ('skill-research','profile-1','Research',0,'Methods',?),('skill-testing','profile-1','Testing',1,'',?)`, e.Now, e.Now)
	e.Exec(`INSERT INTO "Experience" (id,"profileId",role,company,bullets,sort,"createdAt","updatedAt") VALUES ('experience-one','profile-1','Designer','Northwind','Led research\nShipped tokens',0,?,?)`, e.Now, e.Now)
	e.Exec(`INSERT INTO "ExperienceSkill" ("experienceId","skillId") VALUES ('experience-one','skill-research')`)
	e.Exec(`INSERT INTO "CustomSection" (id,"profileId",title,format,"countsAs","createdAt","updatedAt") VALUES ('awards','profile-1','Awards','ENTRIES','EXTRA_ACTIVITIES',?,?)`, e.Now, e.Now)
	e.Exec(`INSERT INTO "CustomItem" (id,"sectionId",title,details,"createdAt","updatedAt") VALUES ('award-one','awards','Best app','Calm tools',?,?)`, e.Now, e.Now)
	revision, err := e.Store.ProfileManagement(t.Context(), "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	return store.TranslationCommand{TokenID: "translation-token", SourceID: "profile-1", Key: "translate-key-123456789", Name: "Español", Language: "Spanish", Revision: revision.Revision}
}
