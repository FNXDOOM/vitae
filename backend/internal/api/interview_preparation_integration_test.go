//go:build integration

package api

import (
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func enableInterviewPreparation(e *testAPI) {
	e.server.config.Activity, e.server.config.InterviewPrep, e.server.config.InterviewPreparation = true, true, true
	e.database.Store = e.database.Store.WithInterviewPreparation()
	e.server.store = e.database.Store
}

func TestStandaloneInterviewPreparation(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	const path = "/api/mobile/v1/applications/app-empty/interview-preparation?profileId=profile-1"
	writer, reader := bearer(e.issueWorkerToken(t)), bearer(e.issueToken(t, true))
	key := "interview-prepare-001"
	activity := func() domain.Activity {
		a, err := db.Store.Activity(t.Context(), "app-empty", "profile-1", db.Now, true, "")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	body := map[string]any{"expectedApplicationRevision": activity().Revision.Format(time.RFC3339Nano), "round": nil, "confirm": true}
	send := func(method string, h map[string]string, want int) documentAIStatus {
		t.Helper()
		if h != nil {
			h["Idempotency-Key"] = key
		}
		var data any
		if method == "POST" {
			data = body
		}
		r := e.request(t, method, path, data, h)
		if r.Code != want {
			t.Fatalf("%s got %d want %d %s", method, r.Code, want, r.Body)
		}
		if want < 300 {
			return decodeBody[documentAIStatus](t, r)
		}
		return documentAIStatus{}
	}
	send("POST", nil, 404)
	send("GET", nil, 404)
	// Enable the worker after checking default behavior.
	enableInterviewPreparation(e)
	calls := enableComposerFixture(t, e, true)
	send("POST", reader, 403)
	send("POST", writer, 409)
	db.Exec(`UPDATE "Application" SET status='INTERVIEW' WHERE id='app-empty'`)
	body["confirm"] = false
	send("POST", writer, 400)
	body["confirm"] = true
	body["text"] = "unexpected"
	send("POST", writer, 400)
	delete(body, "text")
	if calls.Load() != 0 {
		t.Fatal("premature dispatch")
	}
	run := func(n int32) {
		start := send("POST", writer, 202)
		send("GET", reader, 404)
		deadline := time.Now().Add(10 * time.Second)
		for {
			status := send("GET", writer, 200)
			if status.JobID != start.JobID || status.Status == "UNKNOWN" || status.Status == "FAILED" || time.Now().After(deadline) {
				t.Fatal(status)
			}
			if status.Status == "DONE" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if send("POST", writer, 200).JobID != start.JobID || calls.Load() != n {
			t.Fatal("duplicate provider call")
		}
	}
	run(1)
	a := activity()
	if len(a.Rounds) != 1 || len(a.Rounds[0].Prep) != 6 || a.Rounds[0].Prep[0].Text != "Review the job" || a.Rounds[0].Prep[0].Why != "From the posting" || a.Rounds[0].Prep[0].Done {
		t.Fatal("missing trimmed checklist")
	}
	key = "interview-prepare-002"
	body["expectedApplicationRevision"] = a.Revision.Format(time.RFC3339Nano)
	send("POST", writer, 409)
	body["round"] = map[string]string{"id": a.Rounds[0].ID, "revision": a.Rounds[0].Revision.Format(time.RFC3339Nano)}
	db.Exec(`INSERT INTO "Interview" (id,"applicationId",round,place,people,minutes,notes,"updatedAt") VALUES ('later','app-empty',2,'Office','Team',30,'PRIVATE-NOTES',?)`, db.Now)
	send("POST", writer, 409)
	body["round"] = map[string]string{"id": "later", "revision": db.Now.Format(time.RFC3339Nano)}
	run(2)
	a = activity()
	if len(a.Rounds) != 2 || len(a.Rounds[0].Prep) != 6 || a.Rounds[0].Text != "PRIVATE-NOTES" || a.Rounds[0].ID != "later" || len(a.Rounds[1].Prep) != 6 {
		t.Fatal("changed unrelated round")
	}
	e.server.config.IndependentDocumentAI = false
	e.server.config.DocumentAIStatus = true
	send("POST", writer, 404)
	send("GET", writer, 200)
}
