//go:build integration

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"reflect"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const (
	regenerationMixedKeyFirst      = "mixed-journey-key-0001"
	regenerationMixedKeyCompatible = "mixed-journey-key-0002"
	regenerationMixedKeyFailure    = "mixed-journey-key-0003"
	regenerationMixedKeyQuarantine = "mixed-journey-key-0004"
)

func regenerationMixedUnit(units []domain.DocumentUnit, id string) (domain.DocumentUnit, bool) {
	for _, unit := range units {
		if unit.ID == id {
			return unit, true
		}
	}
	return domain.DocumentUnit{}, false
}

func regenerationMixedWithRewrite(units []domain.DocumentUnit, unitID, text string) []domain.DocumentUnit {
	result := append([]domain.DocumentUnit(nil), units...)
	for index := range result {
		if result[index].ID == unitID {
			result[index].Text = text
		}
	}
	return result
}

func regenerationMixedCheckNewProjection(h *regenerationMixedHarness, projection regenerationProjection) {
	h.t.Helper()
	h.check((projection.Status == "QUEUED" || projection.Status == "RUNNING") && projection.Error == nil, "new job projection status = %s, want QUEUED or RUNNING with null error", projection.Status)
	// Claim and step are separate real writes. RUNNING with a null step is a
	// legitimate fast-schedule observation; QUEUED cannot have started a step.
	if projection.Status == "QUEUED" {
		h.check(projection.Step == nil, "QUEUED new job unexpectedly had a step")
	}
	if projection.Step != nil {
		h.check(*projection.Step == "Rewriting", "new job had an unexpected execution step")
	}
	if h.postgres {
		h.check(projection.Status == "QUEUED" && projection.Step == nil, "PostgreSQL new job did not retain the lock-observed QUEUED/null-step projection")
	}
}

// TestRegenerationMixedCrossLanguageJourney uses this exact real topology:
// public HTTP -> Go listener/Server/default internal client -> loopback HTTP ->
// actual Next route POST -> real Prisma command/runner/job/updateDocuments ->
// scoped projection -> public Go status/document/version HTTP reads. Only the
// Prisma module's real client instance and getAiProvider are substituted in the
// dedicated Node helper. storetest.New remains the sole application-schema
// migration owner; SQLite adds only the disposable, self-removing status-audit
// observation fixture, never a persistence substitute.
func TestRegenerationMixedCrossLanguageJourney(t *testing.T) {
	database := storetest.New(t)
	statusAudit := newRegenerationMixedStatusAudit(t, database)
	process := startRegenerationMixedProcess(t, database.DatabaseURL())
	h := newRegenerationMixedHarness(t, database, process)
	t.Cleanup(func() {
		if err := h.close(); err != nil {
			t.Errorf("mixed journey cleanup: %s", h.process.sanitized(err.Error()))
		}
	})
	requireHistory := func(jobID, stage string, expected [][2]string) {
		t.Helper()
		if h.postgres {
			return
		}
		if err := statusAudit.require(jobID, expected); err != nil {
			h.fail(stage, err)
		}
	}
	requireTotal := func(stage string, expected int) {
		t.Helper()
		if h.postgres {
			return
		}
		if err := statusAudit.requireTotal(expected); err != nil {
			h.fail(stage, err)
		}
	}

	initial := h.mustDocument()
	h.check(reflect.DeepEqual(initial.Units, h.ready.OriginalUnits), "seeded Document units differed from the ready fixture")
	h.check(initial.ID == h.ready.DocumentID && initial.VersionCount == 0, "seeded Document identity/version count was unexpected")
	originalRevision, err := domain.ParseDocumentRevision(h.ready.OriginalRevision)
	if err != nil {
		h.fail("parse ready revision", err)
	}
	h.check(originalRevision.Equal(initial.UpdatedAt), "ready revision did not match the actual Document row")
	originalSummary, found := regenerationMixedUnit(initial.Units, h.ready.UnitID)
	h.check(found, "seeded summary unit was absent")
	otherSummary, found := regenerationMixedUnit(initial.Units, h.ready.OtherUnitID)
	h.check(found, "seeded control unit was absent")

	h.verifyDefaultOff()
	h.enable()

	// PostgreSQL holds the configuration read to observe QUEUED directly. On
	// SQLite the real runner may win that race; the trigger history below proves
	// the insert and claim instead of restricting the legitimate projection.
	firstResponse := h.start(regenerationMixedKeyFirst, h.ready.UnitID, h.ready.OriginalRevision, true)
	firstInitial := h.acceptStart(firstResponse, regenerationMixedKeyFirst, h.ready.UnitID, h.ready.OriginalRevision, http.StatusAccepted, false)
	firstID := firstInitial.JobID
	firstLocation := regenerationMixedLocation(h.ready, firstID)
	regenerationMixedCheckNewProjection(h, firstInitial)
	h.check(firstInitial.Outcome == nil && firstInitial.CurrentLatestVersion == nil, "new job exposed an outcome or version before execution")
	h.check(firstInitial.Retryable != nil && !*firstInitial.Retryable && firstInitial.OutcomeUnknown != nil && !*firstInitial.OutcomeUnknown, "new job safety flags were incorrect")
	h.check(regenerationMixedProjectionTime(firstInitial.DocumentRevision).Equal(initial.UpdatedAt), "initial documentRevision differed from the actual row")
	h.check(!regenerationMixedProjectionTime(firstInitial.JobRevision).IsZero(), "initial jobRevision was missing")

	created := h.mustJob(firstID)
	h.verifyJobInput(created, h.ready.OriginalRevision, originalSummary.Text)
	createdBindings := h.mustBindings(firstID)
	h.check(len(createdBindings) == 1, "new job had %d MobileRequest bindings, want 1", len(createdBindings))
	if len(createdBindings) == 1 {
		h.check(createdBindings[0].resourceID == firstID, "new MobileRequest binding pointed at another job")
		h.verifyBinding(createdBindings[0], regenerationMixedKeyFirst, h.ready.OriginalRevision)
	}

	running := h.waitProvider(1, firstID)
	h.check(h.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId" = ?
		AND "attemptRevision" = 1 AND "providerStarted" = TRUE AND "providerStartedAt" IS NOT NULL
		AND "phase" = 'PROVIDER_STARTED' AND "supersededAt" IS NULL`, firstID) == 1, "missing committed first provider marker")
	h.check(running.startedAt != nil && !running.startedAt.Before(running.createdAt), "real claim did not follow Job creation")
	h.verifyJobInput(running, h.ready.OriginalRevision, originalSummary.Text)
	firstGatedPublic := h.acceptStatus(h.public(http.MethodGet, firstLocation, nil, ""), firstID)
	h.check(firstGatedPublic.Status == "RUNNING" && firstGatedPublic.Step != nil && *firstGatedPublic.Step == "Rewriting" && firstGatedPublic.Outcome == nil && firstGatedPublic.Error == nil, "public scoped status did not expose the gated RUNNING/Rewriting state")
	firstRunningHistory := [][2]string{{"", "QUEUED"}, {"QUEUED", "RUNNING"}}
	requireHistory(firstID, "prove SQLite insert and claim before the first provider release", firstRunningHistory)
	requireTotal("unexpected SQLite audit rows after the first claim", 2)
	h.check(h.mustState().ProviderCalls == 1, "gated first job did not have exactly one provider call")

	// A different key with the identical still-current payload follows the
	// compatible active job, adds one durable binding, and does not enqueue.
	compatible := h.acceptStart(
		h.start(regenerationMixedKeyCompatible, h.ready.UnitID, h.ready.OriginalRevision, false),
		regenerationMixedKeyCompatible,
		h.ready.UnitID,
		h.ready.OriginalRevision,
		http.StatusOK,
		false,
	)
	h.check(compatible.JobID == firstID && compatible.Status == "RUNNING", "compatible active dedup did not return the same running job")
	h.check(len(h.mustJobs()) == 1, "compatible active dedup created another Job")
	compatibleBindings := h.mustBindings(firstID)
	h.check(len(compatibleBindings) == 2, "compatible active dedup did not add exactly one binding")
	bindingKeys := make(map[string]bool)
	for _, binding := range compatibleBindings {
		h.check(binding.resourceID == firstID, "compatible binding pointed at another job")
		bindingKeys[binding.key] = true
	}
	h.check(len(bindingKeys) == 2, "compatible bindings were not distinct")
	for _, binding := range compatibleBindings {
		switch binding.key {
		case domain.UnitRegenerationRequestKey(h.ready.TokenID, regenerationMixedKeyFirst):
			h.verifyBinding(binding, regenerationMixedKeyFirst, h.ready.OriginalRevision)
		case domain.UnitRegenerationRequestKey(h.ready.TokenID, regenerationMixedKeyCompatible):
			h.verifyBinding(binding, regenerationMixedKeyCompatible, h.ready.OriginalRevision)
		default:
			h.check(false, "compatible dedup created an unknown MobileRequest key")
		}
	}
	h.check(h.mustState().ProviderCalls == 1 && h.mustState().PendingGates == 1, "compatible active dedup caused another provider call")
	requireHistory(firstID, "compatible dedup changed the gated SQLite status history", firstRunningHistory)

	if err := process.release(1, "success"); err != nil {
		h.fail("release first deterministic provider answer", err)
	}
	done := h.waitStatus(firstLocation, firstID, func(projection regenerationProjection) bool {
		return projection.Status == "DONE"
	})
	h.check(done.Outcome != nil && *done.Outcome == "rewritten" && done.Error == nil, "done projection did not contain the rewritten outcome")
	h.check(done.Step != nil && *done.Step == "Rewriting", "done projection lost the real execution step")
	h.check(done.Retryable != nil && !*done.Retryable && done.OutcomeUnknown != nil && !*done.OutcomeUnknown, "done projection safety flags were incorrect")

	doneJob := h.mustJob(firstID)
	afterFirstDocument := h.mustDocument()
	versions := h.mustVersions()
	h.check(len(versions) == 1 && afterFirstDocument.VersionCount == 1, "real rewrite did not write exactly one DocumentVersion")
	latest := versions[0]
	latestDetail := h.mustVersion(latest.ID)
	h.check(doneJob.status == "DONE" && doneJob.errorText == "" && doneJob.finishedAt != nil && doneJob.startedAt != nil, "actual first Job did not reach DONE with claim/finish timestamps")
	firstDoneHistory := [][2]string{{"", "QUEUED"}, {"QUEUED", "RUNNING"}, {"RUNNING", "DONE"}}
	requireHistory(firstID, "prove the first SQLite terminal transition", firstDoneHistory)
	requireTotal("unexpected SQLite audit rows after the first terminal transition", 3)
	h.check(regenerationMixedProjectionTime(done.JobRevision).Equal(doneJob.updatedAt), "done jobRevision differed from the actual Job row")
	h.check(regenerationMixedProjectionTime(done.DocumentRevision).Equal(afterFirstDocument.UpdatedAt), "done documentRevision differed from the actual Document row")
	h.check(done.CurrentLatestVersion != nil, "done projection omitted currentLatestVersion")
	if done.CurrentLatestVersion != nil {
		versionCreated, parseErr := domain.ParseDocumentRevision(string(done.CurrentLatestVersion.CreatedAt))
		h.check(parseErr == nil, "done currentLatestVersion createdAt was invalid")
		h.check(done.CurrentLatestVersion.ID == latest.ID && versionCreated.Equal(latest.CreatedAt), "done currentLatestVersion differed from the actual newest row")
	}
	h.check(latest.Cause == domain.VersionCauseRegenerated, "new version cause was not REGENERATED")
	h.check(latest.Detail == h.ready.UnitLabel, "new version detail did not contain the unit label")
	h.check(latest.WrittenWith != nil && *latest.WrittenWith == h.ready.PromptVersion, "new version prompt version was incorrect")
	h.check(reflect.DeepEqual(latestDetail.Units, afterFirstDocument.Units), "stored version units differed from the rewritten Document")

	expectedUnits := regenerationMixedWithRewrite(initial.Units, h.ready.UnitID, h.ready.RewrittenText)
	h.check(reflect.DeepEqual(afterFirstDocument.Units, expectedUnits), "rewrite changed more than the summary text")
	currentSummary, found := regenerationMixedUnit(afterFirstDocument.Units, h.ready.UnitID)
	h.check(found && currentSummary.Text == h.ready.RewrittenText, "actual Document summary did not contain the deterministic answer")
	currentOther, found := regenerationMixedUnit(afterFirstDocument.Units, h.ready.OtherUnitID)
	h.check(found && reflect.DeepEqual(currentOther, otherSummary), "actual control unit changed during rewrite")
	h.verifyJobInput(doneJob, h.ready.OriginalRevision, originalSummary.Text)
	var result struct {
		Outcome  string               `json:"outcome"`
		Previous *domain.DocumentUnit `json:"previous"`
		Unit     *domain.DocumentUnit `json:"unit"`
	}
	if err := json.Unmarshal(doneJob.result, &result); err != nil {
		h.fail("decode actual regenerateUnitJob result", err)
	}
	h.check(result.Outcome == "rewritten" && result.Previous != nil && result.Unit != nil, "actual Job result was not a valid rewritten result")
	if result.Previous != nil && result.Unit != nil {
		h.check(reflect.DeepEqual(*result.Previous, originalSummary), "actual Job result previous unit differed from the original row")
		h.check(reflect.DeepEqual(*result.Unit, currentSummary), "actual Job result unit differed from the rewritten row")
	}
	h.check(h.mustState().ProviderCalls == 1 && h.mustState().PendingGates == 0, "done path had an unexpected provider call or pending gate")
	h.check(len(h.mustBindings(firstID)) == 2 && len(h.mustJobs()) == 1, "done path created extra work or bindings")

	// Done-path reloads use the real public Go document/version handlers.
	documentResponse := h.public(http.MethodGet, h.documentTarget(), nil, "")
	h.check(documentResponse.status == http.StatusOK, "public Document GET = %d, want 200", documentResponse.status)
	h.assertSafeHeaders(documentResponse, true)
	var documentDetail documentDetailResponse
	if err := json.Unmarshal(documentResponse.body, &documentDetail); err != nil {
		h.fail("decode public Document GET", err)
	}
	h.check(documentResponse.header.Get("ETag") == `"`+documentDetail.Revision+`"`, "public Document ETag did not match its revision")
	detailRevision, parseErr := domain.ParseDocumentRevision(documentDetail.Revision)
	h.check(parseErr == nil && detailRevision.Equal(afterFirstDocument.UpdatedAt), "public Document revision differed from the actual row")
	h.check(reflect.DeepEqual(documentDetail.Units, afterFirstDocument.Units) && documentDetail.VersionCount == 1, "public Document reload did not see the new text/version count")

	versionsResponse := h.public(http.MethodGet, h.versionsTarget(), nil, "")
	h.check(versionsResponse.status == http.StatusOK, "public version list GET = %d, want 200", versionsResponse.status)
	h.assertSafeHeaders(versionsResponse, false)
	var versionList versionListResponse
	if err := json.Unmarshal(versionsResponse.body, &versionList); err != nil {
		h.fail("decode public version list", err)
	}
	h.check(len(versionList.Items) == 1, "public version list did not contain exactly one item")
	if len(versionList.Items) == 1 {
		item := versionList.Items[0]
		h.check(item.ID == latest.ID && item.Cause == latest.Cause && item.Detail == latest.Detail && reflect.DeepEqual(item.WrittenWith, latest.WrittenWith) && item.CreatedAt.Equal(latest.CreatedAt), "public version list differed from the actual row")
	}
	versionResponse := h.public(http.MethodGet, h.versionTarget(latest.ID), nil, "")
	h.check(versionResponse.status == http.StatusOK, "public version detail GET = %d, want 200", versionResponse.status)
	h.assertSafeHeaders(versionResponse, false)
	var versionDetail versionDetailResponse
	if err := json.Unmarshal(versionResponse.body, &versionDetail); err != nil {
		h.fail("decode public version detail", err)
	}
	h.check(versionDetail.ID == latest.ID && versionDetail.DocumentID == afterFirstDocument.ID && versionDetail.Kind == h.ready.Kind && reflect.DeepEqual(versionDetail.Units, latestDetail.Units), "public version detail did not reload the persisted rewrite")

	// The original key/revision replays durable work even though the Document
	// has moved, and returns the current DONE projection without new side effects.
	replayed := h.acceptStart(
		h.start(regenerationMixedKeyFirst, h.ready.UnitID, h.ready.OriginalRevision, false),
		regenerationMixedKeyFirst,
		h.ready.UnitID,
		h.ready.OriginalRevision,
		http.StatusOK,
		true,
	)
	h.check(replayed.JobID == firstID && reflect.DeepEqual(replayed, done), "same-key stale-revision replay did not return the current DONE projection")
	h.check(len(h.mustJobs()) == 1 && len(h.mustBindings(firstID)) == 2 && len(h.mustVersions()) == 1, "same-key replay created a job, binding or version")
	h.check(h.mustState().ProviderCalls == 1, "same-key replay caused another provider call")
	h.check(reflect.DeepEqual(h.mustDocument(), afterFirstDocument), "same-key replay changed the Document")
	h.check(h.mustJob(firstID).updatedAt.Equal(doneJob.updatedAt), "same-key replay changed the Job revision")

	// A changed payload for that key is rejected by Go before any internal call.
	verifiedBeforeConflict := h.verified
	h.rejectStart(
		h.start(regenerationMixedKeyFirst, h.ready.OtherUnitID, h.ready.OriginalRevision, false),
		http.StatusConflict,
		regenerationMixedKeyFirst,
		h.ready.OtherUnitID,
		h.ready.OriginalRevision,
		false,
	)
	h.assertCaptureCount(verifiedBeforeConflict)
	h.check(len(h.mustJobs()) == 1 && len(h.mustBindings(firstID)) == 2 && len(h.mustVersions()) == 1, "payload conflict executed persistence work")
	h.check(h.mustState().ProviderCalls == 1 && reflect.DeepEqual(h.mustDocument(), afterFirstDocument), "payload conflict executed the provider or changed the Document")

	// Start a second job at the current revision and hold its real provider call
	// after claim. It must not alter the first job's document/version while gated.
	currentRevision := string(done.DocumentRevision)
	secondInitial := h.acceptStart(
		h.start(regenerationMixedKeyFailure, h.ready.UnitID, currentRevision, true),
		regenerationMixedKeyFailure,
		h.ready.UnitID,
		currentRevision,
		http.StatusAccepted,
		false,
	)
	secondID := secondInitial.JobID
	secondLocation := regenerationMixedLocation(h.ready, secondID)
	h.check(secondID != firstID && secondInitial.Outcome == nil, "second current-revision start was not a new job")
	regenerationMixedCheckNewProjection(h, secondInitial)
	h.check(secondInitial.CurrentLatestVersion != nil && secondInitial.CurrentLatestVersion.ID == latest.ID, "second start lost the existing latest version")
	secondCreated := h.mustJob(secondID)
	h.verifyJobInput(secondCreated, currentRevision, h.ready.RewrittenText)
	secondBindings := h.mustBindings(secondID)
	h.check(len(secondBindings) == 1 && secondBindings[0].resourceID == secondID, "second job did not have exactly one scoped binding")
	if len(secondBindings) == 1 {
		h.verifyBinding(secondBindings[0], regenerationMixedKeyFailure, currentRevision)
	}
	h.check(len(h.mustJobs()) == 2 && h.mustCount(`SELECT COUNT(*) FROM "MobileRequest"`) == 3, "second start did not create exactly one Job and binding")
	secondRunning := h.waitProvider(2, secondID)
	h.check(h.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId" = ?
		AND "attemptRevision" = 1 AND "phase" = 'SUCCEEDED' AND "supersededAt" IS NOT NULL`, firstID) == 1, "first revision was not retained")
	h.check(h.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId" = ?
		AND "attemptRevision" = 2 AND "providerStarted" = TRUE AND "phase" = 'PROVIDER_STARTED'`, secondID) == 1, "missing second provider marker")
	h.verifyJobInput(secondRunning, currentRevision, h.ready.RewrittenText)
	secondGatedPublic := h.acceptStatus(h.public(http.MethodGet, secondLocation, nil, ""), secondID)
	h.check(secondGatedPublic.Status == "RUNNING" && secondGatedPublic.Step != nil && *secondGatedPublic.Step == "Rewriting" && secondGatedPublic.Outcome == nil && secondGatedPublic.Error == nil, "second public scoped status did not expose the gated RUNNING/Rewriting state")
	h.check(secondGatedPublic.CurrentLatestVersion != nil && secondGatedPublic.CurrentLatestVersion.ID == latest.ID, "second gated public status changed the latest version")
	secondRunningHistory := [][2]string{{"", "QUEUED"}, {"QUEUED", "RUNNING"}}
	requireHistory(secondID, "prove the second SQLite insert and claim before provider failure", secondRunningHistory)
	requireTotal("unexpected SQLite audit rows after the second claim", 5)
	h.check(reflect.DeepEqual(h.mustDocument(), afterFirstDocument) && len(h.mustVersions()) == 1, "gated second provider call changed document/version state")

	if err := process.release(2, "failure"); err != nil {
		h.fail("release secret-containing provider failure", err)
	}
	failed := h.waitStatus(secondLocation, secondID, func(projection regenerationProjection) bool {
		return projection.Status == "FAILED"
	})
	h.check(failed.OutcomeUnknown != nil && *failed.OutcomeUnknown && failed.Retryable != nil && !*failed.Retryable && failed.Outcome == nil, "failed projection did not fail closed with outcomeUnknown/non-retryable/null outcome")
	h.check(failed.Error != nil && *failed.Error == regenerationMixedOutcomeUnknown, "failed projection did not contain only the fixed safe error")
	h.check(failed.CurrentLatestVersion != nil && failed.CurrentLatestVersion.ID == latest.ID, "failed projection changed currentLatestVersion")
	h.check(regenerationMixedProjectionTime(failed.DocumentRevision).Equal(afterFirstDocument.UpdatedAt), "failed projection changed documentRevision")

	failedJob := h.mustJob(secondID)
	h.check(failedJob.status == "FAILED" && failedJob.errorText == regenerationMixedOutcomeUnknown && len(failedJob.result) == 0 && failedJob.finishedAt != nil, "actual second Job did not persist the safe failed/quarantine state")
	secondFailedHistory := [][2]string{{"", "QUEUED"}, {"QUEUED", "RUNNING"}, {"RUNNING", "FAILED"}}
	requireHistory(secondID, "prove the second SQLite terminal transition", secondFailedHistory)
	requireTotal("unexpected SQLite audit rows after the second terminal transition", 6)
	h.check(failedJob.step == "Rewriting", "actual second Job was not claimed at Rewriting before failure")
	h.check(regenerationMixedProjectionTime(failed.JobRevision).Equal(failedJob.updatedAt), "failed jobRevision differed from the actual Job row")
	h.verifyJobInput(failedJob, currentRevision, h.ready.RewrittenText)
	h.check(reflect.DeepEqual(h.mustDocument(), afterFirstDocument) && len(h.mustVersions()) == 1, "provider failure wrote document text or a version")
	h.check(h.mustJob(firstID).status == "DONE" && h.mustJob(firstID).updatedAt.Equal(doneJob.updatedAt), "second job changed the first DONE job")
	h.check(h.mustState().ProviderCalls == 2 && h.mustState().PendingGates == 0, "failure path had an unexpected provider call or gate")

	failedReplay := h.acceptStart(
		h.start(regenerationMixedKeyFailure, h.ready.UnitID, currentRevision, false),
		regenerationMixedKeyFailure,
		h.ready.UnitID,
		currentRevision,
		http.StatusOK,
		true,
	)
	h.check(failedReplay.JobID == secondID && reflect.DeepEqual(failedReplay, failed), "failed same-key replay did not return the identical safe projection")
	h.check(len(h.mustJobs()) == 2 && h.mustCount(`SELECT COUNT(*) FROM "MobileRequest"`) == 3 && len(h.mustVersions()) == 1, "failed replay created new persistence work")
	h.check(h.mustState().ProviderCalls == 2 && reflect.DeepEqual(h.mustDocument(), afterFirstDocument), "failed replay called the provider or changed the Document")

	// A new key at the same current revision reaches the real Next quarantine.
	h.rejectStart(
		h.start(regenerationMixedKeyQuarantine, h.ready.UnitID, currentRevision, false),
		http.StatusConflict,
		regenerationMixedKeyQuarantine,
		h.ready.UnitID,
		currentRevision,
		true,
	)
	h.check(len(h.mustJobs()) == 2 && h.mustCount(`SELECT COUNT(*) FROM "MobileRequest"`) == 3 && len(h.mustVersions()) == 1, "quarantine created a third job, binding or version")
	h.check(h.mustState().ProviderCalls == 2 && h.mustState().PendingGates == 0, "quarantine caused a third provider call")
	h.check(h.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId" = ?
		AND "phase" = 'QUARANTINED' AND "finishedAt" IS NOT NULL AND "supersededAt" IS NULL`, secondID) == 1, "missing quarantine")
	h.check(reflect.DeepEqual(h.mustDocument(), afterFirstDocument), "quarantine changed the Document")
	requireHistory(firstID, "replay or quarantine changed the first SQLite terminal history", firstDoneHistory)
	requireHistory(secondID, "replay or quarantine changed the second SQLite terminal history", secondFailedHistory)
	requireTotal("replay or quarantine added unrelated SQLite audit rows", 6)

	finalState := h.mustState()
	h.check(finalState.ProviderCalls == 2 && finalState.PendingGates == 0 && finalState.ActiveRequests == 0 && finalState.RouteErrors == 0 && !finalState.Stopping, "helper did not finish with two calls, no gates/requests/errors and a running listener")
	h.check(finalState.CaptureCount == h.verified, "not every real internal HTTP request had a verified raw body and fresh HMAC")
	h.check(h.mustCount(`SELECT COUNT(*) FROM "Job" WHERE "status" IN ('QUEUED', 'RUNNING')`) == 0, "runner still had unfinished work before cleanup")

	if err := h.close(); err != nil {
		h.fail("ordered mixed journey cleanup", err)
	}
	if err := statusAudit.close(); err != nil {
		h.fail("remove the isolated SQLite status-audit fixture", err)
	}
	for _, path := range []string{process.readyPath, process.cleanupPath, process.tempDir} {
		_, statErr := os.Stat(path)
		h.check(errors.Is(statErr, os.ErrNotExist), "mixed temporary path remained after cleanup")
	}
	t.Logf("mixed journey passed on %s with %d verified internal HTTP captures and clean Node/Go cleanup", map[bool]string{true: "PostgreSQL", false: "SQLite"}[h.postgres], h.verified)
}
