//go:build integration

package api

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestRegenerationExecutorRestart(t *testing.T) {
	t.Run("during_provider", func(t *testing.T) { verifyExecutorRestart(t, false) })
	t.Run("after_document_commit", func(t *testing.T) { verifyExecutorRestart(t, true) })
}

func verifyExecutorRestart(t *testing.T, afterCommit bool) {
	t.Helper()
	db := storetest.New(t)
	launch := func(previous string, pause bool) *regenerationMixedHarness {
		process := launchRegenerationExecutor(t, db.DatabaseURL(), previous, pause)
		h := newRegenerationMixedHarness(t, db, process)
		t.Cleanup(func() {
			if err := h.close(); err != nil {
				t.Errorf("restart harness cleanup: %s", process.sanitized(err.Error()))
			}
		})
		h.enable()
		return h
	}
	first := launch("", afterCommit)
	key, unit, revision := regenerationMixedKeyFirst, first.ready.UnitID, first.ready.OriginalRevision
	started := first.acceptStart(first.start(key, unit, revision, true), key, unit, revision, http.StatusAccepted, false)
	id := started.JobID
	first.waitProvider(1, id)
	phase, versionCount := "PROVIDER_STARTED", 0
	expected := first.ready.OriginalUnits
	if afterCommit {
		if err := first.process.release(1, "success"); err != nil {
			first.fail("release provider", err)
		}
		deadline := time.Now().Add(15 * time.Second)
		for !first.mustState().AwaitingFinish {
			first.check(time.Now().Before(deadline) && first.mustJob(id).status == "RUNNING", "did not reach acknowledgment boundary")
			time.Sleep(20 * time.Millisecond)
		}
		phase, versionCount = "COMMITTED", 1
		expected = regenerationMixedWithRewrite(expected, unit, first.ready.RewrittenText)
	}
	first.check(first.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId"=?
		AND "phase"=? AND "providerStarted"=TRUE AND "attemptRevision"=1`, id, phase) == 1, "wrong pre-crash marker")
	document, versions := first.mustDocument(), first.mustVersions()
	first.check(reflect.DeepEqual(document.Units, expected) && len(versions) == versionCount, "wrong pre-crash document or history")
	first.check(first.mustState().ProviderCalls == 1 && !first.process.exited(), "expected one live executor call")

	// Wait for OS-confirmed exit before starting another writer. A hard kill
	// deliberately skips the child's cleanup marker; Go still owns its TempDir.
	p := first.process
	err := p.killAndWait(10 * time.Second)
	first.check(p.exited() && err != nil && p.cmd.ProcessState != nil && !p.cmd.ProcessState.Success(), "executor did not exit abnormally")
	p.control.CloseIdleConnections()
	p.finished = true
	if err := first.close(); err != nil {
		first.fail("close first listener", err)
	}
	first.check(first.mustJob(id).status == "RUNNING", "original process acknowledged before exit")

	next := launch(p.readyPath, false)
	next.check(next.ready.TokenID == first.ready.TokenID, "restart replaced the device")
	location := regenerationMixedLocation(next.ready, id)
	status := next.acceptStatus(next.public(http.MethodGet, location, nil, ""), id)
	next.check(status.Status == "FAILED" && status.OutcomeUnknown != nil && *status.OutcomeUnknown &&
		status.Retryable != nil && !*status.Retryable && status.Outcome == nil &&
		status.Error != nil && *status.Error == regenerationMixedOutcomeUnknown, "recovery did not fail closed")
	next.check(next.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId"=?
		AND "phase"='QUARANTINED' AND "providerStarted"=TRUE AND "finishedAt" IS NOT NULL`, id) == 1, "lost quarantine")
	replay := next.acceptStart(next.start(key, unit, revision, false), key, unit, revision, http.StatusOK, true)
	next.check(reflect.DeepEqual(replay, status), "replay changed the recovered outcome")
	current := string(status.DocumentRevision)
	next.check(regenerationMixedProjectionTime(status.DocumentRevision).Equal(document.UpdatedAt), "incorrect recovered document revision")
	next.rejectStart(next.start(regenerationMixedKeyQuarantine, unit, current, false),
		http.StatusConflict, regenerationMixedKeyQuarantine, unit, current, true)
	next.check(next.mustState().ProviderCalls == 0 && len(next.mustJobs()) == 1 && len(next.mustBindings(id)) == 1,
		"restart or replay created duplicate work")
	next.check(reflect.DeepEqual(next.mustDocument(), document) && reflect.DeepEqual(next.mustVersions(), versions),
		"restart changed document or version history")
}
