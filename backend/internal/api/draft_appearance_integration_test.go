//go:build integration

package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestStandaloneDraftAppearance(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	const path = "/api/mobile/v1/applications/app-other/draft-appearance?profileId=profile-2"
	for _, method := range []string{"GET", "POST"} {
		if r := e.request(t, method, path, nil, nil); r.Code != 404 {
			t.Fatalf("disabled %s: %d", method, r.Code)
		}
	}
	e.server.config.DraftAppearance = true
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	writer["Idempotency-Key"] = "draft-appearance-first"
	for _, kind := range []string{"RESUME", "COVER_LETTER", "EMAIL"} {
		db.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES (?,'app-other',?,'[{"id":"summary","label":"Summary","text":"Private draft"}]',?)`, "doc-"+kind, kind, decisionStamp)
	}
	read := func() map[string]any {
		t.Helper()
		r := e.request(t, "GET", path, nil, reader)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Private draft") {
			t.Fatalf("style projection: %d %s", r.Code, r.Body)
		}
		return decodeBody[map[string]any](t, r)
	}
	post := func(body any, want int, replay bool) {
		t.Helper()
		r := e.request(t, "POST", path, body, writer)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("appearance %v: %d %s", body, r.Code, r.Body)
		}
	}
	start := read()
	if start["photo"] != "DEFAULT" || start["layout"] != "DEFAULT" || start["themeId"] != "" || start["mixed"] != false {
		t.Fatal(start)
	}
	if e.request(t, "GET", strings.Replace(path, "profile-2", "profile-1", 1), nil, reader).Code != 404 {
		t.Fatal("other profile")
	}
	change := map[string]any{"revision": start["revision"], "photo": "HIDE", "layout": "SINGLE", "themeId": "classic"}
	if e.request(t, "POST", path, change, reader).Code != 403 {
		t.Fatal("read-only edit")
	}
	for _, invalid := range []string{`"themeId":null`, `"themeId":"classic","theme\u0049d":"editorial"`, `"photo":"yes"`, `"layout":false`, `"extra":true`} {
		post(`{"revision":"`+start["revision"].(string)+`",`+invalid+`}`, 400, false)
	}
	post(map[string]any{"revision": start["revision"], "themeId": "missing"}, 409, false)
	db.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash") VALUES (?,'private')`, "application:"+auth.HashToken("app-other"))
	post(change, 409, false)
	db.Exec(`DELETE FROM "GmailReplyDelivery" WHERE "bodyHash"='private'`)
	db.Exec(`INSERT INTO "MobileRegenerationAttempt" ("jobId","applicationId",kind,"unitId","attemptRevision",phase,"providerStarted","providerStartedAt","createdAt")
		VALUES ('rewrite','app-other','RESUME','summary',1,'QUARANTINED',true,?,?)`, decisionStamp, decisionStamp)
	post(change, 409, false)
	db.Exec(`UPDATE "MobileRegenerationAttempt" SET phase='SUCCEEDED' WHERE "jobId"='rewrite'`)
	db.SeedJob(storetest.JobFixture{ID: "legacy-batch", ApplicationID: "app-other", Key: "batch", Type: "write-documents", Input: `{}`})
	post(change, 409, false)
	db.Exec(`UPDATE "Job" SET status='DONE' WHERE id='legacy-batch'`)
	post(change, 204, false)
	post(change, 204, true)
	after := read()
	if after["revision"] == start["revision"] || after["themeId"] != "classic" || after["photo"] != "HIDE" || after["layout"] != "SINGLE" {
		t.Fatal(after)
	}
	post(map[string]any{"revision": start["revision"], "photo": "SHOW"}, 409, false)
	writer["Idempotency-Key"] = "draft-appearance-other"
	post(change, 409, false)
	for _, kind := range []domain.DocumentKind{domain.DocumentKindResume, domain.DocumentKindCoverLetter} {
		view, err := db.Store.GetDocumentRenderContext(t.Context(), "app-other", "profile-2", kind, db.Now)
		if err != nil || view.Layout.Theme.ID != "classic" || len(view.Units) != 1 || view.Units[0].Text != "Private draft" {
			t.Fatalf("render %s: %v", kind, err)
		}
		if kind == domain.DocumentKindResume && (view.FollowThemeLayout == nil || *view.FollowThemeLayout || view.Photo != nil) {
			t.Fatal("resume options ignored")
		}
	}
	var count int
	if err := db.DB.QueryRow(`SELECT count(*) FROM "Document" WHERE kind='EMAIL' AND "themeId" IS NULL AND NOT EXISTS(SELECT 1 FROM "DocumentVersion")`).Scan(&count); err != nil || count != 1 {
		t.Fatal("email or history changed", err)
	}
	reset := map[string]any{"revision": after["revision"], "photo": "DEFAULT", "layout": "DEFAULT", "themeId": ""}
	db.Exec(`UPDATE "Document" SET "themeId"='editorial' WHERE id='doc-RESUME'`)
	post(reset, 409, false)
	mixed := read()
	if mixed["mixed"] != true {
		t.Fatal("different document themes were silently merged")
	}
	post(map[string]any{"revision": mixed["revision"], "photo": "SHOW"}, 204, false)
	writer["Idempotency-Key"] = "draft-appearance-reset"
	partial := read()
	if partial["mixed"] != true || partial["layout"] != "SINGLE" || partial["photo"] != "SHOW" {
		t.Fatal("partial write changed unrelated appearance")
	}
	reset["revision"] = partial["revision"]
	post(reset, 204, false)
	if state := read(); state["themeId"] != "" || state["mixed"] != false || state["photo"] != "DEFAULT" || state["layout"] != "DEFAULT" {
		t.Fatal(state)
	}
	db.Exec(`DELETE FROM "Document" WHERE id='doc-RESUME'`)
	letter := read()
	writer["Idempotency-Key"] = "letter-appearance-only"
	post(map[string]any{"revision": letter["revision"], "photo": "SHOW"}, 409, false)
	post(map[string]any{"revision": letter["revision"], "themeId": "classic"}, 204, false)
	for _, condition := range []string{`"archivedAt"=CURRENT_TIMESTAMP`, `"awaitingReview"=true`, `"sentAt"=CURRENT_TIMESTAMP`, `status='SENT'`} {
		db.Exec(`UPDATE "Application" SET "archivedAt"=NULL,"awaitingReview"=false,"sentAt"=NULL,status='DRAFT' WHERE id='app-other'`)
		db.Exec(`UPDATE "Application" SET ` + condition + ` WHERE id='app-other'`)
		if e.request(t, "GET", path, nil, reader).Code != 404 {
			t.Fatal("visible", condition)
		}
		post(reset, 404, false)
	}
}

func TestStandaloneDraftAppearancePreservesSentCopy(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.DraftAppearance = true
	e.database.SeedDocuments()
	headers := bearer(e.issueToken(t, false))
	headers["Idempotency-Key"] = "unsent-original-style"
	const url = "/api/mobile/v1/applications/app-other/draft-appearance?profileId=profile-2"
	before := decodeBody[domain.DraftAppearance](t, e.request(t, "GET", url, nil, headers))
	app, err := e.database.Store.GetApplication(t.Context(), "app-other", "profile-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.database.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID: app.ID, ProfileID: "profile-2", To: domain.StatusSent, ExpectedUpdatedAt: app.UpdatedAt, Now: e.database.Now,
	}); err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		var raw string
		if err := e.database.DB.QueryRow(`SELECT frozen FROM "Application" WHERE id='app-other'`).Scan(&raw); err != nil || !strings.Contains(raw, `"themes"`) {
			t.Fatal("missing sent snapshot", err)
		}
		return raw
	}
	sent := snapshot()
	e.database.Exec(`UPDATE "Application" SET status='DRAFT',"sentAt"=NULL WHERE id='app-other'`)
	if r := e.request(t, "GET", url, nil, headers); r.Code != 409 {
		t.Fatalf("sent copy read: %d", r.Code)
	}
	if r := e.request(t, "POST", url, map[string]string{"revision": before.Revision, "themeId": "classic"}, headers); r.Code != 409 || snapshot() != sent {
		t.Fatal("sent snapshot not preserved", r.Code)
	}
}

func TestStandaloneDraftAppearanceConcurrent(t *testing.T) {
	checkDraftRevisionConcurrency(t, "draft-appearance", "layout", "THEME", "SINGLE")
}

func TestStandaloneDraftSectionsConcurrent(t *testing.T) {
	checkDraftRevisionConcurrency(t, "draft-sections", "action", "ADDRESS", "LABEL")
}

func TestDraftLayoutWriterFence(t *testing.T) {
	e := standaloneAPI(t)
	if strings.HasPrefix(e.database.DatabaseURL(), "file:") {
		t.Skip("PostgreSQL concurrent table writers")
	}
	e.server.config.DraftAppearance, e.server.config.DraftSections = true, true
	e.database.SeedDocuments()
	writer := bearer(e.issueToken(t, false))
	for _, route := range []string{"draft-appearance", "draft-sections"} {
		url := "/api/mobile/v1/applications/app-other/" + route + "?profileId=profile-2"
		before := decodeBody[map[string]any](t, e.request(t, "GET", url, nil, writer))
		body := map[string]any{"revision": before["revision"]}
		if route == "draft-appearance" {
			body["layout"] = "THEME"
		} else {
			body["action"] = "ADDRESS"
		}
		writer["Idempotency-Key"] = "layout-fence-" + route
		for _, table := range []string{"Job", "MobileRegenerationAttempt", "GmailReplyDelivery"} {
			tx, err := e.database.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.ExecContext(t.Context(), `LOCK TABLE "`+table+`" IN ROW EXCLUSIVE MODE`); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
			reply := e.request(t, "POST", url, body, writer)
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			if reply.Code != 409 {
				t.Fatalf("%s accepted overlapping %s writer: %d", route, table, reply.Code)
			}
		}
		if reply := e.request(t, "POST", url, body, writer); reply.Code != 204 || reply.Header().Get("Idempotency-Replayed") != "" {
			t.Fatal("blocked edit consumed receipt", reply.Code)
		}
	}
}

func checkDraftRevisionConcurrency(t *testing.T, route, field, initial, next string) {
	t.Helper()
	e := standaloneAPI(t)
	e.server.config.DraftAppearance = route == "draft-appearance"
	e.server.config.DraftSections = route == "draft-sections"
	e.database.SeedDocuments()
	url := "/api/mobile/v1/applications/app-other/" + route + "?profileId=profile-2"
	first, second := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, false))
	first["Idempotency-Key"] = "shared-draft-style-key"
	second["Idempotency-Key"] = first["Idempotency-Key"]
	for _, same := range []bool{true, false} {
		before := decodeBody[map[string]any](t, e.request(t, "GET", url, nil, first))
		change := map[string]string{"revision": before["revision"].(string), field: initial}
		if !same {
			first["Idempotency-Key"] = "other-draft-style-key"
			second["Idempotency-Key"] = first["Idempotency-Key"]
			change[field] = next
		}
		start := make(chan struct{})
		results := make(chan *httptest.ResponseRecorder, 2)
		for i := range 2 {
			headers := first
			if i == 1 && !same {
				headers = second
			}
			go func() { <-start; results <- e.request(t, "POST", url, change, headers) }()
		}
		close(start)
		applied, replayed, conflicts := 0, 0, 0
		for range 2 {
			r := <-results
			switch {
			case r.Code == 409:
				conflicts++
			case r.Code == 204 && r.Header().Get("Idempotency-Replayed") == "true":
				replayed++
			case r.Code == 204:
				applied++
			default:
				t.Errorf("unexpected response %d %s", r.Code, r.Body)
			}
		}
		if applied != 1 || same && replayed != 1 || !same && conflicts != 1 {
			t.Fatalf("applied=%d replayed=%d conflicts=%d", applied, replayed, conflicts)
		}
	}
}
