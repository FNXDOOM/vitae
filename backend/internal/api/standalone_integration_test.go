//go:build integration

package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
	"github.com/FNXDOOM/vitae/backend/internal/notification"
	"github.com/FNXDOOM/vitae/backend/internal/pdf"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

// Generated once with src/lib/auth/password-hash.ts; the test runs without Node.
const fixtureHash = "argon2id:m=19456,t=2,p=1:bYajc4i8mukZFuffEpe0Vg:kTMwL1OPgOMFqshmyL7YW0QRMIWS_iIFY9IS0BwqhzE"
const fixturePassword = "Vitae local test only – 書"

func standaloneAPI(t *testing.T) *testAPI {
	return standaloneWithFiles(t, "", "")
}

func standaloneWithFiles(t *testing.T, dir, archive string) *testAPI {
	t.Helper()
	db := storetest.NewStandalone(t)
	env := map[string]string{
		"DOSSIER_GO_FLUTTER_DIR": dir, "DOSSIER_GO_SOURCE_ARCHIVE": archive,
		"DATABASE_URL": db.DatabaseURL(), "DOSSIER_SECRET": testSecret, "DOSSIER_PASSWORD": fixtureHash,
		"DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_TLS_CERT": "test.crt", "DOSSIER_GO_TLS_KEY": "test.key",
		"DOSSIER_GO_WORKSPACE_APPLICATIONS": "true", "DOSSIER_GO_ACTIVITY": "true",
	}
	cfg, err := config.Parse(func(name string) string { return env[name] })
	if err != nil {
		t.Fatal(err)
	}
	a, err := auth.New(testSecret, fixtureHash)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(db.Store, a, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return db.Now }
	return &testAPI{database: db, server: s, auth: a}
}

func TestStandaloneEmptyAssetPreventsWorkerStartup(t *testing.T) {
	e := standaloneAPI(t)
	cfg := e.server.config
	cfg.FlutterDir = t.TempDir()
	for _, name := range []string{"index.html", "flutter_bootstrap.js", "main.dart.js"} {
		if err := os.WriteFile(filepath.Join(cfg.FlutterDir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	started := false
	_, err := New(e.database.Store, e.auth, cfg, nil, func(*Server) error { started = true; return nil })
	if err == nil || started {
		t.Fatalf("empty assets allowed startup: %v, started=%t", err, started)
	}
}

func TestStandalonePartialWorkerStartup(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database.Store
	command := storetest.SeedMobileScoreInto(t, e.database)
	if _, err := db.StartMobilePositionScore(t.Context(), command, e.database.Now); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	worker, err := jobs.NewUnitWorker(db, func(context.Context, store.UnitExecution, jobs.BeforeProvider) (store.UnitAnswer, error) {
		t.Error("disabled unit queue ran")
		return store.UnitAnswer{}, store.ErrValidation
	}, 1, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Stop(context.Background())
	if err := worker.EnableMobileScoring(func(context.Context, store.MobileScoreExecution, jobs.BeforeProvider) (store.ScoreAnswer, error) {
		calls.Add(1)
		return store.ScoreAnswer{}, store.ErrValidation
	}); err != nil {
		t.Fatal(err)
	}
	client, err := jobsearch.NewFreehire("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	portal, err := jobs.NewPortalWorker(db, client)
	if err != nil {
		t.Fatal(err)
	}
	defer portal.Stop(context.Background())
	_, release, err := db.AcquireWorkerLease(t.Context(), "portal")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cfg := e.server.config
	cfg.Positions, cfg.PositionScore, cfg.GoScoreWorker = true, true, true
	cfg.PositionSearch, cfg.GoPortalWorker = true, true
	cfg.NotificationDelivery = true
	cfg.NotificationTargets = map[string]bool{"NTFY=https://127.0.0.1:1": true}
	_, err = New(db, e.auth, cfg, nil, WithNotificationDelivery(t.Context()), WithUnitWorker(t.Context(), worker), WithPortalWorker(t.Context(), portal))
	if err == nil || !strings.Contains(err.Error(), "portal worker lease") {
		t.Fatalf("expected portal lease conflict: %v", err)
	}
	if worker.Running() || portal.Running() {
		t.Fatal("worker still active after failed API startup")
	}
	_, releaseNotifications, err := db.AcquireWorkerLease(t.Context(), "notification")
	if err != nil {
		t.Fatal("notification lease not released", err)
	}
	releaseNotifications()
	_, unlock, err := db.AcquireWorkerLease(t.Context(), "ai")
	if err != nil {
		t.Fatal("AI lease not released", err)
	}
	unlock()
	queued, err := db.QueuedMobileScoreIDs(t.Context(), 1)
	if err != nil || len(queued) != 1 || calls.Load() != 0 {
		t.Fatalf("queued=%v calls=%d err=%v", queued, calls.Load(), err)
	}
}

func TestStandaloneWeb(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"index.html", "flutter_bootstrap.js", "main.dart.js", "private.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var source bytes.Buffer
	z := zip.NewWriter(&source)
	for _, name := range []string{"NOTICE.md", "LICENSE"} {
		file, err := z.Create("vitae/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(file, name+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "vitae-source.zip")
	if err := os.WriteFile(archive, source.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	e := standaloneWithFiles(t, dir, archive)
	if r := e.request(t, "GET", "/vitae-license.txt", nil, nil); r.Code != 200 || r.Body.String() != "NOTICE.md\n\nLICENSE\n" || r.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("missing public notice and license: %d", r.Code)
	}
	if r := e.request(t, "GET", "/login", nil, nil); !strings.Contains(r.Body.String(), `href="/vitae-license.txt"`) {
		t.Fatal("missing license link")
	}
	if r := e.request(t, "GET", "/vitae-source.zip", nil, nil); !bytes.Equal(r.Body.Bytes(), source.Bytes()) {
		t.Fatal("source archive mismatch")
	}
	for path, want := range map[string]int{"/": 303, "/index.html": 303, "/private.txt": 404, "/vitae-source.zip": 200, "/assets/": 404, "/main.dart.js": 200, "/api/browser/v1/session": 401} {
		if got := e.request(t, "GET", path, nil, nil); got.Code != want {
			t.Fatalf("%s: %d", path, got.Code)
		}
	}
	login := func() map[string]string {
		r := form(t, e, "/login", localOrigin, "", url.Values{"password": {fixturePassword}})
		h := map[string]string{"Origin": localOrigin}
		for _, c := range r.Result().Cookies() {
			if c.Name == auth.SessionCookieName() {
				h["Cookie"] = c.Name + "=" + c.Value
			}
		}
		if e.request(t, "GET", "/", nil, h).Code != 200 {
			t.Fatal("browser entry denied")
		}
		scope := e.request(t, "GET", "/api/browser/v1/session", nil, h)
		if scope.Code != 200 {
			t.Fatalf("bootstrap %d", scope.Code)
		}
		h[webScopeHeader] = decodeBody[map[string]string](t, scope)["id"]
		return h
	}
	first, second := login(), login()
	raw := e.pairDevice(t)
	const tokens = "/api/browser/v1/tokens"
	if e.request(t, "GET", tokens, nil, bearer(raw)).Code != 403 {
		t.Fatal("device accessed token administration")
	}
	listed := e.request(t, "GET", tokens, nil, first)
	if listed.Code != 200 || strings.Contains(listed.Body.String(), raw) || strings.Contains(listed.Body.String(), auth.HashToken(raw)) || strings.Contains(listed.Body.String(), e.auth.Fingerprint()) {
		t.Fatal("unsafe token projection")
	}
	items := decodeBody[struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}](t, listed).Items
	if len(items) != 1 || items[0].ID == "" {
		t.Fatal("missing paired device")
	}
	revoke := tokens + "/" + items[0].ID
	if e.request(t, "DELETE", revoke, nil, bearer(raw)).Code != 403 || e.request(t, "GET", "/api/mobile/v1/session", nil, bearer(raw)).Code != 200 {
		t.Fatal("device could administer tokens")
	}
	if e.request(t, "DELETE", revoke, nil, first).Code != 204 || e.request(t, "GET", "/api/mobile/v1/session", nil, bearer(raw)).Code != 401 {
		t.Fatal("remote revocation failed")
	}
	path := "/api/mobile/v1/applications"
	for _, invalid := range []map[string]string{
		{"Cookie": first["Cookie"]},
		{webScopeHeader: first[webScopeHeader]},
		{"Cookie": second["Cookie"], webScopeHeader: first[webScopeHeader]},
		{"Cookie": e.browserCookie(t), webScopeHeader: first[webScopeHeader]},
	} {
		if r := e.request(t, "GET", "/api/mobile/v1/profiles", nil, invalid); r.Code != 401 {
			t.Fatalf("invalid scope %d", r.Code)
		}
	}
	body := map[string]string{"company": "Acme", "role": "Designer", "posting": "A designer for our team", "status": "DRAFT", "profileId": "profile-1"}
	first["Idempotency-Key"] = "web-0123456789abcdef"
	for _, origin := range []string{"", "https://other.example"} {
		first["Origin"] = origin
		if r := e.request(t, "POST", path, body, first); r.Code != 403 {
			t.Fatalf("foreign write: %d", r.Code)
		}
	}
	first["Origin"] = localOrigin
	created := e.request(t, "POST", path, body, first)
	if created.Code != 201 {
		t.Fatalf("browser create: %d %s", created.Code, created.Body)
	}
	if r := e.request(t, "POST", path, body, first); r.Code != 200 || r.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal("web replay failed")
	}
	e.server.config.GoDocumentWrites = true
	e.database.SeedDocuments()
	_, _, edit := resumeState(t, e)
	edit["change"] = map[string]string{"operation": "edit", "unitId": "summary", "expected": "Current summary", "text": "Browser edit"}
	first["Idempotency-Key"] = "browser-document-edit"
	second["Idempotency-Key"] = first["Idempotency-Key"]
	if r := e.request(t, "POST", resumeChanges, edit, first); r.Code != 200 {
		t.Fatalf("browser document edit: %d", r.Code)
	}
	if r := e.request(t, "POST", resumeChanges, edit, first); r.Code != 200 || r.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal("lost browser edit reply")
	}
	if r := e.request(t, "POST", resumeChanges, edit, second); r.Code != 409 {
		t.Fatal("another session reused the receipt")
	}
	enableStandaloneDecisions(e)
	decisionPath, decision := pendingDecision(e.database, "profile-1", "browser-review", "approve")
	first["Idempotency-Key"] = "browser-agent-decision"
	second["Idempotency-Key"] = first["Idempotency-Key"]
	for i := range 2 {
		if r := e.request(t, "POST", decisionPath, decision, first); r.Code != 204 || (r.Header().Get("Idempotency-Replayed") == "true") != (i == 1) {
			t.Fatalf("browser approval attempt %d: %d", i, r.Code)
		}
	}
	if r := e.request(t, "POST", decisionPath, decision, second); r.Code != 409 {
		t.Fatal("another session replayed approval")
	}
	e.server.config.GmailRead = true
	e.server.config.InboxManage = true
	const inbox = "/api/mobile/v1/inbox?profileId=profile-1"
	const mail = "/api/mobile/v1/inbox/messages?profileId=profile-1"
	e.database.Exec(`INSERT INTO "EmailMessage" (id,"gmailId","threadId",direction,subject,body,"sentAt") VALUES ('shared-mail','test-browser','test-thread','INCOMING','Test','Private fixture',?)`, decisionStamp)
	page := e.request(t, "GET", mail+"&view=unlinked", nil, first)
	itemsMail := decodeBody[struct{ Items []struct{ Revision string } }](t, page).Items
	if page.Code != 200 || len(itemsMail) != 1 || e.request(t, "GET", inbox, nil, first).Code != 200 {
		t.Fatal("browser could not read saved mail")
	}
	dismiss := map[string]string{"id": "shared-mail", "revision": itemsMail[0].Revision, "action": "DISMISS"}
	first["Idempotency-Key"] = "browser-mail-dismiss"
	second["Idempotency-Key"] = first["Idempotency-Key"]
	first["Origin"] = "https://other.example"
	if e.request(t, "POST", mail, dismiss, first).Code != 403 {
		t.Fatal("foreign dismissal accepted")
	}
	first["Origin"] = localOrigin
	for i := range 2 {
		if r := e.request(t, "POST", mail, dismiss, first); r.Code != 204 || (r.Header().Get("Idempotency-Replayed") == "true") != (i == 1) {
			t.Fatalf("dismissal attempt %d: %d", i, r.Code)
		}
	}
	if r := e.request(t, "POST", mail, dismiss, second); r.Code != 409 {
		t.Fatal("another session replayed shared mail dismissal")
	}
	e.server.config.GmailDrafts = true
	e.server.config.GmailStatus = true
	e.server.config.Positions, e.server.config.PositionStatus = true, true
	e.server.config.RegenerationStatus = true
	e.server.config.DocumentAIStatus = true
	e.server.config.DocumentAILookup = true
	e.server.config.PDFStyles = true
	caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, first)).Capabilities
	if !caps["pdf.styles"] || caps["pdf.export"] || e.request(t, "GET", styleEndpoint, nil, first).Code != 200 {
		t.Fatal("incorrect web style capability")
	}
	if caps["gmail.status"] || caps["positions.status"] || caps["documents.regenerationStatus"] || caps["documents.aiStatus"] || caps["documents.aiLookup"] {
		t.Fatal("native receipt checks advertised to browser")
	}
	if r := e.request(t, "GET", "/api/mobile/v1/applications/app-sent/documents/RESUME/ai?profileId=profile-1", nil, first); r.Code != 404 {
		t.Fatalf("browser document receipt lookup: %d", r.Code)
	}
	if r := e.request(t, "GET", "/api/mobile/v1/applications/app-sent/documents/RESUME/ai/job?profileId=profile-1", nil, first); r.Code != 404 {
		t.Fatalf("browser document job check: %d", r.Code)
	}
	if r := e.request(t, "GET", "/api/mobile/v1/applications/app-sent/documents/RESUME/regenerations/job?profileId=profile-1&unitId=summary", nil, first); r.Code != 404 {
		t.Fatalf("browser rewrite check: %d", r.Code)
	}
	for _, path := range []string{scoreEndpoint, searchEndpoint} {
		if r := e.request(t, "GET", path+"profile-1", nil, first); r.Code != 404 {
			t.Fatalf("browser job check: %d", r.Code)
		}
	}
	for _, kind := range []string{"reply", "delivery"} {
		target := "/api/mobile/v1/applications/app-sent/gmail/" + kind + "/" + auth.HashToken("fixture") + "?profileId=profile-1"
		if r := e.request(t, "GET", target, nil, first); r.Code != 404 {
			t.Fatalf("browser receipt check: %d", r.Code)
		}
	}
	e.database.Exec(`INSERT INTO "EmailMessage" (id,"gmailId","threadId","applicationId",direction,"sentAt")
		VALUES ('browser-draft','browser-gmail','browser-thread','app-sent','INCOMING',?)`, decisionStamp)
	reply := map[string]string{"emailId": "browser-draft", "revision": auth.HashToken(""), "body": "Browser reply"}
	if e.request(t, "POST", localReplyPath, reply, first).Code != 200 || e.request(t, "POST", localReplyPath, reply, second).Code != 409 {
		t.Fatal("stale browser reply edit")
	}
	if saved := decodeBody[openedReply](t, e.request(t, "GET", localReplyPath, nil, second)); saved.Draft == nil || saved.Draft.Body != "Browser reply" {
		t.Fatal("missing browser reply")
	}
	e.server.config.PDFRead, e.server.config.BasePDF = true, true
	if err := WithPDFHTMLRenderer(func(context.Context, []byte) ([]byte, error) {
		return []byte("%PDF-1.7\n/Type /Page\n%%EOF"), nil
	})(e.server); err != nil {
		t.Fatal(err)
	}
	const baseResume = "/api/mobile/v1/profile/resume.pdf?profileId=profile-1"
	if e.request(t, "GET", baseResume, nil, first).Code != 200 {
		t.Fatal("browser could not download base résumé")
	}
	archiveSession := login()
	e.server.config.PDFArchive = true
	e.database.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-invalid'`)
	revoked := false
	if err := WithPDFHTMLRenderer(func(context.Context, []byte) ([]byte, error) {
		if r := e.request(t, "DELETE", "/api/mobile/v1/session", nil, archiveSession); r.Code != 204 {
			t.Fatalf("logout during archive: %d", r.Code)
		}
		revoked = true
		return []byte(pdfFixture), nil
	})(e.server); err != nil {
		t.Fatal(err)
	}
	const batch = "/api/mobile/v1/profile/documents.zip?profileId=profile-1"
	if r := e.request(t, "GET", batch, nil, archiveSession); !revoked || r.Code != 401 || r.Header().Get("Content-Disposition") != "" || bytes.Contains(r.Body.Bytes(), []byte("PK")) {
		t.Fatalf("logout during archive: revoked=%v status=%d", revoked, r.Code)
	}
	logoutDuringPDF(t, e, first)
	if e.request(t, "GET", baseResume, nil, first).Code != 401 {
		t.Fatal("revoked browser downloaded base résumé")
	}
	if e.request(t, "GET", "/api/browser/v1/session", nil, first).Code != 401 || e.request(t, "POST", path, body, first).Code != 401 {
		t.Fatal("revoked cookie accepted")
	}
	if e.request(t, "GET", inbox, nil, first).Code != 401 || e.request(t, "POST", mail, dismiss, first).Code != 401 {
		t.Fatal("revoked browser accessed saved mail")
	}
	if e.request(t, "GET", styleEndpoint, nil, first).Code != 401 {
		t.Fatal("revoked browser accessed theme names")
	}
	if e.request(t, "GET", localReplyPath, nil, first).Code != 401 || e.request(t, "POST", localReplyPath, reply, first).Code != 401 {
		t.Fatal("revoked browser accessed reply draft")
	}
	first["Idempotency-Key"] = "browser-agent-decision"
	if e.request(t, "POST", decisionPath, decision, first).Code != 401 {
		t.Fatal("revoked browser replayed approval")
	}
	first["Idempotency-Key"] = "browser-document-edit"
	if e.request(t, "POST", resumeChanges, edit, first).Code != 401 {
		t.Fatal("revoked browser replayed an edit")
	}
	if e.request(t, "GET", "/api/mobile/v1/profiles", nil, second).Code != 200 {
		t.Fatal("unrelated browser revoked")
	}
	e.database.Now = e.database.Now.Add(24 * time.Hour)
	if e.request(t, "GET", "/api/mobile/v1/profiles", nil, second).Code != 401 {
		t.Fatal("expired cookie accepted")
	}
}

func TestStandaloneFlutterHTTPS(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_STANDALONE_WEB") != "1" {
		t.Skip("requires the live Flutter web build and Playwright Chromium")
	}
	root := filepath.Join("..", "..", "..")
	e := standaloneWithFiles(t, filepath.Join(root, "mobile", "build", "web"), "")
	e.server.config.WritingGuidance = true
	e.server.config.NotificationPreferences = true
	e.server.config.NotificationChannels = true
	var testCalls atomic.Int32
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testCalls.Add(1)
		var msg notification.Message
		if r.Method != "POST" || r.URL.Path != "/events" || r.Header.Get("X-Dossier-Signature") == "" || r.Header.Get("Authorization") != "" ||
			json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&msg) != nil || msg.Event != "test" || !reflect.DeepEqual(msg.Data, map[string]any{"test": true}) || !strings.Contains(msg.Text, "Renamed channel") {
			t.Error("unexpected webhook sample")
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer receiver.Close()
	roots := x509.NewCertPool()
	roots.AddCert(receiver.Certificate())
	e.server.sendNotification = (&notification.Sender{TLSConfig: &tls.Config{RootCAs: roots}}).Send
	e.server.config.NotificationTests = true
	e.server.config.NotificationTargets = map[string]bool{"WEBHOOK=" + receiver.URL: true}
	e.server.config.NotificationLog = true
	e.server.config.WebhookKeys = true
	e.database.Exec(`INSERT INTO "NotificationChannel"(id,name,type,config,"failuresInARow","pausedAt","updatedAt") VALUES ('web-notifications','Fixture alerts','WEBHOOK','{}',10,?,?)`, decisionStamp, decisionStamp)
	e.database.Exec(`INSERT INTO "NotificationDelivery"(id,"channelId",event,message,status,attempts,"updatedAt") VALUES ('web-delivery','web-notifications','test','{}','FAILED',4,?)`, decisionStamp)
	e.server.config.WritingSettings = true
	e.server.config.ResumeSettings = true
	e.server.config.ResumeSections = true
	e.server.config.ThemeLibrary = true
	e.server.config.DraftAppearance = true
	e.server.config.DraftSections = true
	e.server.config.DraftSectionAdditions = true
	e.server.config.DraftCustomSections = true
	e.server.config.DraftCustomItems = true
	e.server.config.DraftHeader = true
	e.server.config.SentCopyEdits = true
	e.server.config.SentProfilePull = true
	e.server.config.SentProfileSync = true
	e.server.config.SentCustomSections, e.server.config.SentCustomItems = true, true
	e.server.config.SentEntrySkills = true
	e.server.config.SentSections = true
	e.server.config.DraftEntryDetails = true
	e.server.config.DraftEntrySkills, e.server.config.DraftProfileSync = true, true
	e.server.config.DraftEntries, e.server.config.DraftProfilePush, e.server.config.DraftProfilePull = true, true, true
	e.database.Exec(`INSERT INTO "Project"(id,"profileId",name,bullets,"updatedAt") VALUES ('web-sync','profile-1','Open studio','Built tools',?)`, decisionStamp)
	e.database.Exec(`INSERT INTO "Project"(id,"profileId",name,bullets,"updatedAt") VALUES ('web-extra','profile-1','Workshop','Hosted events',?)`, decisionStamp)
	e.database.Exec(`INSERT INTO "Skill"(id,"profileId",name,"group",sort,"createdAt") VALUES ('web-linked','profile-1','Editing','',5,?)`, decisionStamp)
	e.database.Exec(`INSERT INTO "ProjectSkill"("projectId","skillId") VALUES ('web-sync','web-linked')`)
	e.database.Exec(`INSERT INTO "Certification" (id,"profileId",name,"onResumes","updatedAt") VALUES ('web-cert','profile-1','Accessibility Specialist',true,?)`, decisionStamp)
	e.server.config.ProfileCustomSections = true
	e.server.config.CustomSectionFormat = true
	e.server.config.GoDocumentWrites = true
	e.server.config.DraftParts = true
	e.server.config.DocumentRestore = true
	e.server.config.DocumentChat = true
	e.server.config.PostingReply = true
	e.server.config.MessageDrafts = true
	seedLocalInterview(e)
	e.database.Exec(`UPDATE "Application" SET "messageDraft"=? WHERE id='app-sent'`, savedMessageJSON)
	seedCustomSections(t, e)
	e.database.Exec(`INSERT INTO "Application" (id,"profileId",title,company,role,status,"createdAt","updatedAt")
		VALUES ('web-style','profile-1','Designer','Paper Works','Designer','DRAFT',?,?)`, decisionStamp, decisionStamp)
	e.database.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt")
		VALUES ('web-resume','web-style','RESUME','[{"id":"summary","label":"Summary","text":"Draft proof"},{"id":"custom-entry:custom-item-original","label":"Award","text":"Previous wording"}]',?)`, decisionStamp)
	e.database.Exec(`INSERT INTO "ChatMessage" (id,"applicationId",role,text,edits,"createdAt")
		VALUES ('web-reply','web-style','AI','Changed the introduction.',`+e.database.JSONPlaceholder()+`,?)`,
		`[{"document":"RESUME","unitId":"summary","text":"Draft proof","previousText":"Earlier introduction"}]`, decisionStamp)
	e.database.Exec(`UPDATE "Application" SET sections='{"order":[]}',frozen=`+e.database.JSONPlaceholder()+` WHERE id='app-sent'`, savedRoleWithSkill())
	e.database.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt")
		VALUES ('web-export','app-sent','RESUME','[{"id":"summary","label":"Summary","text":"Local proof"},{"id":"experience:1","label":"Role","text":"Saved wording"}]',?)`, decisionStamp)
	if executable := os.Getenv("DOSSIER_TEST_CHROMIUM"); executable != "" {
		renderer, err := pdf.NewChromium(executable, 25*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if err := WithPDFHTMLRenderer(renderer.Render)(e.server); err != nil {
			t.Fatal(err)
		}
		e.server.config.PDFRead, e.server.config.BasePDF, e.server.config.PDFArchive = true, true, true
		e.server.config.PDFStyles = true
	}
	enableStandaloneDecisions(e)
	pendingDecision(e.database, "profile-1", "web-dismiss", "dismiss")
	e.server.config.GmailRead = true
	e.server.config.GmailDrafts = true
	e.server.config.InboxManage = true
	e.database.Exec(`INSERT INTO "EmailMessage" (id,"gmailId","threadId","applicationId",direction,subject,body,"sentAt")
		VALUES ('web-mail','web-gmail','web-thread','app-sent','INCOMING','Portfolio review','Saved locally',?)`, decisionStamp)
	server := httptest.NewTLSServer(e.server)
	defer server.Close()
	// Keep the journey bounded, including the archive's separate client deadline.
	budget := 130 * time.Second
	if e.server.config.PDFArchive {
		budget += 155 * time.Second
	}
	ctx, cancel := context.WithTimeout(t.Context(), budget)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join(root, "scripts", "standalone-web-test.mjs"), server.URL, receiver.URL)
	cmd.Stdin = strings.NewReader(fixturePassword)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("live Flutter browser: %v\n%s", err, output)
	} else if e.server.config.PDFArchive {
		for _, line := range strings.Split(string(output), "\n") {
			if strings.HasPrefix(line, "PDF archive response: ") {
				t.Log(line)
			}
		}
	}
	var resumed, onlyNew bool
	if testCalls.Load() != 1 {
		t.Fatal("expected one test notification", testCalls.Load())
	}
	var channelChanges int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'notificationChannels:%'`).Scan(&channelChanges); err != nil || channelChanges != 3 {
		t.Fatal("expected one channel creation, rename and deletion", channelChanges, err)
	}
	var events string
	if err := e.database.DB.QueryRow(`SELECT ("pausedAt" IS NULL AND "failuresInARow"=0),"onlyNew",events FROM "NotificationChannel" WHERE id='web-notifications'`).Scan(&resumed, &onlyNew, &events); err != nil || !resumed || onlyNew || strings.ReplaceAll(events, " ", "") != `{"agent.run.finished":false}` {
		t.Fatal("browser notification changes did not persist", err)
	}
	var guidance string
	if err := e.database.DB.QueryRow(`SELECT value FROM "Setting" WHERE "key"='guidance'`).Scan(&guidance); err != nil || guidance != "{}" {
		t.Fatal("browser did not restore the only guidance override", err)
	}
	var timeout string
	if err := e.database.DB.QueryRow(`SELECT value FROM "Setting" WHERE "key"='aiTimeoutSeconds'`).Scan(&timeout); err != nil || timeout != "37" {
		t.Fatal("browser did not save timeout", timeout, err)
	}
	var dismissed bool
	var edited bool
	var cleared bool
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Interview" WHERE id='local-round' AND "at" IS NULL AND notes='Keep this round')
		AND EXISTS(SELECT 1 FROM "Application" WHERE id='app-sent' AND "nextInterviewAt" IS NULL)
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'interviewDate:%')=1`).Scan(&cleared); err != nil || !cleared {
		t.Fatal("browser interview removal did not preserve the round", err)
	}
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Application" WHERE id='app-sent' AND CAST("messageDraft" AS TEXT) LIKE '%Checking in on the role%' AND "contactedAt" IS NULL)
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'applicationMessage:%')=1`).Scan(&edited); err != nil || !edited {
		t.Fatal("browser message was not saved once", err)
	}
	var formatted bool
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Application" WHERE id='app-sent' AND CAST(sections AS TEXT) LIKE '%"experience:1"%[]%' AND CAST(sections AS TEXT) LIKE '%ADDRESS%')`).Scan(&formatted); err != nil || !formatted {
		t.Fatal("missing saved skill override", err)
	}
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Document" WHERE id='web-export' AND CAST(units AS TEXT) LIKE '%Opening talk%' AND CAST(units AS TEXT) LIKE '%Closing talk%')
		AND NOT EXISTS(SELECT 1 FROM "CustomSection" WHERE title='Saved talks')
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'sentCustomSection:%' OR operation LIKE 'sentCustomItem:%')=2`).Scan(&formatted); err != nil || !formatted {
		t.Fatal("private sent items or receipts", err)
	}
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Document" WHERE id='web-export' AND CAST(units AS TEXT) LIKE '%Built tools%')
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'sentProfileSync:%')=1`).Scan(&formatted); err != nil || !formatted {
		t.Fatal("sent sync addition or receipt", err)
	}
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Document" WHERE id='web-export' AND CAST(units AS TEXT) LIKE '%Hosted events%' AND CAST(units AS TEXT) LIKE '%Local proof%') AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'sentProfilePull:%')=1`).Scan(&formatted); err != nil || !formatted {
		t.Fatal("sent profile import", err)
	}
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Application" WHERE id='app-sent' AND CAST(frozen AS TEXT) LIKE '%Web correction%' AND CAST(frozen AS TEXT) LIKE '%Stored theme%' AND CAST(frozen AS TEXT) LIKE '%LETTER%') AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'sentHeader:%')=1`).Scan(&formatted); err != nil || !formatted {
		t.Fatal("sent header or frozen settings", err)
	}
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Document" WHERE id='web-resume' AND CAST(units AS TEXT) LIKE '%custom-inline:custom-section-original%')
		AND (SELECT COUNT(*) FROM "DocumentVersion" WHERE "documentId"='web-resume')=19
		AND EXISTS(SELECT 1 FROM "DocumentVersion" WHERE "documentId"='web-resume' AND CAST(state AS TEXT) LIKE '%Private studio%' AND CAST(state AS TEXT) LIKE '%project:web-sync%' AND CAST(units AS TEXT) LIKE '%Private studio project%')
		AND EXISTS(SELECT 1 FROM "Document" WHERE id='web-resume' AND CAST(units AS TEXT) LIKE '%Hosted events%')
		AND EXISTS(SELECT 1 FROM "Application" WHERE id='web-style' AND CAST(frozen AS TEXT) LIKE '%Private studio%')
		AND EXISTS(SELECT 1 FROM "Project" WHERE id='web-sync' AND name='Open studio')
		AND EXISTS(SELECT 1 FROM "Document" WHERE id='web-resume' AND CAST(units AS TEXT) LIKE '%Private studio project%' AND CAST(units AS TEXT) LIKE '%Built tools%')
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-style' AND operation LIKE 'draftHeader:%')=2
		AND EXISTS(SELECT 1 FROM "DocumentVersion" WHERE "documentId"='web-resume' AND CAST(state AS TEXT) LIKE '%Studio designer%')
		AND NOT EXISTS(SELECT 1 FROM "Application" WHERE id='web-style' AND CAST(frozen AS TEXT) LIKE '%Studio designer%')
		AND (SELECT COUNT(*) FROM "Publication" WHERE "profileId"='profile-1' AND citation='Workshop report')=1
		AND EXISTS(SELECT 1 FROM "Document" WHERE id='web-resume' AND CAST(units AS TEXT) LIKE '%project:web-sync%')
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-style' AND operation LIKE 'draftCustomItem:%')=1
		AND EXISTS(SELECT 1 FROM "Document" WHERE id='web-resume' AND CAST(units AS TEXT) LIKE '%Second workshop%')
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-style' AND operation LIKE 'draftCustomSection:%')=1
		AND EXISTS(SELECT 1 FROM "Application" WHERE id='web-style' AND CAST(frozen AS TEXT) LIKE '%Draft workshop%')
		AND (SELECT COUNT(*)=1 AND MAX(i.title)='Second workshop' FROM "CustomSection" s JOIN "CustomItem" i ON s.id=i."sectionId" WHERE s.title='Local talks' AND s."profileId"='profile-1')
		AND EXISTS(SELECT 1 FROM "Document" WHERE id='web-resume' AND CAST(units AS TEXT) LIKE '%Accessibility Specialist%')
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-style' AND operation LIKE 'draftSectionAddition:%')=1
		AND EXISTS(SELECT 1 FROM "ChatMessage" WHERE id='web-reply' AND undone=true)
		AND (SELECT COUNT(*) FROM "ChatMessage" WHERE "applicationId"='web-style' AND role='AI' AND text LIKE 'I can change the resume%')=1
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-style' AND operation LIKE 'undoMessage:%')=1
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-style' AND operation LIKE 'document-restore:%')=2
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-resume' AND operation LIKE 'document-change:%')=2
		AND EXISTS(SELECT 1 FROM "Document" WHERE id='web-resume' AND trimmed IS NULL AND CAST(units AS TEXT) LIKE '%Earlier introduction%')
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'customFormat:%')=1`).Scan(&formatted); err != nil || !formatted {
		t.Fatal("browser document changes and two restores did not commit once each with history", err)
	}
	var styled bool
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Document" WHERE id='web-resume' AND "themeId"='classic')
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-style' AND operation LIKE 'draftAppearance:%')=1`).Scan(&styled); err != nil || !styled {
		t.Fatal("browser appearance was not saved exactly once", err)
	}
	var savedSettings string
	var layout string
	if err := e.database.DB.QueryRow(`SELECT CAST(sections AS TEXT) FROM "Application" WHERE id='web-style'
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-style' AND operation LIKE 'draftSections:%')=2
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-style' AND operation LIKE 'draftEntrySkills:%')=1
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-style' AND operation LIKE 'draftProfileSync:%')=1`).Scan(&layout); err != nil {
		t.Fatal("browser layout, reset, skills and sync must each commit once", err)
	}
	var savedLayout struct {
		SkillsOf map[string][]string `json:"skillsOf"`
		Links    string              `json:"links"`
	}
	if json.Unmarshal([]byte(layout), &savedLayout) != nil || savedLayout.Links != "ADDRESS" || savedLayout.SkillsOf["project:web-sync"] != nil {
		t.Fatal("expected inherited addresses and restored skill order", layout)
	}
	if err := e.database.DB.QueryRow(`SELECT settings FROM "Profile" WHERE id='profile-1'`).Scan(&savedSettings); err != nil || !strings.Contains(savedSettings, "fitBaseResume") || !strings.Contains(savedSettings, "ADDRESS") {
		t.Fatal("browser résumé change missing", err)
	}
	var copied bool
	if err := e.database.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM "Theme" WHERE "builtIn"=false AND name='Editorial copy')=2
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'themeLibrary:%')=2`).Scan(&copied); err != nil || !copied {
		t.Fatal("theme copy and import did not each commit once", err)
	}
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "AgentCandidate" WHERE id='web-dismiss' AND status='DISMISSED')
		AND NOT EXISTS(SELECT 1 FROM "Application" WHERE id='web-dismiss')
		AND NOT EXISTS(SELECT 1 FROM "Document" WHERE "applicationId"='web-dismiss')
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='web-dismiss' AND operation LIKE 'agent-review:%')=1`).Scan(&dismissed); err != nil || !dismissed {
		t.Fatal("browser dismissal did not commit exactly once", err)
	}
	var handled bool
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "EmailMessage" WHERE id='web-mail' AND "handledAt" IS NOT NULL AND body='Saved locally' AND "replyDraft"='Wednesday works.')
		AND NOT EXISTS(SELECT 1 FROM "EmailMessage" WHERE direction='OUTGOING')
		AND NOT EXISTS(SELECT 1 FROM "GmailReplyDelivery")
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'inbox:%')=1`).Scan(&handled); err != nil || !handled {
		t.Fatal("browser mail handling did not commit exactly once", err)
	}
}

const localOrigin = "https://dossier.example"

func form(t *testing.T, e *testAPI, path, origin, cookies string, values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	return e.request(t, "POST", path, values.Encode(), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded", "Origin": origin, "Cookie": cookies,
	})
}

func TestStandaloneBrowserSessionProbe(t *testing.T) {
	const probe = "/api/session"
	if r := newTestAPI(t).request(t, "GET", probe, nil, nil); r.Code != 404 {
		t.Fatal("probe enabled outside standalone", r.Code)
	}
	e := standaloneAPI(t)
	check := func(headers map[string]string, want int) {
		t.Helper()
		r := e.request(t, "GET", probe, nil, headers)
		if r.Code != want || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") || len(r.Result().Cookies()) != 0 {
			t.Fatal("session probe", r.Code, want)
		}
		if want == 200 {
			data := decodeBody[map[string]bool](t, r)
			if len(data) != 1 || !data["signedIn"] {
				t.Fatal("unexpected browser session projection")
			}
		}
	}
	check(nil, 401)
	check(bearer(e.issueToken(t, false)), 403)
	check(map[string]string{"Cookie": e.browserCookie(t)}, 401)
	r := form(t, e, "/login", localOrigin, "", url.Values{"password": {fixturePassword}})
	var cookie string
	for _, c := range r.Result().Cookies() {
		if c.Name == auth.SessionCookieName() {
			cookie = c.Name + "=" + c.Value
		}
	}
	if cookie == "" {
		t.Fatal("no web session")
	}
	h := map[string]string{"Cookie": cookie}
	check(h, 200)
	check(map[string]string{"Cookie": cookie, "Origin": "https://other.example"}, 403)
	check(map[string]string{"Cookie": cookie, "Sec-Fetch-Site": "cross-site"}, 403)
	check(map[string]string{"Cookie": cookie, "Authorization": "Bearer invalid"}, 403)
	if r := e.request(t, "GET", "http://dossier.example"+probe, nil, h); r.Code != 400 {
		t.Fatal("plaintext session probe", r.Code)
	}
	if r := form(t, e, "/logout", localOrigin, cookie, nil); r.Code != 303 {
		t.Fatal("logout", r.Code)
	}
	check(h, 401)
}

func TestStandaloneHealthProjection(t *testing.T) {
	e := standaloneAPI(t)
	check := func(code int, status, db string) {
		t.Helper()
		r := e.request(t, "GET", "http://dossier.example/api/health", nil, nil)
		data := decodeBody[map[string]string](t, r)
		if r.Code != code || len(data) != 3 || data["status"] != status || data["db"] != db || data["version"] != e.server.config.Version || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("health response", r.Code)
		}
	}
	check(200, "ok", "ok")
	if err := e.database.Store.Close(); err != nil {
		t.Fatal(err)
	}
	check(503, "unavailable", "unreachable")
}

func TestStandalonePairing(t *testing.T) {
	e := standaloneAPI(t)
	p := e.createPairing(t)
	path := "/pair?id=" + p.ID
	page := e.request(t, "GET", path, nil, nil)
	if page.Code != 200 || !strings.Contains(page.Body.String(), `action="/login"`) || strings.Contains(page.Body.String(), p.Secret) {
		t.Fatalf("expected standalone sign-in page: %d", page.Code)
	}
	login := url.Values{"id": {p.ID}, "password": {fixturePassword}, "remember": {"on"}}
	if r := form(t, e, "/login", "https://other.example", "", login); r.Code != 403 {
		t.Fatalf("foreign login: %d", r.Code)
	}
	if r := form(t, e, "/pair", localOrigin, "", url.Values{"id": {p.ID}, "code": {p.Code}}); r.Code != 401 {
		t.Fatalf("unsigned approval: %d", r.Code)
	}
	r := form(t, e, "/login", localOrigin, "", login)
	if r.Code != 303 || r.Header().Get("Location") != path {
		t.Fatalf("login: %d", r.Code)
	}
	var session, browser string
	for _, c := range r.Result().Cookies() {
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" {
			t.Fatal("insecure cookie")
		}
		switch c.Name {
		case auth.SessionCookieName():
			claims, ok := e.auth.DecodeSession(c.Value, e.database.Now)
			if !ok || !claims.Persistent || c.MaxAge != 30*86400 || !claims.ExpiresAt.Equal(e.database.Now.Add(30*24*time.Hour)) {
				t.Fatal("persistent session")
			}
			session = c.Name + "=" + c.Value
		case "dossier_browser":
			browser = c.Name + "=" + c.Value
		}
	}
	if session == "" || browser == "" {
		t.Fatal("missing session or browser cookie")
	}
	page = e.request(t, "GET", path, nil, map[string]string{"Cookie": session})
	if page.Code != 200 || !strings.Contains(page.Body.String(), `name="code"`) {
		t.Fatal("approval prompt missing")
	}
	approve := url.Values{"id": {p.ID}, "code": {p.Code}}
	if r := form(t, e, "/pair", "https://other.example", session, approve); r.Code != 403 {
		t.Fatal("foreign approval")
	}
	if r := form(t, e, "/pair", localOrigin, browser, approve); r.Code != 401 {
		t.Fatal("browser identity authenticated a request")
	}
	if r := form(t, e, "/pair", localOrigin, session, approve); r.Code != 200 || !strings.Contains(r.Body.String(), "Approved") {
		t.Fatalf("approval: %d", r.Code)
	}
	exchange := func() *httptest.ResponseRecorder {
		return e.request(t, "POST", "/api/mobile/v1/pairings/"+p.ID+"/exchange", exchangeRequest{Secret: p.Secret}, nil)
	}
	token := decodeBody[exchangeResponse](t, exchange()).Token
	if token == "" || exchange().Code != 409 {
		t.Fatal("single-use exchange failed")
	}
	headers := bearer(token)
	if r := e.request(t, "GET", "/api/mobile/v1/profiles", nil, headers); r.Code != 200 {
		t.Fatal("sync failed")
	}
	if r := form(t, e, "/logout", localOrigin, session, nil); r.Code != 303 || len(r.Result().Cookies()) != 1 || r.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatal("sign out failed")
	}
	if e.request(t, "DELETE", "/api/mobile/v1/session", nil, headers).Code != 204 || e.request(t, "GET", "/api/mobile/v1/session", nil, headers).Code != 401 {
		t.Fatal("device revocation failed")
	}
}

func TestStandaloneBoundaries(t *testing.T) {
	if r := newTestAPI(t).request(t, "GET", "/pair", nil, nil); r.Code != 404 {
		t.Fatal("page enabled by default")
	}
	e := standaloneAPI(t)
	for _, path := range []string{"/pair", "/login", "/api/mobile/v1/session"} {
		if r := e.request(t, "GET", "http://dossier.example"+path, nil, map[string]string{"X-Forwarded-Proto": "https"}); r.Code != 400 {
			t.Fatalf("plaintext %s: %d", path, r.Code)
		}
	}
	for _, v := range []url.Values{
		{"password": {fixturePassword, fixturePassword}},
		{"password": {fixturePassword}, "id": {"invalid"}},
		{"password": {strings.Repeat("a", 20000)}},
	} {
		if r := form(t, e, "/login", localOrigin, "", v); r.Code != 400 || len(r.Result().Cookies()) > 0 {
			t.Fatal("invalid form accepted")
		}
	}
	for range 5 {
		r := form(t, e, "/login", localOrigin, "", url.Values{"password": {"incorrect"}})
		if r.Code != 401 || len(r.Result().Cookies()) > 0 {
			t.Fatalf("wrong password: %d", r.Code)
		}
	}
	r := form(t, e, "/login", localOrigin, "", url.Values{"password": {fixturePassword}})
	if r.Code != 429 || r.Header().Get("Retry-After") != "30" {
		t.Fatalf("login limit: %d", r.Code)
	}
	e.database.Now = e.database.Now.Add(30 * time.Second)
	r = form(t, e, "/login", localOrigin, "", url.Values{"password": {fixturePassword}})
	if r.Code != 303 {
		t.Fatalf("sign-in after block: %d", r.Code)
	}
	var known string
	for _, c := range r.Result().Cookies() {
		if c.Name == "dossier_browser" {
			known = c.Name + "=" + c.Value
		}
		if c.Name == auth.SessionCookieName() && c.MaxAge != 0 {
			t.Fatal("unexpected persistent cookie")
		}
	}
	e.database.Exec(`UPDATE "LoginThrottle" SET failures=30,"blockedUntil"=? WHERE key='*'`, e.database.Now.Add(time.Minute).Format(time.RFC3339Nano))
	if form(t, e, "/login", localOrigin, "", url.Values{"password": {fixturePassword}}).Code != 429 {
		t.Fatal("global block ignored")
	}
	if form(t, e, "/login", localOrigin, known, url.Values{"password": {fixturePassword}}).Code != 303 {
		t.Fatal("known browser blocked globally")
	}
}

func TestStandaloneLoginReservations(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	type result struct {
		wait time.Duration
		err  error
	}
	results := make(chan result, 10)
	for range 10 {
		go func() {
			wait, _, err := db.Store.BeginLogin(t.Context(), "192.0.2.1", "", db.Now)
			results <- result{wait, err}
		}()
	}
	count := 0
	for range 10 {
		r := <-results
		if r.err != nil {
			t.Error(r.err)
		} else if r.wait == 0 {
			count++
		} else if r.wait != 30*time.Second {
			t.Error("unexpected delay", r.wait)
		}
	}
	if count != 5 {
		t.Fatalf("admitted %d concurrent sign-ins", count)
	}
	if err := db.Store.CheckStandaloneSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	// A trusted browser still has a separate limit when its IP changes.
	for i := range 6 {
		wait, _, err := db.Store.BeginLogin(t.Context(), "192.0.2."+strconv.Itoa(10+i), "known", db.Now)
		if err != nil || (wait > 0) != (i == 5) {
			t.Fatalf("browser reservation %d: %s, %v", i, wait, err)
		}
	}
}
