//go:build integration

package storetest

import (
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
)

type PortalFixture struct {
	Command jobsearch.Command
	JobID   string
	Query   jobsearch.Query
}

func SeedPortal(t *testing.T) (*Env, PortalFixture) {
	t.Helper()
	e := New(t)
	return e, SeedPortalInto(t, e)
}

func SeedPortalInto(t *testing.T, e *Env) PortalFixture {
	t.Helper()
	e.Store.ConfigureJobSearch(func(name string) string {
		if name == "DOSSIER_JOBS_SOURCE" {
			return "freehire"
		}
		return ""
	})
	e.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES ('portals',?,?), ('excludedEmployers','["Banned Consulting"]',?)`, `{"FREEHIRE":{"on":true,"fields":{},"acceptedAt":null}}`, e.Now, e.Now)
	e.Exec(`INSERT INTO "PersonalToken" (id,name,hash,"passwordFingerprint","readOnly","createdAt") VALUES ('portal-token','Portal fixture','0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef','fixture-fingerprint',FALSE,?)`, e.Now)
	e.Exec(`INSERT INTO "Posting" (id,source,"externalId",title,company,place,remote,salary,description,complete,url,"lastFoundAt","matchCompany","createdAt","updatedAt") VALUES ('existing-complete','OTHER_PORTAL','one','Senior Backend Engineer (m/w/d)','Northwind GmbH','10115 Berlin, Germany',FALSE,'90000 EUR','This is a complete source description that must not be replaced by a shorter preview.',TRUE,'https://careers.northwind.example/jobs/123',?,'northwind',?,?)`, e.Now.AddDate(0, 0, -1), e.Now.AddDate(0, 0, -1), e.Now.AddDate(0, 0, -1))
	query := jobsearch.DefaultQuery()
	query.Keywords = "Backend engineer"
	query.Place = "Berlin"
	query.Country = "nl"
	query.RemoteOnly = false
	return PortalFixture{Command: jobsearch.Command{TokenID: "portal-token", ProfileID: "profile-1", RequestKey: "portal-request-key", Query: &query}, Query: query}
}
