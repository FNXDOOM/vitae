//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
)

func TestStandaloneUnitGenerationSurvivesCancelledClient(t *testing.T) {
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	requestStarted := make(chan struct{}, 1)
	releaseProvider := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/version" {
			requestStarted <- struct{}{}
			_ = json.NewEncoder(w).Encode(map[string]string{"other": "unsupported"})
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		select {
		case <-releaseProvider:
		case <-t.Context().Done():
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"text":"Completed independently"}`}, "finish_reason": "stop"}}})
	}))
	defer provider.Close()
	for key, value := range map[string]string{"provider": "LOCAL", "baseUrl": provider.URL, "model": "qwen-fixture", "strict": "true"} {
		e.database.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES (?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value, e.database.Now)
	}
	factory, err := ai.NewUnitFactory(e.database.Store, testSecret, "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	factory.Getenv = func(name string) string { return "" }
	if _, err := factory.Ready(t.Context()); err != nil {
		t.Fatal(err)
	}
	worker, err := jobs.NewUnitWorker(e.database.Store, factory.Generate, 1, 2*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := worker.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	e.server.config.GoRegenerationEnabled = true
	e.server.config.DocumentRegeneration = true
	if err := WithUnitWorker(t.Context(), worker)(e.server); err != nil {
		t.Fatal(err)
	}
	token := e.issueWorkerToken(t)
	if r := e.request(t, "GET", "/api/mobile/v1/session", nil, bearer(token)); r.Code != 200 || !decodeBody[sessionResponse](t, r).Capabilities["documents.regenerateUnit"] {
		t.Fatal("independent unit capability was not enabled after provider readiness")
	}
	document, err := e.database.Store.GetDocument(t.Context(), "app-sent", "profile-1", "RESUME")
	if err != nil {
		t.Fatal(err)
	}
	transport := httptest.NewTLSServer(e.server)
	defer transport.Close()
	body, _ := json.Marshal(startRegenerationRequest{UnitID: "summary", ExpectedDocumentRevision: document.UpdatedAt.UTC().Format(time.RFC3339Nano)})
	ctx, cancel := context.WithCancel(context.Background())
	endpoint := transport.URL + "/api/mobile/v1/applications/app-sent/documents/RESUME/regenerations?profileId=profile-1"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Idempotency-Key", "cancelled-client-scenario")
	request.Header.Set("Content-Type", "application/json")
	response, err := transport.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var started regenerationProjection
	if response.StatusCode != 202 || json.Unmarshal(payload, &started) != nil {
		t.Fatalf("start = %d %s", response.StatusCode, payload)
	}
	select {
	case <-requestStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("provider was not discovered")
	}
	cancel()
	var phase string
	if err := e.database.DB.QueryRow(testSQLParam(`SELECT phase FROM "MobileRegenerationAttempt" WHERE "jobId"=?`), started.JobID).Scan(&phase); err != nil {
		t.Fatal(err)
	}
	if phase != "PROVIDER_STARTED" {
		t.Fatalf("provider discovery was not reserved first: %s", phase)
	}
	close(releaseProvider)
	var status string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if err := e.database.DB.QueryRow(testSQLParam(`SELECT status FROM "Job" WHERE id=?`), started.JobID).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "DONE" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status != "DONE" {
		t.Fatalf("cancelled request left job %s", status)
	}
	document, err = e.database.Store.GetDocument(t.Context(), "app-sent", "profile-1", "RESUME")
	if err != nil {
		t.Fatal(err)
	}
	if document.Units[0].Text != "Completed independently" {
		t.Fatalf("document text = %+v", document.Units[0])
	}
	replay := e.request(t, "POST", "/api/mobile/v1/applications/app-sent/documents/RESUME/regenerations?profileId=profile-1", string(body), map[string]string{"Authorization": "Bearer " + token, "Idempotency-Key": "cancelled-client-scenario"})
	if replay.Code != 200 || replay.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("replay = %d, %s", replay.Code, replay.Header())
	}
	var versionCount int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "DocumentVersion" WHERE "documentId"='doc-resume' AND cause='REGENERATED'`).Scan(&versionCount); err != nil {
		t.Fatal(err)
	}
	if versionCount != 1 {
		t.Fatalf("duplicate request wrote %d versions", versionCount)
	}
	other := e.issueToken(t, false)
	otherPath := "/api/mobile/v1/applications/app-sent/documents/RESUME/regenerations/" + started.JobID + "?profileId=profile-1&unitId=summary"
	if other := e.request(t, "GET", otherPath, nil, bearer(other)); other.Code != 404 {
		t.Fatalf("another token read this job: %d", other.Code)
	}
	if replay.Body.Len() == 0 || bytes.Contains(replay.Body.Bytes(), []byte("Current summary")) || bytes.Contains(replay.Body.Bytes(), []byte("Completed independently")) {
		t.Fatal("job status exposed document text")
	}
	e.server.config.GoDocumentWrites = true
	_, _, undo := resumeState(t, e)
	undo["change"] = map[string]string{"operation": "undoRewrite", "jobId": started.JobID, "unitId": "summary"}
	if r := postResume(t, e, token, "undo-disabled-standalone", undo); r.Code != 404 {
		t.Fatalf("disabled undo = %d", r.Code)
	}
	e.server.config.UndoRewrite = true
	checkRewriteUndo(t, e, token, other, started.JobID)
}

func checkRewriteUndo(t *testing.T, e *testAPI, token, other, job string) {
	t.Helper()
	reader := e.issueToken(t, true)
	for _, identity := range []domain.Identity{{Web: true}, {ReadOnly: true}} {
		if e.server.capabilities(identity)["documents.undoRewrite"] {
			t.Fatal("undo exposed to ineligible session")
		}
	}
	const path = "/api/mobile/v1/applications/app-sent/documents/RESUME?profileId=profile-1"
	check := func(who, query, want string) {
		t.Helper()
		r := e.request(t, "GET", path+query, nil, bearer(who))
		var d struct {
			Undo map[string]string `json:"undoRewrites"`
		}
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &d) != nil || d.Undo["summary"] != want ||
			(want != "" && (r.Header().Get("ETag") != "" || bytes.Contains(r.Body.Bytes(), []byte(`"previous"`)))) ||
			(want == "" && bytes.Contains(r.Body.Bytes(), []byte(job))) {
			t.Fatalf("unexpected undo projection: %d %v", r.Code, d.Undo)
		}
	}
	check(token, "", "")
	check(reader, "&undo=true", "")
	check(other, "&undo=true", "")
	check(token, "&undo=true", job)
	original, _, body := resumeState(t, e)
	change := map[string]string{"operation": "undoRewrite", "unitId": "summary", "jobId": job}
	body["change"] = change
	const key = "undo-rewrite-standalone"
	post := func(who string, b map[string]any, want int) {
		t.Helper()
		if r := postResume(t, e, who, key, b); r.Code != want {
			t.Fatalf("undo got %d, want %d: %s", r.Code, want, r.Body)
		}
	}
	post(reader, body, 403)
	post(other, body, 409)
	change["text"] = "invented"
	post(token, body, 400)
	delete(change, "text")
	change["unitId"] = "experience:1"
	post(token, body, 409)
	change["unitId"] = "summary"
	e.database.Exec(`UPDATE "MobileRegenerationAttempt" SET phase='QUARANTINED' WHERE "jobId"=?`, job)
	check(token, "&undo=true", "")
	post(token, body, 409)
	e.database.Exec(`UPDATE "MobileRegenerationAttempt" SET phase='SUCCEEDED' WHERE "jobId"=?`, job)
	var receipt, result string
	if err := e.database.DB.QueryRow(testSQLParam(`SELECT m.operation,j.result FROM "MobileRequest" m JOIN "Job" j ON j.id=m."resourceId" WHERE j.id=?`), job).Scan(&receipt, &result); err != nil {
		t.Fatal(err)
	}
	e.database.Exec(`UPDATE "MobileRequest" SET operation='regenerate-unit:wrong' WHERE "resourceId"=?`, job)
	check(token, "&undo=true", "")
	post(token, body, 409)
	e.database.Exec(`UPDATE "MobileRequest" SET operation=? WHERE "resourceId"=?`, receipt, job)
	var corrupted map[string]any
	if err := json.Unmarshal([]byte(result), &corrupted); err != nil {
		t.Fatal(err)
	}
	corrupted["previous"].(map[string]any)["text"] = "Unrelated content"
	raw, err := json.Marshal(corrupted)
	if err != nil {
		t.Fatal(err)
	}
	e.database.Exec(`UPDATE "Job" SET result=? WHERE id=?`, string(raw), job)
	check(token, "&undo=true", "")
	post(token, body, 409)
	e.database.Exec(`UPDATE "Job" SET result=? WHERE id=?`, result, job)
	_, _, edit := resumeState(t, e)
	edit["change"] = map[string]string{"operation": "edit", "unitId": "experience:1", "expected": "Led Go projects", "text": "Keep this later edit"}
	if r := postResume(t, e, other, "edit-after-regeneration", edit); r.Code != 200 {
		t.Fatal("unrelated edit", r.Code)
	}
	post(token, body, 409)
	check(token, "&undo=true", job)
	_, history, fresh := resumeState(t, e)
	fresh["change"] = change
	// A tie with the entry just before the rewrite makes the order
	// ambiguous, even when the most recent edit has a unique timestamp.
	e.database.Exec(`INSERT INTO "DocumentVersion" (id,"documentId",units,cause,detail,"createdAt")
		SELECT '000-tie',"documentId",units,'BY_HAND','Ambiguous',"createdAt" FROM "DocumentVersion" WHERE id=?`, history[1].ID)
	check(token, "&undo=true", "")
	post(token, fresh, 409)
	e.database.Exec(`DELETE FROM "DocumentVersion" WHERE id='000-tie'`)
	post(token, fresh, 200)
	if r := postResume(t, e, token, key, fresh); r.Code != 200 || r.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal("lost undo acknowledgment", r.Code)
	}
	check(token, "&undo=true", "")
	d, versions, again := resumeState(t, e)
	if len(versions) != len(history)+1 || versions[0].Cause != domain.VersionCauseUndone || d.Units[0].Text != "Current summary" ||
		!reflect.DeepEqual(d.Units[0].Unverified, &[]string{"Check"}) || !reflect.DeepEqual(d.Units[0].Serves, original.Units[0].Serves) ||
		d.Units[1].Text != "Keep this later edit" || !reflect.DeepEqual(d.Trimmed, original.Trimmed) {
		t.Fatal("undo damaged unrelated data or history", d, versions)
	}
	again["change"] = change
	if r := postResume(t, e, token, "undo-rewrite-again", again); r.Code != 409 {
		t.Fatal("repeat undo", r.Code)
	}
	again["change"] = map[string]string{"operation": "restore", "versionId": history[0].ID}
	if r := postResume(t, e, token, "restore-rewritten-version", again); r.Code != 200 {
		t.Fatal("restore after undo", r.Code, r.Body)
	}
	check(token, "&undo=true", "")
}

func testSQLParam(query string) string {
	if os.Getenv("DOSSIER_TEST_POSTGRES_URL") != "" {
		return strings.Replace(query, "?", "$1", 1)
	}
	return query
}
