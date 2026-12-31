//go:build integration

package api

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

// The test app runs on the same host as the ephemeral HTTPS listener. Pass
// only a file path to the compiler, never a token or a database URL.
func TestFlutterJourneysHTTPS(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_FLUTTER") != "1" {
		t.Skip("requires a local Flutter desktop toolchain")
	}
	runFullstackJourney(t, "flutter")
}

func savedRoleWithSkill() string {
	return strings.NewReplacer(`"skillIds":[]`, `"skillIds":["archived"]`,
		`"experience":`, `"skills":[{"id":"archived","name":"Illustration"}],"experience":`,
		`"entrySkills":false`, `"entrySkills":true`).Replace(sentFixture)
}

func TestStandaloneFlutterDocumentsHTTPS(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_FLUTTER") != "1" {
		t.Skip("requires a local Flutter desktop toolchain")
	}
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	e.server.config.GoDocumentWrites = true
	e.server.config.UndoRewrite = true
	e.server.config.DocumentRestore = true
	e.server.config.DocumentChat = true
	e.database.Exec(`INSERT INTO "ChatMessage"(id,"applicationId",role,text,edits,"createdAt")
		VALUES ('native-reply','app-sent','AI','Shortened the subject.',`+e.database.JSONPlaceholder()+`,?)`,
		`[{"document":"EMAIL","unitId":"subject","text":"Hello","previousText":"Earlier subject"}]`, e.database.Now)
	e.server.config.RegenerationStatus = true
	e.server.config.DocumentAIStatus = true
	e.server.config.DocumentAILookup = true
	token := e.issueWorkerToken(t)
	// Save a real job and its version without dispatching to an external provider.
	db := e.database
	scope := domain.UnitRegenerationScope{ApplicationID: "app-sent", ProfileID: "profile-1", TokenID: regenerationIntegrationTokenID(t, e, token), Kind: domain.DocumentKindResume, UnitID: "experience:1"}
	started, err := db.Store.StartUnitRegeneration(t.Context(), store.UnitStartRequest{
		Scope: scope, Now: db.Now, IdempotencyKey: "standalone-windows-role",
		ExpectedRevision: regenerationIntegrationRevision(t, e, scope.ApplicationID, scope.ProfileID, scope.Kind),
	})
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := db.Store.ClaimUnit(t.Context(), started.JobID, db.Now)
	if err != nil || !claimed {
		t.Fatal("claim role", err)
	}
	if err := db.Store.ReserveUnitProvider(t.Context(), execution, db.Now); err != nil {
		t.Fatal(err)
	}
	execution.ProviderStarted = true
	if _, err := db.Store.CompleteUnit(t.Context(), execution, store.UnitAnswer{Text: "Rewritten role", PromptVersion: "fixture"}, db.Now); err != nil {
		t.Fatal(err)
	}
	seed := newRegenerationIntegrationStatusSeed(t, e, "saved-unit", regenerationIntegrationTokenID(t, e, token))
	seedRegenerationIntegrationJob(t, e, seed)
	seedDocumentAIStatus(t, e.database, "app-sent", "profile-1", seed.scope.TokenID)
	e.database.Exec(`UPDATE "Job" SET status='DONE',result='{"outcome":"changed"}' WHERE id=?`, seed.scope.JobID)
	seedEmailRefinement(e)
	enableEmailWriting(e)
	seedDocumentSet(e)
	e.server.config.DraftSections, e.server.config.DraftSectionAdditions = true, true
	e.server.config.DraftCustomSections = true
	e.server.config.DraftCustomItems = true
	e.server.config.DraftHeader = true
	e.server.config.SentCopyEdits = true
	e.server.config.SentProfileSync = true
	e.server.config.SentCustomSections, e.server.config.SentCustomItems = true, true
	e.server.config.SentEntrySkills = true
	e.server.config.SentSections = true
	e.server.config.SentEntries, e.server.config.SentProfilePush = true, true
	db.Exec(`INSERT INTO "Application" (id,"profileId",title,company,role,status,"sentAt",frozen,"createdAt","updatedAt")
		VALUES ('sent-edit','profile-1','Designer','Archive Studio','Designer','SENT',?,`+db.JSONPlaceholder()+`,?,?)`, decisionStamp, savedRoleWithSkill(), decisionStamp, decisionStamp)
	db.Exec(`UPDATE "Application" SET sections='{"order":[]}' WHERE id='sent-edit'`)
	db.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt")
		VALUES ('sent-resume','sent-edit','RESUME','[{"id":"experience:1","label":"Role","text":"Saved wording"}]',?)`, decisionStamp)
	e.server.config.DraftEntryDetails = true
	e.server.config.DraftEntrySkills, e.server.config.DraftProfileSync = true, true
	db.Exec(`INSERT INTO "Project"(id,"profileId",name,bullets,"updatedAt") VALUES ('desk-linked','profile-1','Workshop','Hosted events',?)`, decisionStamp)
	db.Exec(`INSERT INTO "Skill"(id,"profileId",name,"group",sort,"createdAt") VALUES ('desk-skill','profile-1','Editing','',5,?)`, decisionStamp)
	db.Exec(`INSERT INTO "ProjectSkill"("projectId","skillId") VALUES ('desk-linked','desk-skill')`)
	e.server.config.DraftEntries, e.server.config.DraftProfilePush = true, true
	db.Exec(`INSERT INTO "Certification" (id,"profileId",name,"onResumes","updatedAt") VALUES ('local-cert','profile-1','Accessibility Specialist',true,?)`, decisionStamp)
	calls := enableComposerFixture(t, e, true)
	server := httptest.NewTLSServer(e.server)
	defer server.Close()
	runFlutterFixture(t, filepath.Join("..", "..", ".."), server, map[string]string{
		"profile": "profile-1", "application": "app-sent", "token": token, "journey": "standalone-documents",
		"job": seed.scope.JobID, "revision": seed.revision,
		"documentJob": savedDocumentJob,
	})
	var jobs int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "Job"`).Scan(&jobs); err != nil || jobs != 8 || calls.Load() != 5 {
		t.Fatal("unexpected job count", jobs, err)
	}
	draft, err := db.Store.GetDocument(t.Context(), "app-empty", "profile-1", domain.DocumentKindEmail)
	if err != nil || len(draft.Units) != 3 || draft.Units[0].Text != "private@example.invalid" || draft.Units[1].Text != "New subject" || draft.Units[2].Text != "New email" || draft.VersionCount != 5 {
		t.Fatal("group email readback", err)
	}
	checkPriorEmail(t, e, "Original body")
	var private bool
	if err := db.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Application" WHERE id='sent-edit' AND CAST(sections AS TEXT) LIKE '%"experience:1"%[]%' AND CAST(sections AS TEXT) LIKE '%ADDRESS%')`).Scan(&private); err != nil || !private {
		t.Fatal("missing saved skill override", err)
	}
	if err := db.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Document" WHERE id='sent-resume' AND CAST(units AS TEXT) LIKE '%First panel%' AND CAST(units AS TEXT) LIKE '%Second panel%')
		AND NOT EXISTS(SELECT 1 FROM "CustomSection" WHERE title='Archive panels')`).Scan(&private); err != nil || !private {
		t.Fatal("sent custom section or private items", err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*)=1 FROM "MobileRequest" WHERE operation LIKE 'sentProfileSync:%'`).Scan(&private); err != nil || !private {
		t.Fatal("sent sync receipt", err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*)=1 FROM "Publication" WHERE "profileId"='profile-1' AND citation='Sent report'`).Scan(&private); err != nil || !private {
		t.Fatal("sent publication sharing", err)
	}
	if err := db.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Application" a JOIN "Document" d ON d."applicationId"=a.id WHERE a.id='sent-edit' AND CAST(a.frozen AS TEXT) LIKE '%Corrected role%' AND CAST(a.frozen AS TEXT) LIKE '%Stored theme%' AND CAST(a.frozen AS TEXT) LIKE '%LETTER%' AND CAST(d.units AS TEXT) LIKE '%Saved wording%')`).Scan(&private); err != nil || !private {
		t.Fatal("sent-copy details or delivery settings", err)
	}
	if err := db.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Application" WHERE id='app-empty' AND CAST(frozen AS TEXT) LIKE '%Studio designer%' AND CAST(frozen AS TEXT) LIKE '%Private workshop%' AND CAST(sections AS TEXT) LIKE '%project:desk-linked%') AND NOT EXISTS(SELECT 1 FROM "Profile" WHERE headline='Studio designer') AND EXISTS(SELECT 1 FROM "Project" WHERE id='desk-linked' AND name='Workshop')`).Scan(&private); err != nil || !private {
		t.Fatal("draft header isolation", err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*)=1 AND MAX(i.title)='Access' AND MAX(i.details)='Presented research' FROM "CustomSection" s JOIN "CustomItem" i ON s.id=i."sectionId" WHERE s.title='Talks' AND s."profileId"='profile-1'`).Scan(&private); err != nil || !private {
		t.Fatal("custom transfer scope", err)
	}
	resume, err := db.Store.GetDocument(t.Context(), "app-empty", "profile-1", domain.DocumentKindResume)
	if err != nil || len(resume.Units) != 6 || resume.Units[1].ID != "certification:local-cert" || resume.Units[1].Text != "Accessibility Specialist" || resume.Units[2].Text != "Presented research" || resume.Units[3].Label != "Revised talk" || !(resume.Units[4].Text == "Built tools" && resume.Units[5].Text == "Hosted events" || resume.Units[5].Text == "Built tools" && resume.Units[4].Text == "Hosted events") {
		t.Fatal("profile section readback", err)
	}
	doc, err := e.database.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil || len(doc.Units) != 2 || doc.Units[0].Text != "Short summary" || doc.Units[1].Text != "Led Go projects" || doc.VersionCount != 8 {
		t.Fatalf("standalone document readback: %d versions, %d units, %v", doc.VersionCount, len(doc.Units), err)
	}
	var receipts int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'undoMessage:%' AND "resourceId"='app-sent'`).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatal("lost message undo receipt", receipts, err)
	}
	email, err := db.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindEmail)
	if err != nil || len(email.Units) != 1 || email.Units[0].Text != "Earlier subject" || email.VersionCount != 2 {
		t.Fatal("message undo readback", err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'document-restore:%'`).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatal("lost group restore receipt", receipts, err)
	}
	var undone string
	if err := db.DB.QueryRow(`SELECT units FROM "DocumentVersion" WHERE "documentId"='doc-resume' AND cause='UNDONE'`).Scan(&undone); err != nil {
		t.Fatal(err)
	}
	units := domain.ParseDocumentUnits([]byte(undone))
	if len(units) != 2 || units[0].Text != "Edited through standalone Go." || units[1].Text != "Led Go projects" {
		t.Fatal("unrelated edit lost on undo")
	}
}

func TestStandaloneFlutterAgentHTTPS(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_FLUTTER") != "1" {
		t.Skip("requires a local Flutter desktop toolchain")
	}
	e := standaloneAPI(t)
	enableStandaloneDecisions(e)
	pendingDecision(e.database, "profile-1", "native-review", "approve")
	e.database.Exec(`UPDATE "Document" SET units=`+e.database.JSONPlaceholder()+` WHERE id='native-review-resume'`,
		`[{"id":"summary","label":"Summary","text":"Private review text"}]`)
	e.database.Exec(`UPDATE "Application" SET company='Studio',role='Designer',title='Designer' WHERE id='native-review'`)
	server := httptest.NewTLSServer(e.server)
	defer server.Close()
	runFlutterFixture(t, filepath.Join("..", "..", ".."), server, map[string]string{
		"profile": "profile-1", "application": "native-review", "token": e.issueToken(t, false), "journey": "standalone-agent",
	})
	var n int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "Application" WHERE id='native-review' AND "awaitingReview"=false AND status='DRAFT' AND "sentAt" IS NULL`).Scan(&n); err != nil || n != 1 {
		t.Fatal("reviewed draft not visible or unexpectedly sent", err)
	}
}

func TestStandaloneFlutterFindHTTPS(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_FLUTTER") != "1" {
		t.Skip("requires a local Flutter desktop toolchain")
	}
	e := standaloneAPI(t)
	e.server.config.Positions, e.server.config.PositionStatus = true, true
	token := e.issueToken(t, false)
	identity, err := e.database.Store.VerifyPersonalToken(t.Context(), auth.HashToken(token), e.auth.Fingerprint(), e.database.Now)
	if err != nil {
		t.Fatal(err)
	}
	seedPositionStatus(e.database, identity.ID, "profile-1")
	server := httptest.NewTLSServer(e.server)
	defer server.Close()
	runFlutterFixture(t, filepath.Join("..", "..", ".."), server, map[string]string{
		"profile": "profile-1", "application": "app-sent", "token": token, "journey": "standalone-find", "search": searchHandle,
	})
	var unchanged bool
	if err := e.database.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM "Job")=2 AND (SELECT COUNT(*) FROM "MobileRequest")=2 AND NOT EXISTS(SELECT 1 FROM "PostingScore")`).Scan(&unchanged); err != nil || !unchanged {
		t.Fatal("checking status created jobs, requests or scores", err)
	}
}

func TestStandaloneFlutterMessageHTTPS(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	for _, client := range []string{"windows", "browser"} {
		t.Run(client, func(t *testing.T) {
			dir := ""
			if client == "browser" {
				if os.Getenv("DOSSIER_TEST_STANDALONE_WEB") != "1" {
					t.Skip("requires live Web build")
				}
				dir = filepath.Join(root, "mobile", "build", "web")
			} else if os.Getenv("DOSSIER_TEST_FLUTTER") != "1" {
				t.Skip("requires Flutter Windows")
			}
			e := standaloneWithFiles(t, dir, "")
			if client == "browser" {
				e.server.now = func() time.Time { return time.Now().UTC() }
				e.server.config.WebDocumentAI = true
				e.database.Store = e.database.Store.WithWebDocumentAI(e.auth.Fingerprint())
				e.database.Exec(`UPDATE "Application" SET status='OFFER',"messageDraft"=? WHERE id='app-sent'`, savedMessageJSON)
			}
			enableMessageWriting(e)
			e.server.config.GmailRead = true
			e.database.Exec(`INSERT INTO "EmailMessage" (id,"gmailId","threadId","applicationId",direction,subject,body,"sentAt")
 VALUES ('draft-mail','draft-gmail','draft-thread','app-sent','INCOMING','Portfolio review','Saved locally',?)`, e.database.Now.Format(time.RFC3339Nano))
			calls := enableComposerFixture(t, e, true)
			server := httptest.NewTLSServer(e.server)
			defer server.Close()
			if client == "browser" {
				ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, "node", filepath.Join(root, "scripts", "standalone-web-message-test.mjs"), server.URL)
				cmd.Stdin = strings.NewReader(fixturePassword)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("message journey: %v\n%s", err, out)
				}
			} else {
				runFlutterFixture(t, root, server, map[string]string{"profile": "profile-1", "application": "app-sent", "token": e.issueWorkerToken(t), "journey": "standalone-message"})
			}
			var ok bool
			if err := e.database.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM "Job" WHERE type='write-message' AND status='DONE')=1 AND NOT EXISTS(SELECT 1 FROM "GmailReplyDelivery") AND NOT EXISTS(SELECT 1 FROM "EmailMessage" WHERE direction='OUTGOING')`).Scan(&ok); err != nil || !ok || calls.Load() != 1 {
				t.Fatal("draft dispatch", err, calls.Load())
			}
		})
	}
}

func TestStandaloneFlutterMailHTTPS(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_FLUTTER") != "1" {
		t.Skip("requires a local Flutter desktop toolchain")
	}
	e := standaloneAPI(t)
	e.server.config.MessageDrafts = true
	seedLocalInterview(e)
	e.database.Exec(`UPDATE "Application" SET "messageDraft"=? WHERE id='app-sent'`, savedMessageJSON)
	e.server.config.GmailRead = true
	e.server.config.InboxManage = true
	e.server.config.GmailDrafts = true
	e.server.config.GmailStatus = true
	enableInterviewPreparation(e)
	seedRequirements(e)
	calls := enableComposerFixture(t, e, true)
	token := e.issueWorkerToken(t)
	identity, err := e.database.Store.VerifyPersonalToken(t.Context(), auth.HashToken(token), e.auth.Fingerprint(), e.database.Now)
	if err != nil {
		t.Fatal(err)
	}
	handle := auth.HashToken(`["delivery",{"applicationId":"app-sent","profileId":"profile-1","tokenId":"` + identity.ID + `"},"` + strings.Repeat("b", 64) + `"]`)
	e.database.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash","mobileReceipt","sentId") VALUES ('old-application','fixture',?,'confirmed')`, handle)
	e.database.Exec(`INSERT INTO "EmailMessage" (id,"gmailId","threadId","applicationId",direction,subject,body,"sentAt")
		VALUES ('native-mail','native-gmail','native-thread','app-sent','INCOMING','Portfolio review','Saved locally',?)`, e.database.Now.Format(time.RFC3339Nano))
	server := httptest.NewTLSServer(e.server)
	defer server.Close()
	runFlutterFixture(t, filepath.Join("..", "..", ".."), server, map[string]string{
		"profile": "profile-1", "application": "app-sent", "token": token, "journey": "standalone-mail",
	})
	var ok bool
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "EmailMessage" WHERE id='native-mail' AND "handledAt" IS NOT NULL AND body='Saved locally' AND "replyDraft"='Tuesday works.')
		AND EXISTS(SELECT 1 FROM "Application" WHERE id='app-sent' AND "messageDraft" IS NULL AND "contactedAt" IS NOT NULL)
		AND EXISTS(SELECT 1 FROM "Interview" WHERE id='local-round' AND "at" IS NULL AND notes='Keep this round' AND "prepWrittenWith"='prepare-interview@2')
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'interviewDate:%')=1
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'applicationMessage:%')=1
		AND NOT EXISTS(SELECT 1 FROM "EmailMessage" WHERE direction='OUTGOING')
		AND (SELECT COUNT(*) FROM "GmailReplyDelivery")=1 AND EXISTS(SELECT 1 FROM "GmailReplyDelivery" WHERE "sentId"='confirmed')
		AND EXISTS(SELECT 1 FROM "Application" WHERE id='app-sent' AND "matchedWith"='score-posting@3')
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'inbox:%')=1`).Scan(&ok); err != nil || !ok || calls.Load() != 2 {
		t.Fatal("mail handling did not commit exactly once", err)
	}
}

func runFlutterJourneys(t *testing.T, root string, h *regenerationMixedHarness, proxy *httptest.Server) {
	t.Helper()
	f := h.ready
	now := time.Now().UTC().Truncate(time.Millisecond)
	next := now.Add(18 * time.Hour).Format(time.RFC3339Nano)
	stamp := now.Format(time.RFC3339Nano)
	h.database.Exec(`UPDATE "Application" SET status='INTERVIEW',"furthestStage"='INTERVIEW',"sentAt"=?,"nextInterviewAt"=? WHERE id=?`, stamp, next, f.ApplicationID)
	h.database.Exec(`INSERT INTO "Interview" (id,"applicationId",round,"at",prep,"updatedAt") VALUES ('native-round',?,1,?,`+h.database.JSONPlaceholder()+`,?)`, f.ApplicationID, next, `[{"text":"Review portfolio","why":"Show examples"}]`, stamp)
	h.database.Exec(`INSERT INTO "Posting" (id,source,"externalId",company,title,description,complete,url,"updatedAt") VALUES
		('zz-native','portal','native','Harbor Studio','Designer','Design accessible products.',true,'https://example.test/native',?)`, stamp)
	h.database.Exec(`INSERT INTO "PostingScore" (source,"externalId","profileId",score,reasons,"redFlags","scoredWith","updatedAt")
		VALUES ('portal','native',?,83,'[]','[]','test',?)`, f.ProfileID, stamp)
	credentials := testAPI{database: h.database, auth: h.authenticator}
	reader := credentials.issueToken(t, true)
	expired := credentials.issueToken(t, true)
	// The full-stack server uses wall time, unlike the frozen API fixtures.
	h.database.Exec(`UPDATE "PersonalToken" SET "expiresAt"=? WHERE hash=?`, now.Add(time.Hour).Format(time.RFC3339Nano), auth.HashToken(reader))
	h.database.Exec(`UPDATE "PersonalToken" SET "expiresAt"=? WHERE hash=?`, now.Add(-time.Hour).Format(time.RFC3339Nano), auth.HashToken(expired))
	runFlutterFixture(t, root, proxy, map[string]string{
		"profile": f.ProfileID, "application": f.ApplicationID,
		"token": f.Token, "reader": reader, "expired": expired,
	})
	verifyFlutterJourneys(t, root, h)
}

func runFlutterFixture(t *testing.T, root string, proxy *httptest.Server, fixture map[string]string) {
	t.Helper()
	fixture["origin"] = proxy.URL
	fixture["certificate"] = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: proxy.Certificate().Raw}))
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "journeys.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	device := map[string]string{"windows": "windows", "darwin": "macos", "linux": "linux"}[runtime.GOOS]
	if device == "" {
		t.Fatal("unsupported Flutter desktop host")
	}
	cmd := exec.CommandContext(ctx, "flutter", "test", "--no-pub", "-d", device, "--reporter", "expanded",
		"--dart-define=VITAE_FIXTURE="+filepath.ToSlash(path), "integration_test/journeys_test.dart")
	cmd.Dir = filepath.Join(root, "mobile")
	if runtime.GOOS == "windows" {
		// Killing flutter.bat alone leaves the runner holding the executable open.
		cmd.Cancel = func() error {
			return exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F").Run()
		}
	}
	cmd.Env = []string{}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(strings.ToUpper(entry), "=")
		if !strings.HasPrefix(name, "DOSSIER_") && !strings.HasSuffix(name, "DATABASE_URL") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.WaitDelay = 5 * time.Second
	output, err := cmd.CombinedOutput()
	log := string(output)
	for _, field := range []string{"token", "reader", "expired"} {
		if value := fixture[field]; value != "" {
			log = strings.ReplaceAll(log, value, "[fixture]")
		}
	}
	t.Log(log)
	if err != nil {
		t.Fatalf("Flutter journeys: %v (context: %v)", err, ctx.Err())
	}
}

func verifyFlutterJourneys(t *testing.T, root string, h *regenerationMixedHarness) {
	t.Helper()
	f := h.ready
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	for _, check := range []struct{ name, query string }{
		{"sent posting", `SELECT COUNT(*) FROM "Application" a JOIN "Posting" p ON p."applicationId"=a.id WHERE a."profileId"=? AND p.id='zz-native' AND a.status='SENT' AND a."sentVia"='PORTAL'`},
		{"manual tracking", `SELECT COUNT(*) FROM "Application" a JOIN "Note" n ON n."applicationId"=a.id WHERE a."profileId"=? AND a.company='Native Tracking' AND a.status='SENT' AND n.body='Follow up soon'`},
		{"saved reply", `SELECT COUNT(*) FROM "Application" a JOIN "EmailMessage" m ON m."applicationId"=a.id WHERE a."profileId"=? AND m.id='reply-1' AND m."replyDraft"='Tuesday works.'`},
	} {
		if h.mustCount(check.query, f.ProfileID) != 1 {
			t.Errorf("incorrect persisted %s", check.name)
		}
	}
	if h.mustCount(`SELECT COUNT(*) FROM "EmailMessage" WHERE direction='OUTGOING'`) != 0 ||
		h.mustCount(`SELECT COUNT(*) FROM "Application" WHERE "profileId"=?`, f.ProfileID) != 3 ||
		h.mustCount(`SELECT COUNT(*) FROM "Application" WHERE company='Native Tracking'`) != 1 {
		t.Fatal("unexpected delivery or duplicated application")
	}
	// Cross-check the saved records through the web page loaders after the
	// native process has exited. Only the fixture database is shared.
	web := exec.CommandContext(ctx, "node", "node_modules/vitest/vitest.mjs", "run", "--project", "node", "src/test/flutter-parity-helper.test.ts")
	web.Dir = root
	web.Env = regenerationMixedEnvironment(map[string]string{
		"CI": "1", "VITAE_FLUTTER_TEST_DB": h.database.DatabaseURL(),
		"VITAE_FLUTTER_TEST_PROFILE": f.ProfileID, "VITAE_FLUTTER_TEST_APPLICATION": f.ApplicationID,
	}, "DOSSIER_TEST_POSTGRES_URL", "DATABASE_URL", "TEST_DATABASE_URL")
	web.WaitDelay = 5 * time.Second
	report, err := web.CombinedOutput()
	if err != nil || !strings.Contains(string(report), "1 passed") {
		t.Fatalf("web comparison: %v: %s", err, strings.ReplaceAll(string(report), h.database.DatabaseURL(), "[fixture]"))
	}
	t.Log("web loaders and matching tracked application passed")
}
