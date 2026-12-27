package jobsearch

import "testing"

func fixturePosting() FoundPosting {
	value := false
	return FoundPosting{URL: "https://careers.northwind.example/jobs/123", Company: "Northwind GmbH", Title: "Senior Frontend Engineer (m/w/d)", Place: "10115 Berlin, Germany", Remote: &value, Description: longDescription}
}

const longDescription = "We are looking for someone to build our shop with us. You will work in a small team, ship often and talk to the people who use what we make. You know your way around TypeScript and React, care about accessibility and like to explain what you did. We offer a yearly budget for learning and four weeks of holidays."

func TestPortalNormalizationMatchesLegacyFixtures(t *testing.T) {
	if got := CompanyKey("Acme GmbH & Co. KG"); got != "acme" {
		t.Fatal(got)
	}
	if got := CompanyKey("Société Générale SA"); got != "societe generale" {
		t.Fatal(got)
	}
	if got := TitleKey("Softwareentwickler*in"); got != "softwareentwickler" {
		t.Fatal(got)
	}
	for _, level := range []string{"Senior Frontend Engineer (m/w/d)", "Senior Frontend Engineer m/f/d", "Senior Frontend Engineer (all genders)"} {
		if TitleKey(level) != "senior frontend engineer" {
			t.Fatal(level)
		}
	}
	if CityKey("Düsseldorf") != "dusseldorf" || CityKey("10115 Berlin, Germany") != "berlin" {
		t.Fatal("city normalization")
	}
	if !IsBoardLink("https://de.indeed.com/viewjob?jk=2") || IsBoardLink("https://careers.northwind.example/jobs/1") {
		t.Fatal("board link classification")
	}
	if TextOverlap(longDescription, longDescription) != 1 || TextOverlap(longDescription, "Something else entirely, about bread and baking.") != 0 {
		t.Fatal("trigram comparison")
	}
	changed := fixturePosting()
	changed.URL = "https://careers.northwind.example/jobs/123?utm_source=linkedin"
	changed.Title = "Frontend Engineer, Senior"
	changed.Description = ""
	if SameJob(fixturePosting(), changed) != 2 {
		t.Fatal("tracking-insensitive employer link must merge")
	}
	changed = fixturePosting()
	changed.URL = "https://www.adzuna.de/details/1"
	changed.Company = "Northwind"
	changed.Title = "Senior Frontend Engineer"
	changed.Place = "Berlin"
	changed.Description = "Short."
	if SameJob(fixturePosting(), changed) != 3 {
		t.Fatal("same employer/title/city must merge")
	}
	changed.Place = "Hamburg"
	if SameJob(fixturePosting(), changed) != 0 {
		t.Fatal("different cities must not merge")
	}
	changed = fixturePosting()
	changed.Company = "Contoso GmbH"
	if SameJob(fixturePosting(), changed) != 0 {
		t.Fatal("different companies must not merge")
	}
	if ExcludedEmployer("Deloitte Consulting GmbH", []string{"Deloitte"}) != "Deloitte" || ExcludedEmployer("Honeywell", []string{"EY"}) != "" || ExcludedEmployer("Bainbridge", []string{"Bain"}) != "" {
		t.Fatal("employer whole-word rules")
	}
}

func TestQueryAndSafeLinkValidation(t *testing.T) {
	query := DefaultQuery()
	query.Keywords = "  Backend engineer  "
	query.Country = "nl"
	if query.Country != "nl" {
		t.Fatal(query.Country)
	}
	query.Keywords = ""
	if _, err := query.Validate(true); err == nil {
		t.Fatal("empty keywords accepted")
	}
	if got := SafeLink("javascript:alert(1)"); got != "" {
		t.Fatal(got)
	}
	if got := SafeLink("http://user:password@example.invalid/jobs"); got != "" {
		t.Fatal(got)
	}
	if got := LinkKey("HTTPS://www.Careers.Example/jobs/one/?utm_source=a&country=nl"); got != "careers.example/jobs/one?country=nl" {
		t.Fatal(got)
	}
	query.Country = "US"
	if _, err := query.Validate(true); err == nil {
		t.Fatal("non-canonical country accepted")
	}
	query.Country = "US"
	if _, err := query.Validate(true); err == nil {
		t.Fatal("non-canonical country accepted")
	}
	query.Country = "nl"
	query.RadiusKM = intPointer(13)
	if _, err := query.Validate(true); err == nil {
		t.Fatal("unknown radius accepted")
	}
}
