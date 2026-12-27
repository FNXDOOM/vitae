//go:build integration

package api

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestDocumentChangeMixedJourney(t *testing.T) {
	db := storetest.New(t)
	h := newRegenerationMixedHarness(t, db, startRegenerationMixedProcess(t, db.DatabaseURL()))
	t.Cleanup(func() {
		if err := h.close(); err != nil {
			t.Error(h.process.sanitized(err.Error()))
		}
	})
	t.Setenv("DOSSIER_GO_DOCUMENT_WRITES", "true")
	h.enable()
	verifyDocumentChanges(t, h, h.public)
}

// Exercise an actual cutover and rollback with lost responses in both
// directions. Both servers must recognize the other writer's receipts.
func TestDocumentChangeHandoff(t *testing.T) {
	t.Run("bridge edit and standalone restore", func(t *testing.T) { documentHandoff(t, true) })
	t.Run("standalone edit and bridge restore", func(t *testing.T) { documentHandoff(t, false) })
}

func documentHandoff(t *testing.T, bridgeEdit bool) {
	t.Helper()
	db := storetest.New(t)
	h := newRegenerationMixedHarness(t, db, startRegenerationMixedProcess(t, db.DatabaseURL()))
	t.Cleanup(func() {
		if err := h.close(); err != nil {
			t.Error(h.process.sanitized(err.Error()))
		}
	})
	t.Setenv("DOSSIER_GO_DOCUMENT_WRITES", "true")
	h.enable()
	cfg := h.server.config
	cfg.Standalone, cfg.NextInternalURL, cfg.GoRegenerationEnabled = true, "", false
	server, err := New(db.Store, h.authenticator, cfg, h.server.logger)
	if err != nil {
		t.Fatal(err)
	}
	direct := httptest.NewTLSServer(server)
	defer direct.Close()
	edits, restores := 0, 0
	verifyDocumentChanges(t, h, func(method, target string, body any, key string) regenerationMixedResponse {
		if _, ok := body.(map[string]any); ok {
			switch key {
			case "mixed-document-edit":
				edits++
				if (edits == 1) == bridgeEdit {
					return h.public(method, target, body, key)
				}
			case "mixed-document-restore":
				restores++
				if (restores == 2) == bridgeEdit {
					return h.public(method, target, body, key)
				}
			}
		}
		response, err := regenerationMixedDo(direct.Client(), direct.URL, method, target, body, h.publicHeaders(key))
		if err != nil {
			h.fail("standalone HTTPS", err)
		}
		return response
	})
	h.check(edits == 4 && restores == 2, "missing handoff requests")
}

func verifyDocumentChanges(t *testing.T, h *regenerationMixedHarness, public func(string, string, any, string) regenerationMixedResponse) {
	t.Helper()
	session := public("GET", "/api/mobile/v1/session", nil, "")
	var device sessionResponse
	h.check(session.status == 200 && json.Unmarshal(session.body, &device) == nil && device.Capabilities["documents.change"], "missing write capability")
	before := h.mustDocument()
	app, err := h.database.Store.GetApplication(t.Context(), h.ready.ApplicationID, h.ready.ProfileID)
	if err != nil {
		t.Fatal(err)
	}
	unit, found := regenerationMixedUnit(before.Units, h.ready.UnitID)
	h.check(found, "missing summary")
	text := "Edited 東京 <&> \u2028 \\u2029"
	edit := documentChangeRequest{
		ProfileID: h.ready.ProfileID, ApplicationID: app.ID, Kind: before.Kind, DocumentID: before.ID,
		ExpectedApplicationRevision: app.UpdatedAt, ExpectedDocumentRevision: before.UpdatedAt,
		IdempotencyKey: "mixed-document-edit",
		Change:         documentChange{Operation: "edit", UnitID: unit.ID, Expected: &unit.Text, Text: &text},
	}
	target := strings.Replace(h.documentTarget(), "?", "/changes?", 1)
	for _, invalid := range []string{
		`{}`,
		`{"tokenId":"client-supplied"}`,
		`{"change":{"operation":"restore","versionId":"v1","text":"unexpected"}}`,
	} {
		h.check(public("POST", target, invalid, edit.IdempotencyKey).status == 400, "accepted an invalid change")
	}
	post := func(request documentChangeRequest) regenerationMixedResponse {
		body := map[string]any{
			"documentId": request.DocumentID, "expectedApplicationRevision": request.ExpectedApplicationRevision,
			"expectedDocumentRevision": request.ExpectedDocumentRevision, "expectedLatestVersionId": request.ExpectedLatestVersionID,
			"change": request.Change,
		}
		return public("POST", target, body, request.IdempotencyKey)
	}
	send := func(request documentChangeRequest, replay bool) {
		t.Helper()
		response := post(request)
		var ack map[string]bool
		h.check(response.status == 200 && json.Unmarshal(response.body, &ack) == nil && len(ack) == 1 && ack["applied"] &&
			(response.header.Get("Idempotency-Replayed") == "true") == replay, "unexpected document acknowledgement: %d", response.status)
	}
	send(edit, false)
	send(edit, true)
	other := edit
	other.Change.Text = &unit.Text
	h.check(post(other).status == 409, "accepted a different edit under a used key")
	changed := h.mustDocument()
	history := h.mustVersions()
	saved, found := regenerationMixedUnit(changed.Units, unit.ID)
	h.check(found && saved.Text == text && len(history) == 2, "unexpected edit or history")
	stale := edit
	stale.IdempotencyKey = "mixed-document-stale"
	h.check(post(stale).status == 409, "expected stale revision conflict")
	restore := edit
	restore.ExpectedDocumentRevision = changed.UpdatedAt
	restore.ExpectedLatestVersionID = &history[0].ID
	restore.IdempotencyKey = "mixed-document-restore"
	restore.Change = documentChange{Operation: "restore", VersionID: history[1].ID}
	send(restore, false)
	send(edit, true)
	send(restore, true)
	history = h.mustVersions()
	h.check(len(history) == 3 && history[0].Cause == domain.VersionCauseRestored &&
		reflect.DeepEqual(before.Units, h.mustDocument().Units), "replay altered restored document")
}
