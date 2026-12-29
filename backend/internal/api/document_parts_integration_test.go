//go:build integration

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestStandaloneDocumentParts(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	e.server.config.GoDocumentWrites = true
	db.Exec(`UPDATE "Document" SET units='[{"id":"project:a","label":"A","text":"One","unverified":["check"]},{"id":"skills","label":"Skills","text":"Go"},{"id":"project:b","label":"B","text":"Two"}]',trimmed='[{"kind":"bullets","unitId":"project:a","label":"A","lines":["One","More"]}]' WHERE id='doc-other'`)
	db.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES ('parts-letter','app-other','COVER_LETTER','[{"id":"greeting","label":"Greeting","text":"Hello"},{"id":"paragraph:a","label":"Opening","text":"Start"},{"id":"paragraph:b","label":"End","text":"Finish"},{"id":"signature","label":"Signature","text":"A"}]',?)`, decisionStamp)
	kind := domain.DocumentKindResume
	write, read := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	get := func() (domain.Application, domain.Document, map[string]any) {
		t.Helper()
		a, err := db.Store.GetApplication(t.Context(), "app-other", "profile-2")
		if err != nil {
			t.Fatal(err)
		}
		d, err := db.Store.GetDocument(t.Context(), a.ID, "profile-2", kind)
		if err != nil {
			t.Fatal(err)
		}
		v, err := db.Store.ListDocumentVersions(t.Context(), a.ID, "profile-2", kind)
		if err != nil {
			t.Fatal(err)
		}
		var head *string
		if len(v) > 0 {
			head = &v[0].ID
		}
		return a, d, map[string]any{"documentId": d.ID, "expectedApplicationRevision": a.UpdatedAt, "expectedDocumentRevision": d.UpdatedAt, "expectedLatestVersionId": head}
	}
	post := func(h map[string]string, body any, want int, replayed bool) {
		t.Helper()
		r := e.request(t, "POST", "/api/mobile/v1/applications/app-other/documents/"+string(kind)+"/changes?profileId=profile-2", body, h)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replayed {
			t.Fatalf("want %d replay %t: got %d %s", want, replayed, r.Code, r.Body)
		}
	}
	before, _, body := get()
	cut := map[string]any{"operation": "leaveOut", "unitId": "project:a"}
	body["change"] = cut
	write["Idempotency-Key"] = "draft-part-attempt"
	post(write, body, 404, false)
	e.server.config.DraftParts = true
	if !e.server.capabilities(domain.Identity{})["documents.parts"] || e.server.capabilities(domain.Identity{ReadOnly: true})["documents.parts"] {
		t.Fatal("incorrect capability visibility")
	}
	post(read, body, 403, false)
	db.SeedJob(storetest.JobFixture{ID: "parts-job", ApplicationID: "app-other", Key: "parts-job", Type: "write-documents", Input: `{}`})
	post(write, body, 409, false)
	db.Exec(`UPDATE "Job" SET status='DONE' WHERE id='parts-job'`)
	post(write, body, 200, false)
	post(write, body, 200, true)
	if _, err := db.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{ApplicationID: before.ID, ProfileID: "profile-2", ExpectedUpdatedAt: before.UpdatedAt, To: domain.StatusSent, Now: db.Now}); !errors.Is(err, store.ErrConflict) {
		t.Fatal("stale send", err)
	}
	cut["unitId"] = "skills"
	post(write, body, 409, false)
	write["Idempotency-Key"] = "draft-stale-attempt"
	post(write, body, 409, false)
	_, d, _ := get()
	if len(d.Units) != 2 || d.VersionCount != 3 || len(d.Trimmed) != 2 || d.Trimmed[1].Unit.Unverified == nil || d.Trimmed[1].ByHand == nil || *d.Trimmed[1].Index != 0 {
		t.Fatal(d)
	}
	serial := 0
	change := func(c map[string]any, want int) domain.Document {
		t.Helper()
		serial++
		a, old, b := get()
		b["change"] = c
		write["Idempotency-Key"] = fmt.Sprintf("draft-part-change-%d", serial)
		post(write, b, want, false)
		if want == 200 {
			post(write, b, 200, true)
		}
		next, doc, _ := get()
		if (want == 200) != next.UpdatedAt.After(a.UpdatedAt) || (want == 200) != doc.UpdatedAt.After(old.UpdatedAt) {
			t.Fatal("unexpected revision", c)
		}
		return doc
	}
	restore := func(index int, id string) map[string]any {
		return map[string]any{"operation": "putBack", "index": index, "unitId": id}
	}
	change(restore(0, "project:a"), 409)
	change(restore(1, "project:b"), 409)
	change(restore(-1, "project:a"), 400)
	change(restore(1, "project:a"), 200)
	d = change(restore(0, "project:a"), 200)
	if len(d.Units) != 3 || d.Units[0].Text != "One\nMore" || d.Units[0].Unverified == nil || d.Trimmed != nil {
		t.Fatal(d)
	}
	move := func(id, dir string) map[string]any {
		return map[string]any{"operation": "move", "unitId": id, "direction": dir}
	}
	change(move("project:a", "earlier"), 409)
	d = change(move("project:b", "earlier"), 200)
	if d.Units[0].ID != "project:b" || d.Units[1].ID != "project:a" || d.Units[2].ID != "skills" {
		t.Fatal(d)
	}
	db.Exec(`UPDATE "Document" SET trimmed='[{"kind":"unknown"}]' WHERE id='doc-other'`)
	change(cut, 409)
	db.Exec(`UPDATE "Document" SET trimmed=NULL WHERE id='doc-other'`)
	db.Exec(`UPDATE "Application" SET frozen='{"themes":{}}' WHERE id='app-other'`)
	change(cut, 409)
	db.Exec(`UPDATE "Application" SET frozen=NULL,"sentAt"=? WHERE id='app-other'`, decisionStamp)
	change(cut, 404)
	db.Exec(`UPDATE "Application" SET "sentAt"=NULL WHERE id='app-other'`)
	kind = domain.DocumentKindCoverLetter
	change(move("signature", "earlier"), 409)
	d = change(map[string]any{"operation": "leaveOut", "unitId": "paragraph:b"}, 200)
	if len(d.Trimmed) != 1 || *d.Trimmed[0].Index != 1 {
		t.Fatal(d)
	}
	change(map[string]any{"operation": "leaveOut", "unitId": "greeting"}, 200)
	change(restore(0, "paragraph:b"), 200)
	d = change(restore(0, "greeting"), 200)
	if d.Units[0].ID != "greeting" || d.Units[2].ID != "paragraph:b" || d.Units[3].ID != "signature" {
		t.Fatal(d)
	}
	d = change(map[string]any{"operation": "addParagraph", "unitId": "paragraph:a", "text": " New text "}, 200)
	if len(d.Units) != 5 || d.Units[2].Text != "New text" || d.Units[4].ID != "signature" {
		t.Fatal(d)
	}
	d = change(move(d.Units[2].ID, "later"), 200)
	if d.Units[3].Text != "New text" || d.Units[4].ID != "signature" {
		t.Fatal(d)
	}
	// A regular text edit or version rollback can also invalidate a send.
	kind = domain.DocumentKindResume
	_, _, current := get()
	head := current["expectedLatestVersionId"].(*string)
	change(map[string]any{"operation": "edit", "unitId": "skills", "text": "Updated skills", "expected": "Go"}, 200)
	d = change(map[string]any{"operation": "restore", "versionId": *head}, 200)
	if d.Units[2].Text != "Go" {
		t.Fatal("restore after arranging", d)
	}
	kind = domain.DocumentKindCoverLetter
	const path = "/api/mobile/v1/applications/app-other/documents/COVER_LETTER?profileId=profile-2"
	for _, r := range []string{e.request(t, "GET", path, nil, write).Body.String(), e.request(t, "GET", path+"&parts=true", nil, read).Body.String()} {
		var fields map[string]any
		if json.Unmarshal([]byte(r), &fields) != nil || fields["parts"] != nil {
			t.Fatal("frame exposed outside the editor")
		}
	}
	var visible struct {
		Parts struct {
			Defaults []domain.DocumentUnit `json:"defaults"`
		} `json:"parts"`
	}
	r := e.request(t, "GET", path+"&parts=true", nil, write)
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &visible) != nil || len(visible.Parts.Defaults) != 4 {
		t.Fatalf("expected sender, date, recipient and sign-off defaults, got %d: %s", r.Code, r.Body)
	}
	recipient := visible.Parts.Defaults[2]
	if recipient.ID != "recipient" || recipient.Text == "" {
		t.Fatal(recipient)
	}
	omit := map[string]any{"operation": "leaveOut", "unitId": "recipient", "expected": recipient.Text}
	db.Exec(`UPDATE "Application" SET company='New company' WHERE id='app-other'`)
	change(omit, 409)
	db.Exec(`UPDATE "Application" SET company='Other Co' WHERE id='app-other'`)
	d = change(omit, 200)
	if len(d.Trimmed) != 1 || d.Trimmed[0].Unit.Text != recipient.Text {
		t.Fatal("missing displayed text", d)
	}
	change(omit, 409)
	d = change(restore(0, "recipient"), 200)
	if d.Units[0].ID != "recipient" || d.Units[0].Text != recipient.Text {
		t.Fatal("frame order or text changed", d)
	}
	db.Exec(`UPDATE "Document" SET units='[]' WHERE id='parts-letter'`)
	d = change(map[string]any{"operation": "addParagraph", "unitId": "greeting", "text": "First"}, 200)
	if len(d.Units) != 1 || d.Units[0].Text != "First" {
		t.Fatal("empty letter", d)
	}
	d = change(map[string]any{"operation": "leaveOut", "unitId": d.Units[0].ID}, 200)
	if d.Units == nil || len(d.Units) != 0 {
		t.Fatal("empty letter became unreadable", d)
	}
	change(restore(0, d.Trimmed[0].Unit.ID), 200)
	kind = domain.DocumentKindResume
	change(map[string]any{"operation": "addParagraph", "unitId": "greeting", "text": "First"}, 400)
	change(map[string]any{"operation": "leaveOut", "unitId": "skills", "extra": true}, 400)
	change(map[string]any{"operation": "putBack", "unitId": "skills", "index": nil}, 400)
	change(move("project:a", "first"), 400)
	_, _, invalid := get()
	invalid["change"] = json.RawMessage(`{"operation":"leaveOut","unitId":"skills","unit\u0049d":"project:a"}`)
	post(write, invalid, 400, false)
	db.Exec(`UPDATE "Document" SET trimmed='[{"kind":"unit","index":0,"unit":{"id":"a","label":"A","text":"A","serves":[{"line":"A","requirements":[],"unknown":true}]}}]' WHERE id='doc-other'`)
	change(cut, 409)
	db.Exec(`UPDATE "Document" SET trimmed=NULL,units='[{"id":"skills","label":"Skills","text":"Go","unknown":true}]' WHERE id='doc-other'`)
	change(cut, 409)
}

func TestStandaloneDocumentPartsGroups(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	seedCustomSections(t, e)
	e.server.config.GoDocumentWrites, e.server.config.DraftParts = true, true
	token := e.issueToken(t, false)
	db.Exec(`UPDATE "Application" SET status='DRAFT',"sentAt"=NULL WHERE id='app-sent'`)
	db.Exec(`INSERT INTO "Experience" (id,"profileId",role,sort,volunteering,"updatedAt") VALUES ('vol','profile-1','Volunteer',7,true,?)`, db.Now)
	db.Exec(`INSERT INTO "CustomItem" (id,"sectionId",title,sort,"createdAt","updatedAt") VALUES ('second','custom-section-original','Second',1,?,?)`, db.Now, db.Now)
	db.Exec(`UPDATE "Document" SET trimmed=NULL,units='[
		{"id":"experience:a","label":"A","text":"One"},
		{"id":"experience:vol","label":"Vol","text":"Volunteer"},
		{"id":"experience:b","label":"B","text":"Two"},
		{"id":"custom-entry:custom-item-original","label":"Award","text":"Award"},
		{"id":"experience:c","label":"C","text":"Three"},
		{"id":"custom-entry:custom-item-foreign","label":"Other","text":"Other"},
		{"id":"custom-entry:second","label":"Second","text":"Second"}
	]' WHERE id='doc-resume'`)
	_, editor, err := db.Store.GetEditorDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume, store.EditorOptions{Parts: true}, db.Now)
	parts := editor.Parts
	if err != nil || parts == nil || len(parts.Moves) != 5 || len(parts.Moves["experience:vol"]) != 0 || len(parts.Moves["custom-entry:custom-item-foreign"]) != 0 || !slices.Equal(parts.Moves["experience:b"], []string{"earlier", "later"}) {
		t.Fatal("incorrect editor moves", parts, err)
	}
	_, _, body := resumeState(t, e)
	for _, id := range []string{"experience:vol", "custom-entry:custom-item-foreign"} {
		body["change"] = map[string]string{"operation": "move", "unitId": id, "direction": "earlier"}
		if r := postResume(t, e, token, "blocked-group-move", body); r.Code != 409 {
			t.Fatal("unrelated move", r.Code)
		}
	}
	body["change"] = map[string]string{"operation": "move", "unitId": "experience:a", "direction": "later"}
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { <-start; results <- postResume(t, e, token, "shared-draft-move-key", body) }()
	}
	close(start)
	a, b := <-results, <-results
	if a.Code != 200 || b.Code != 200 || a.Header().Get("Idempotency-Replayed") == b.Header().Get("Idempotency-Replayed") {
		t.Fatal("expected one move and one replay", a.Code, b.Code)
	}
	d, _, next := resumeState(t, e)
	if d.Units[0].ID != "experience:vol" || d.Units[1].ID != "experience:b" || d.Units[2].Label != "Award" || d.Units[3].ID != "experience:a" || d.Units[4].ID != "experience:c" {
		t.Fatal("interleaved roles", d)
	}
	next["change"] = map[string]string{"operation": "move", "unitId": "custom-entry:second", "direction": "earlier"}
	if r := postResume(t, e, token, "custom-item-move", next); r.Code != 200 {
		t.Fatal("custom move", r.Code, r.Body)
	}
	d, _, _ = resumeState(t, e)
	if d.Units[2].Label != "Second" || d.Units[3].Label != "Award" {
		t.Fatal("custom move order", d)
	}
}
