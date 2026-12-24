//go:build integration

package storetest

import "time"

// SeedDocuments adds identical document/version fixtures for store and API
// contract tests. JSON is valid JSONB even when it intentionally fails the
// application's unit or trimming schema.
func (e *Env) SeedDocuments() {
	e.T.Helper()
	e.applicationScope("app-empty", "profile-1", nil, false)
	e.applicationScope("app-invalid", "profile-1", nil, false)
	e.applicationScope("app-archived", "profile-1", &e.Now, false)
	e.applicationScope("app-review", "profile-1", nil, true)
	e.applicationScope("app-orphan", nil, nil, false)

	e.document("doc-resume", "app-sent", "RESUME", `[
		{"id":"summary","label":"Summary","text":"Current summary","unverified":["Check"],"serves":[{"line":"Current summary","requirements":["Go"]}]},
		{"id":"experience:1","label":"Role","text":"Led Go projects"}
	]`, nil, "tailor-resume@1", `[
		{"kind":"unit","unit":{"id":"skills","label":"Skills","text":"Go"},"index":1,"byHand":true},
		{"kind":"bullets","unitId":"experience:1","label":"Role","lines":["Old bullet"]}
	]`, e.Now.Add(-2*time.Hour))
	e.document("doc-letter", "app-sent", "COVER_LETTER", `[]`, nil, nil, nil, e.Now.Add(-3*time.Hour))
	e.document("doc-email", "app-sent", "EMAIL", `[{"id":"subject","label":"Subject","text":"Hello"}]`, nil, nil, nil, e.Now.Add(-4*time.Hour))
	e.document("doc-other", "app-other", "RESUME", `[{"id":"secret","label":"Secret","text":"Other profile"}]`, nil, nil, nil, e.Now.Add(-6*time.Hour))
	e.document("doc-invalid", "app-invalid", "RESUME", `[
		{"id":"bad","label":"Bad","text":"One"},
		{"id":"bad","label":"Bad","text":"Two"}
	]`, nil, nil, `{"kind":"unit"}`, e.Now.Add(-7*time.Hour))
	e.document("doc-archived", "app-archived", "RESUME", `[]`, nil, nil, nil, e.Now.Add(-8*time.Hour))
	e.document("doc-review", "app-review", "RESUME", `[]`, nil, nil, nil, e.Now.Add(-8*time.Hour))
	e.document("doc-orphan", "app-orphan", "RESUME", `[]`, nil, nil, nil, e.Now.Add(-8*time.Hour))

	e.version("ver-old", "doc-resume", `[{"id":"summary","label":"Summary","text":"Old summary"}]`, "WRITTEN", "First draft", nil, e.Now.Add(-5*time.Hour))
	e.version("ver-new", "doc-resume", `[{"id":"summary","label":"Summary","text":"Current summary"}]`, "REFINED", "Sharper", "refine@2+own", e.Now.Add(-1*time.Hour))
	e.version("ver-letter", "doc-letter", `[]`, "BY_HAND", "Letter edit", nil, e.Now.Add(-2*time.Hour))
	e.version("ver-other", "doc-other", `[{"id":"secret","label":"Secret","text":"Other profile"}]`, "WRITTEN", "Other", nil, e.Now.Add(-6*time.Hour))
	e.version("ver-invalid", "doc-invalid", `[{"id":"bad","text":"Missing label"}]`, "BY_HAND", "Bad legacy", nil, e.Now.Add(-7*time.Hour))

}

func (e *Env) document(
	id string,
	applicationID string,
	kind string,
	units string,
	themeID any,
	writtenWith any,
	trimmed any,
	updatedAt time.Time,
) {
	e.T.Helper()
	e.Exec(`INSERT INTO "Document" (
		"id", "applicationId", "kind", "units", "themeId", "writtenWith", "trimmed", "updatedAt"
	) VALUES (?, ?, ?, `+e.JSONPlaceholder()+`, ?, ?, `+e.JSONPlaceholder()+`, ?)`,
		id,
		applicationID,
		kind,
		units,
		themeID,
		writtenWith,
		trimmed,
		documentFixtureTime(updatedAt),
	)
}

func (e *Env) version(
	id string,
	documentID string,
	units string,
	cause string,
	detail string,
	writtenWith any,
	createdAt time.Time,
) {
	e.T.Helper()
	e.Exec(`INSERT INTO "DocumentVersion" (
		"id", "documentId", "units", "cause", "detail", "writtenWith", "createdAt"
	) VALUES (?, ?, `+e.JSONPlaceholder()+`, ?, ?, ?, ?)`,
		id,
		documentID,
		units,
		cause,
		detail,
		writtenWith,
		documentFixtureTime(createdAt),
	)
}

func (e *Env) applicationScope(
	id string,
	profileID any,
	archivedAt *time.Time,
	awaitingReview bool,
) {
	e.T.Helper()
	var archived any
	if archivedAt != nil {
		archived = documentFixtureTime(*archivedAt)
	}
	created := documentFixtureTime(e.Now.Add(-24 * time.Hour))
	e.Exec(`INSERT INTO "Application" (
		"id", "profileId", "title", "company", "role", "awaitingReview", "archivedAt", "createdAt", "updatedAt"
	) VALUES (?, ?, '', '', '', ?, ?, ?, ?)`,
		id,
		profileID,
		awaitingReview,
		archived,
		created,
		created,
	)
}

func documentFixtureTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
}
