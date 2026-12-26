//go:build integration

package api

import "github.com/FNXDOOM/vitae/backend/internal/storetest"

// Reproduce the durable state at interruption without contacting Google or
// dispatching a second real job. The main journey supplies the live AI crash.
func seedRollbackReservations(h *regenerationMixedHarness) {
	h.t.Helper()
	db := h.database
	const stamp = "2026-12-01T00:00:00.000Z"
	db.Exec(`INSERT INTO "Application" (id,"profileId","interviewEventId","updatedAt")
		VALUES ('rollback-app',?,'pending:0123456789abcdef0123456789abcdef',?)`, h.ready.ProfileID, stamp)
	db.SeedJob(storetest.JobFixture{ID: "before-dispatch", Key: "before-dispatch", ApplicationID: "rollback-app",
		Type: "regenerate-unit", Status: "RUNNING", Input: `{"mobileScope":{}}`})
	db.Exec(`INSERT INTO "MobileRegenerationAttempt" ("jobId","applicationId",kind,"unitId","attemptRevision",phase,"providerStarted","createdAt")
		VALUES ('before-dispatch','rollback-app','RESUME','summary',1,'PREPARING',false,?)`, stamp)
	db.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash","mobileReceipt","sentId")
		VALUES ('incoming','reply','unknown-receipt',NULL),('other','reply','sent-receipt','confirmed')`)
	db.Exec(`INSERT INTO "AgentCandidate" (id,source,"externalId","dedupeKey",status,error,"updatedAt")
		VALUES ('rollback-agent','TEST','rollback-agent','rollback-agent','DRAFTING','Mobile preparation pending',?)`, stamp)
	for _, op := range []string{"prepare:started", "score:started"} {
		db.SeedMobileRequest(storetest.MobileRequestFixture{Key: op, TokenID: h.ready.TokenID, Operation: op, ResourceID: "pending-" + op})
	}
}

func checkRollbackReservations(h *regenerationMixedHarness) {
	h.t.Helper()
	for label, query := range map[string]string{
		"pre-dispatch failure": `SELECT COUNT(*) FROM "Job" j JOIN "MobileRegenerationAttempt" a ON j.id=a."jobId"
			WHERE j.id='before-dispatch' AND j.status='FAILED' AND a.phase='FAILED_PRE_PROVIDER' AND NOT a."providerStarted"`,
		"calendar":         `SELECT COUNT(*) FROM "Application" WHERE id='rollback-app' AND "interviewEventId"='pending:0123456789abcdef0123456789abcdef'`,
		"unconfirmed mail": `SELECT COUNT(*) FROM "GmailReplyDelivery" WHERE "mobileReceipt"='unknown-receipt' AND "sentId" IS NULL`,
		"confirmed mail":   `SELECT COUNT(*) FROM "GmailReplyDelivery" WHERE "mobileReceipt"='sent-receipt' AND "sentId"='confirmed'`,
		"draft claim":      `SELECT COUNT(*) FROM "AgentCandidate" WHERE id='rollback-agent' AND status='DRAFTING' AND error='Mobile preparation pending'`,
	} {
		if h.mustCount(query) != 1 {
			h.t.Fatalf("rollback lost %s", label)
		}
	}
	for _, op := range []string{"prepare:started", "score:started"} {
		if h.mustCount(`SELECT COUNT(*) FROM "MobileRequest" WHERE "key"=? AND operation=? AND "tokenId"=? AND "resourceId"=?`, op, op, h.ready.TokenID, "pending-"+op) != 1 {
			h.t.Fatalf("rollback lost %s reservation", op)
		}
	}
	if h.mustCount(`SELECT COUNT(*) FROM "MobileRequest" r JOIN "Profile" p ON p.id=r."resourceId"
		WHERE r.operation LIKE 'profileManagement:%' AND p.name='Rollback copy' AND r."tokenId"=?`, h.ready.TokenID) != 1 {
		h.t.Fatal("rollback lost the device-bound profile copy receipt")
	}
	if h.mustCount(`SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'workspace.preferences:%' AND "tokenId"=? AND "resourceId"=?`, h.ready.TokenID, h.ready.ProfileID) != 1 {
		h.t.Fatal("rollback lost the workspace preference receipt")
	}
	// Two regeneration requests, two reservations, a profile copy and a preference.
	if h.mustCount(`SELECT COUNT(*) FROM "Job"`) != 3 || h.mustCount(`SELECT COUNT(*) FROM "MobileRequest"`) != 6 ||
		h.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt"`) != 3 {
		h.t.Fatal("rollback changed job, binding or attempt counts")
	}
}
