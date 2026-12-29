//go:build integration

package api

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const groupPath = "/api/mobile/v1/applications/app-sent/document-restore?profileId=profile-1"

func groupBody(t *testing.T, e *testAPI) map[string]any {
	t.Helper()
	db := e.database.Store
	app, err := db.GetApplication(t.Context(), "app-sent", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	var targets []map[string]any
	for _, kind := range []domain.DocumentKind{domain.DocumentKindResume, domain.DocumentKindCoverLetter, domain.DocumentKindEmail} {
		d, err := db.GetDocument(t.Context(), app.ID, "profile-1", kind)
		if err != nil {
			t.Fatal(err)
		}
		versions, err := db.ListDocumentVersions(t.Context(), app.ID, "profile-1", kind)
		if err != nil || len(versions) == 0 {
			t.Fatal("missing fixture", err)
		}
		targets = append(targets, map[string]any{"documentId": d.ID, "kind": kind, "expectedDocumentRevision": d.UpdatedAt,
			"expectedLatestVersionId": versions[0].ID, "versionId": versions[len(versions)-1].ID})
	}
	return map[string]any{"expectedApplicationRevision": app.UpdatedAt, "documents": targets}
}

func TestStandaloneDocumentGroup(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	db.Exec(`UPDATE "Application" SET status='DRAFT',"sentAt"=NULL WHERE id='app-sent'`)
	db.Exec(`INSERT INTO "DocumentVersion" (id,"documentId",units,cause,detail,"createdAt")
		VALUES ('ver-email','doc-email','[{"id":"subject","label":"Subject","text":"Previous subject"}]','WRITTEN','First draft',?)`, db.Now.Add(-time.Hour))
	writer, reader := e.issueToken(t, false), e.issueToken(t, true)
	body := groupBody(t, e)
	targets := body["documents"].([]map[string]any)
	e.server.config.GoDocumentWrites = true
	if r := e.request(t, "POST", groupPath, body, nil); r.Code != 404 {
		t.Fatalf("disabled: %d", r.Code)
	}
	e.server.config.DocumentRestore = true
	post := func(who, key string, body any) *httptest.ResponseRecorder {
		h := bearer(who)
		h["Idempotency-Key"] = key
		return e.request(t, "POST", groupPath, body, h)
	}
	const key = "restore-three-documents"
	check := func(who string, want int) {
		t.Helper()
		if r := post(who, key, body); r.Code != want {
			t.Fatalf("group restore %d want %d: %s", r.Code, want, r.Body)
		}
	}
	check(reader, 403)
	db.Exec(`INSERT INTO "Job" (id,type,"key","applicationId",input,status,"createdAt","updatedAt") VALUES
		('legacy-writing','write-email','email:app-sent','app-sent','{}','RUNNING',?,?)`, db.Now, db.Now)
	check(writer, 409)
	db.Exec(`DELETE FROM "Job" WHERE id='legacy-writing'`)
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"documents", "versionId"} {
		duplicate := strings.Replace(string(encoded), `"`+field+`":`, `"`+field+`":null,"`+field+`":`, 1)
		if r := post(writer, key, duplicate); r.Code != 400 {
			t.Fatalf("duplicate %s: %d", field, r.Code)
		}
	}
	h := bearer(writer)
	h["Idempotency-Key"] = key
	if r := e.request(t, "POST", strings.Replace(groupPath, "profile-1", "profile-2", 1), body, h); r.Code != 404 {
		t.Fatalf("wrong profile: %d", r.Code)
	}
	for _, field := range []struct {
		data map[string]any
		name string
	}{{body, "expectedApplicationRevision"}, {targets[2], "expectedDocumentRevision"}} {
		original := field.data[field.name]
		field.data[field.name] = db.Now.Add(-72 * time.Hour)
		check(writer, 409)
		field.data[field.name] = original
	}
	body["documents"] = []map[string]any{targets[0], targets[0]}
	check(writer, 400)
	body["documents"] = targets
	targets[2]["text"] = "injected"
	check(writer, 400)
	delete(targets[2], "text")
	targets[2]["expectedLatestVersionId"] = "ver-old"
	check(writer, 409)
	targets[2]["expectedLatestVersionId"] = "ver-email"
	targets[2]["versionId"] = "ver-other"
	check(writer, 404)
	targets[2]["versionId"] = "ver-email"
	db.Exec(`UPDATE "DocumentVersion" SET state=`+db.JSONPlaceholder()+` WHERE id='ver-email'`, `{"trimmed":[{"kind":"unit","index":0,"unit":{"id":"subject","label":"Subject","text":"Old","unknown":true}}]}`)
	check(writer, 409)
	db.Exec(`UPDATE "DocumentVersion" SET state=NULL WHERE id='ver-email'`)
	db.Exec(`UPDATE "DocumentVersion" SET state=`+db.JSONPlaceholder()+` WHERE id='ver-old'`, `{"copy":{"own":false,"profile":false}}`)
	check(writer, 409)
	db.Exec(`UPDATE "DocumentVersion" SET state=NULL WHERE id='ver-old'`)
	if !reflect.DeepEqual(groupBody(t, e), body) {
		t.Fatal("partially applied a rejected restore")
	}
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { <-start; responses <- post(writer, key, body) }()
	}
	close(start)
	replays := 0
	for range 2 {
		r := <-responses
		if r.Code != 200 {
			t.Fatalf("concurrent restore: %d %s", r.Code, r.Body)
		}
		if r.Header().Get("Idempotency-Replayed") == "true" {
			replays++
		}
	}
	fresh := groupBody(t, e)
	if replays != 1 || body["expectedApplicationRevision"] == fresh["expectedApplicationRevision"] {
		t.Fatal("receipt or first-send revision")
	}
	for _, tc := range []struct {
		kind     domain.DocumentKind
		versions int
		text     string
	}{
		{domain.DocumentKindResume, 4, "Old summary"}, {domain.DocumentKindCoverLetter, 1, ""}, {domain.DocumentKindEmail, 3, "Previous subject"},
	} {
		doc, err := db.Store.GetDocument(t.Context(), "app-sent", "profile-1", tc.kind)
		if err != nil || doc.VersionCount != tc.versions || tc.text != "" && (len(doc.Units) != 1 || doc.Units[0].Text != tc.text) {
			t.Fatalf("group readback %s: %+v %v", tc.kind, doc, err)
		}
	}
	if r := post(writer, "already-current-versions", fresh); r.Code != 409 {
		t.Fatalf("all unchanged: %d", r.Code)
	}
	targets[0]["versionId"] = "ver-new"
	check(writer, 409)
	targets[0]["versionId"] = "ver-old"
	check(e.issueToken(t, false), 409)
	db.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-sent'`)
	check(writer, 404)
	db.Exec(`UPDATE "Application" SET "awaitingReview"=false WHERE id='app-sent'`)
	db.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	check(writer, 403)
	db.Exec(`UPDATE "PersonalToken" SET "readOnly"=false,"expiresAt"=?`, db.Now.Add(-time.Hour).Format(time.RFC3339))
	check(writer, 401)
	db.Exec(`DELETE FROM "PersonalToken"`)
	check(writer, 401)
}
