//go:build integration

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestRegenerationFullStackHTTPSAndStartup(t *testing.T) {
	runFullstackJourney(t, "restart")
}

func TestWriterRollbackHTTPS(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_PREVIOUS_NEXT_ROOT") == "" {
		t.Skip("requires a separately built previous Next checkout")
	}
	runFullstackJourney(t, "rollback")
}

func TestDocumentChangeFullStackHTTPS(t *testing.T) {
	runFullstackJourney(t, "documents")
}

func TestAgentDecisionHandoffHTTPS(t *testing.T) {
	runFullstackJourney(t, "agent-decisions")
}

func TestSavedMailHandoffHTTPS(t *testing.T) {
	runFullstackJourney(t, "saved-mail")
}

func TestDocumentAIFullStackHTTPS(t *testing.T) {
	runFullstackJourney(t, "ai")
}

func TestDocumentAIRestartHTTPS(t *testing.T) {
	runFullstackJourney(t, "ai-restart")
}

func TestApplicationReadFullStackHTTPS(t *testing.T) {
	runFullstackJourney(t, "reads")
}

func TestRegenerationFullStackProvider(t *testing.T) {
	for _, scenario := range []string{"timeout", "unavailable", "disconnect", "correction"} {
		t.Run(scenario, func(t *testing.T) { runFullstackJourney(t, scenario) })
	}
}

func runFullstackJourney(t *testing.T, scenario string) {
	t.Helper()
	if os.Getenv("DOSSIER_TEST_NEXT_FULLSTACK") != "1" {
		t.Skip("set DOSSIER_TEST_NEXT_FULLSTACK=1 after building the Next standalone server")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("locate repository root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".next", "standalone", "server.js")); err != nil {
		t.Fatalf("build the Next standalone server before this opt-in test: %v", err)
	}
	// The standalone server needs the CSS and font assets for genuine PDF checks.
	static := filepath.Join(root, ".next", "standalone", ".next", "static")
	if _, err := os.Stat(static); os.IsNotExist(err) {
		if err := os.CopyFS(static, os.DirFS(filepath.Join(root, ".next", "static"))); err != nil {
			t.Fatal(err)
		}
	}

	rollbackRoot := root
	if scenario == "rollback" {
		scenario = "restart"
		rollbackRoot = os.Getenv("DOSSIER_TEST_PREVIOUS_NEXT_ROOT")
		if !filepath.IsAbs(rollbackRoot) {
			t.Fatal("previous checkout must be an absolute path")
		}
		buildID := func(dir string) string {
			id, err := os.ReadFile(filepath.Join(dir, ".next", "standalone", ".next", "BUILD_ID"))
			if err != nil || strings.TrimSpace(string(id)) == "" {
				t.Fatal("missing standalone Next build ID")
			}
			return strings.TrimSpace(string(id))
		}
		if buildID(root) == buildID(rollbackRoot) {
			t.Fatal("rollback requires two distinct standalone builds")
		}
	}
	database := storetest.New(t)
	requests := newRegenerationMixedHarness(t, database, seedFullstackFixture(t, database.DatabaseURL()))
	fixture := requests.ready
	providerScenario := scenario
	if scenario == "flutter" {
		providerScenario = "ai"
	}
	fakeAI := newFullstackFakeAI(t, fixture.RewrittenText, providerScenario)

	var nextTarget atomic.Value
	nextTarget.Store("")
	publicProxy := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		target := nextTarget.Load().(string)
		if target == "" {
			http.Error(writer, "upstream not ready", http.StatusServiceUnavailable)
			return
		}
		upstream, err := url.Parse(target)
		if err != nil {
			http.Error(writer, "invalid upstream", http.StatusInternalServerError)
			return
		}
		request.Header.Set("X-Forwarded-Proto", "https")
		proxy := httputil.NewSingleHostReverseProxy(upstream)
		proxy.ErrorHandler = func(writer http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(writer, "upstream unavailable", http.StatusBadGateway)
		}
		// NewSingleHostReverseProxy preserves the original Host header.
		proxy.ServeHTTP(writer, request)
	}))
	t.Cleanup(publicProxy.Close)

	goListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for the Go API: %v", err)
	}
	t.Cleanup(func() { _ = goListener.Close() })
	goURL := "http://" + goListener.Addr().String()
	nextPort := fullstackReservePort(t)
	nextURL := fmt.Sprintf("http://127.0.0.1:%d", nextPort)
	dataDir := t.TempDir()
	launchNext := func(dir string) *fullstackProcess {
		return startFullstackNext(t, dir, database.DatabaseURL(), fixture, goURL, publicProxy.URL, fakeAI, dataDir, nextPort)
	}
	next := launchNext(rollbackRoot)

	configuration, err := config.Parse(func(name string) string {
		switch name {
		case "DATABASE_URL":
			return database.DatabaseURL()
		case "DOSSIER_SECRET":
			return testSecret
		case "DOSSIER_PASSWORD":
			return testPassword
		case "DOSSIER_GO_VERSION":
			return "fullstack-test"
		case "DOSSIER_GO_AGENT_REVIEW", "DOSSIER_GO_PROFILE_BASICS", "DOSSIER_GO_PROFILE_PHOTO", "DOSSIER_GO_PROFILE_LANGUAGES":
			return "true"
		case "DOSSIER_GO_APPLICATION_DETAILS", "DOSSIER_GO_INBOX_MANAGE", "DOSSIER_GO_MATCH_SKILLS", "DOSSIER_GO_POSITION_SEARCH", "DOSSIER_GO_POSITION_SCORE", "DOSSIER_GO_GMAIL_DELIVERY", "DOSSIER_GO_AGENT_DOCUMENTS", "DOSSIER_GO_AGENT_PREPARE", "DOSSIER_GO_PROFILE_SKILLS":
			return "true"
		case "DOSSIER_GO_ACTIVITY", "DOSSIER_GO_NOTE_UNDO", "DOSSIER_GO_INTERVIEW_PREP", "DOSSIER_GO_PROFILE_EXPERIENCE", "DOSSIER_GO_EXPERIENCE_MANAGE",
			"DOSSIER_GO_PROFILE_PROJECTS", "DOSSIER_GO_PROFILE_EDUCATION",
			"DOSSIER_GO_PROFILE_CERTIFICATIONS", "DOSSIER_GO_PROFILE_PUBLICATIONS",
			"DOSSIER_GO_PROFILE_CUSTOM_SECTIONS",
			"DOSSIER_GO_PROFILE_REFERENCES",
			"DOSSIER_GO_PROFILE_ENTRY_ORDER", "DOSSIER_GO_PROFILE_ASKED_SKILLS", "DOSSIER_GO_PROFILE_TARGET",
			"DOSSIER_GO_PROFILE_DELETION", "DOSSIER_GO_INBOX_MOVE",
			"DOSSIER_GO_WORKSPACE_FACTS", "DOSSIER_GO_WORKSPACE_AGENT",
			"DOSSIER_GO_WORKSPACE_GAP", "DOSSIER_GO_WORKSPACE_POSTINGS", "DOSSIER_GO_WORKSPACE_APPLICATIONS",
			"DOSSIER_GO_WORKSPACE_STARTUPS", "DOSSIER_GO_WORKSPACE_JUMP",
			"DOSSIER_GO_POSITIONS", "DOSSIER_GO_PDF_READ", "DOSSIER_GO_GMAIL_READ", "DOSSIER_GO_CALENDAR_READ", "DOSSIER_GO_GMAIL_DRAFTS", "DOSSIER_GO_GMAIL_REPLY", "DOSSIER_GO_CALENDAR_CREATE", "DOSSIER_GO_CALENDAR_CHANGE":
			if scenario == "reads" || scenario == "flutter" ||
				(scenario == "styles" && name == "DOSSIER_GO_PDF_READ") ||
				(scenario == "position-status" && name == "DOSSIER_GO_POSITIONS") ||
				(scenario == "saved-mail" && (name == "DOSSIER_GO_GMAIL_READ" || name == "DOSSIER_GO_INBOX_MOVE" || name == "DOSSIER_GO_GMAIL_DRAFTS" || name == "DOSSIER_GO_GMAIL_REPLY")) {
				return "true"
			}
			return "false"
		case "DOSSIER_GO_PROFILE_MANAGEMENT", "DOSSIER_GO_WORKSPACE_PREFERENCES":
			if scenario == "reads" || scenario == "flutter" || rollbackRoot != root {
				return "true"
			}
			return "false"
		case "DOSSIER_GO_DOCUMENT_AI":
			if scenario == "ai" || scenario == "ai-restart" || scenario == "flutter" || scenario == "regeneration-status" {
				return "true"
			}
			return "false"
		case "DOSSIER_GO_DOCUMENT_WRITES":
			if scenario == "documents" || scenario == "flutter" {
				return "true"
			}
			return "false"
		case "DOSSIER_GO_REQUIRE_TLS", "DOSSIER_GO_TRUST_PROXY", "DOSSIER_GO_REGENERATION_ENABLED":
			return "true"
		case "DOSSIER_NEXT_INTERNAL_URL":
			return nextURL
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("parse full-stack Go configuration: %v", err)
	}
	application, err := New(database.Store, requests.authenticator, configuration, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("construct full-stack Go API: %v", err)
	}
	observations := &fullstackBridgeObservations{}
	goServer := &http.Server{Handler: observations.wrap(application), ReadHeaderTimeout: 5 * time.Second}
	serveDone := make(chan error, 1)
	go func() { serveDone <- goServer.Serve(goListener) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := goServer.Shutdown(ctx); err != nil {
			_ = goServer.Close()
		}
		if err := <-serveDone; err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve full-stack Go API: %v", err)
		}
	})
	nextTarget.Store(nextURL)

	if scenario == "agent-decisions" || scenario == "saved-mail" || scenario == "position-status" || scenario == "regeneration-status" || scenario == "styles" {
		defer next.stop(t)
		local := configuration
		local.Standalone, local.AgentDecisions, local.NextInternalURL = true, true, ""
		local.GmailStatus = scenario == "saved-mail"
		local.PositionStatus = scenario == "position-status"
		local.RegenerationStatus = scenario == "regeneration-status"
		local.DocumentAIStatus = scenario == "regeneration-status"
		local.PDFStyles = scenario == "styles"
		local.TrustProxy = false
		server, err := New(database.Store, requests.authenticator, local, application.logger)
		if err != nil {
			t.Fatal(err)
		}
		direct := httptest.NewTLSServer(server)
		defer direct.Close()
		if scenario == "styles" {
			verifyStylesHandoff(t, requests, publicProxy, direct)
		} else if scenario == "regeneration-status" {
			verifyRegenerationStatusHandoff(t, requests, publicProxy, direct)
			verifyDocumentAIStatusHandoff(t, requests, publicProxy, direct)
		} else if scenario == "position-status" {
			verifyPositionStatusHandoff(t, requests, publicProxy, direct)
		} else if scenario == "saved-mail" {
			verifySavedMailHandoff(t, requests, publicProxy, direct)
			verifyStatusHandoff(t, requests, publicProxy, direct)
		} else {
			verifyAgentDecisionHandoff(t, requests, publicProxy, direct)
		}
		if fakeAI.calls.Load() != 0 {
			t.Fatalf("%s invoked a provider", scenario)
		}
		return
	}

	if scenario == "flutter" {
		defer next.stop(t)
		runFlutterJourneys(t, root, requests, publicProxy)
		if fakeAI.calls.Load() != 1 {
			t.Fatalf("expected one local generation, got %d", fakeAI.calls.Load())
		}
		return
	}

	client := publicProxy.Client()
	client.Timeout = 25 * time.Second
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	t.Cleanup(client.CloseIdleConnections)
	var rollbackCopyID string
	var rollbackCopy map[string]string
	var rollbackPreference map[string]any
	preferencePath := "/api/mobile/v1/workspace?area=preferences&profileId=" + url.QueryEscape(fixture.ProfileID)
	managePath := "/api/mobile/v1/profiles/manage?profileId=" + url.QueryEscape(fixture.ProfileID)
	if rollbackRoot != root {
		session := fullstackRequest(t, client, publicProxy.URL, requests, http.MethodGet, "/api/mobile/v1/session", nil, "")
		if session.status != http.StatusOK || fakeAI.calls.Load() != 0 {
			t.Fatalf("baseline session failed before upgrade: HTTP %d", session.status)
		}
		nextTarget.Store("")
		next.stop(t)
		if !next.exited() {
			t.Fatal("previous writer still running at upgrade")
		}
		next = launchNext(root)
		nextTarget.Store(nextURL)
		read := fullstackRequest(t, client, publicProxy.URL, requests, "GET", managePath, nil, "")
		var state domain.ProfileManagement
		if read.status != 200 || json.Unmarshal(read.body, &state) != nil {
			t.Fatalf("profile before rollback: HTTP %d", read.status)
		}
		rollbackCopy = map[string]string{"action": "COPY", "name": "Rollback copy", "revision": state.Revision}
		created := fullstackRequest(t, client, publicProxy.URL, requests, "POST", managePath, rollbackCopy, "rollback-profile-copy")
		var result map[string]string
		if created.status != 200 || json.Unmarshal(created.body, &result) != nil || result["profileId"] == "" {
			t.Fatalf("copy before rollback: HTTP %d", created.status)
		}
		rollbackCopyID = result["profileId"]
		before := fullstackRequest(t, client, publicProxy.URL, requests, "GET", preferencePath, nil, "")
		var prefs map[string]any
		if before.status != 200 || json.Unmarshal(before.body, &prefs) != nil {
			t.Fatalf("preference before rollback: HTTP %d", before.status)
		}
		rollbackPreference = map[string]any{"action": "DAYS", "days": 19, "revision": prefs["revision"]}
		saved := fullstackRequest(t, client, publicProxy.URL, requests, "POST", preferencePath, rollbackPreference, "rollback-preference")
		if saved.status != 200 || saved.header.Get("Idempotency-Replayed") != "" {
			t.Fatalf("save preference before rollback: HTTP %d", saved.status)
		}
	}
	if scenario == "reads" {
		base := "/api/mobile/v1/applications/" + fixture.ApplicationID
		scope := "?profileId=" + url.QueryEscape(fixture.ProfileID)
		get := func(path string, want int) regenerationMixedResponse {
			res, err := regenerationMixedDo(client, publicProxy.URL, "GET", base+path, nil, requests.publicHeaders(""))
			if err != nil || res.status != want {
				next.stop(t)
				t.Fatalf("%s: %d want %d (%v); %s", path, res.status, want, err, next.diagnostic(fixture, database.DatabaseURL()))
			}
			return res
		}
		get("/activity?profileId=other", 404)
		for _, check := range []struct {
			path string
			body any
			want int
		}{
			{"/positions/search", nil, 404},
			{"/positions/search", map[string]string{"country": "de", "keywords": "Designer"}, 409},
			{"/positions/missing/score", nil, 404},
			{"/positions/missing/score", map[string]string{"revision": "2026-01-02T00:00:00Z"}, 404},
			{"/agent-candidates", nil, 200},
			{"/profile/skills", nil, 200},
			{"/agent-candidates/missing/prepare", map[string]string{"revision": "2026-01-02T00:00:00Z"}, 404},
		} {
			method := "GET"
			if check.body != nil {
				method = "POST"
			}
			res, err := regenerationMixedDo(client, publicProxy.URL, method, "/api/mobile/v1"+check.path+scope, check.body, requests.publicHeaders("position-no-dispatch"))
			if err != nil || res.status != check.want {
				t.Fatalf("%s %s: %d want %d (%v)", method, check.path, res.status, check.want, err)
			}
		}
		orderURL := "/api/mobile/v1/profile/skills/order" + scope
		orderRead := fullstackRequest(t, client, publicProxy.URL, requests, "GET", orderURL, nil, "")
		var order domain.SkillOrder
		if orderRead.status != 200 || json.Unmarshal(orderRead.body, &order) != nil || order.ProfileID != fixture.ProfileID {
			t.Fatalf("skill ordering read: HTTP %d", orderRead.status)
		}
		for _, replay := range []string{"", "true"} {
			save := fullstackRequest(t, client, publicProxy.URL, requests, "POST", orderURL,
				map[string]string{"revision": order.Revision, "order": "manual"}, "https-profile-order")
			if save.status != 204 || save.header.Get("Idempotency-Replayed") != replay {
				t.Fatalf("skill ordering save/replay: HTTP %d", save.status)
			}
		}
		for _, decision := range []string{"approve", "dismiss"} {
			id := "agent-" + decision
			const stamp = "2026-01-02T00:00:00.000Z"
			database.Exec(`INSERT INTO "Application" (id,"profileId",origin,"awaitingReview","updatedAt") VALUES (?,?,'AGENT',true,?)`, id, fixture.ProfileID, stamp)
			database.Exec(`INSERT INTO "AgentCandidate" (id,source,"externalId","dedupeKey",status,"applicationId","updatedAt") VALUES (?,'TEST',?,?,'DRAFTED',?,?)`, id, id, id, id, stamp)
			path := "/api/mobile/v1/agent-drafts/" + id + scope
			docs, err := regenerationMixedDo(client, publicProxy.URL, "GET", "/api/mobile/v1/agent-drafts/"+id+"/documents"+scope, nil, requests.publicHeaders(""))
			if err != nil || docs.status != 200 || !strings.Contains(string(docs.body), `"documents":{}`) {
				t.Fatalf("pending documents: %d %v", docs.status, err)
			}
			queue, err := regenerationMixedDo(client, publicProxy.URL, "GET", "/api/mobile/v1/agent-drafts"+scope, nil, requests.publicHeaders(""))
			if err != nil || queue.status != 200 || !strings.Contains(string(queue.body), `"candidateId":"`+id+`"`) {
				t.Fatalf("agent queue: %d (%v)", queue.status, err)
			}
			body := map[string]string{"applicationId": id, "revision": stamp, "applicationRevision": stamp, "decision": decision}
			headers := requests.publicHeaders("test-agent-decision-" + id)
			checkRejected := func(target string, want int) {
				res, err := regenerationMixedDo(client, publicProxy.URL, "POST", target, body, headers)
				if err != nil || res.status != want {
					t.Fatalf("agent decision: %d want %d (%v)", res.status, want, err)
				}
			}
			checkRejected(strings.Split(path, "?")[0]+"?profileId=other", 404)
			for _, field := range []string{"applicationRevision", "revision"} {
				body[field] = "2025-01-02T00:00:00Z"
				checkRejected(path, 409)
				body[field] = stamp
			}
			for _, replay := range []string{"", "true"} {
				res, err := regenerationMixedDo(client, publicProxy.URL, "POST", path, body, headers)
				if err != nil || res.status != 204 || res.header.Get("Idempotency-Replayed") != replay {
					t.Fatalf("agent %s: %d %s (%v)", decision, res.status, res.body, err)
				}
			}
			if decision == "approve" {
				body["decision"] = "dismiss"
			} else {
				body["decision"] = "approve"
			}
			checkRejected(path, 409)
			_, err = database.Store.GetApplication(t.Context(), id, fixture.ProfileID)
			if (err == nil) != (decision == "approve") {
				t.Fatal("incorrect agent draft visibility")
			}
		}
		var activity domain.Activity
		if json.Unmarshal(get("/activity"+scope, 200).body, &activity) != nil || activity.ApplicationID != fixture.ApplicationID {
			t.Fatal("wrong activity scope")
		}
		for _, replayed := range []string{"", "true"} {
			res, err := regenerationMixedDo(client, publicProxy.URL, "POST", base+"/activity"+scope,
				map[string]any{"kind": "NOTE", "revision": activity.Revision, "text": "Fixture note"}, requests.publicHeaders("fixture-activity-note"))
			if err != nil || res.status != 204 || res.header.Get("Idempotency-Replayed") != replayed {
				t.Fatalf("activity save/replay: %d (%v)", res.status, err)
			}
		}
		const offerStamp = "2026-01-01T00:00:00.000Z"
		var withNote domain.Activity
		if json.Unmarshal(get("/activity"+scope, 200).body, &withNote) != nil || len(withNote.Notes) == 0 || withNote.Notes[0].Text != "Fixture note" {
			t.Fatal("missing note after save")
		}
		note := withNote.Notes[0]
		for _, kind := range []string{"DELETE_NOTE", "RESTORE_NOTE"} {
			body := map[string]any{"kind": kind, "revision": withNote.Revision, "id": note.ID, "itemRevision": note.Revision, "created": note.Created, "text": note.Text}
			replayFullstackWrite(t, client, publicProxy.URL, requests, base+"/activity"+scope, body, "https-note-delete-undo")
			var result domain.Activity
			if json.Unmarshal(get("/activity"+scope, 200).body, &result) != nil {
				t.Fatal("invalid note response")
			}
			if kind == "DELETE_NOTE" {
				if len(result.Notes) != len(withNote.Notes)-1 {
					t.Fatal("missing HTTPS deletion")
				}
			} else if len(result.Notes) != len(withNote.Notes) || result.Notes[0].ID == note.ID || result.Notes[0].Text != note.Text ||
				!result.Notes[0].Created.Equal(note.Created) || !result.Notes[0].Revision.Equal(note.Revision) {
				t.Fatal("invalid HTTPS note restoration")
			}
		}
		database.Exec(`INSERT INTO "Application" (id,"profileId","match","updatedAt") VALUES ('skill-app',?,`+database.JSONPlaceholder()+`,?)`, fixture.ProfileID, `{"items":[{"requirement":"Design","result":"gap","skill":null,"note":null,"experienceIds":[],"addable":"Sketch"}]}`, offerStamp)
		database.Exec(`INSERT INTO "Experience" (id,"profileId",role,company,bullets,sort,"updatedAt") VALUES ('skill-role',?,'Illustrator','Print studio','',-100,?)`, fixture.ProfileID, offerStamp)
		skillPath := "/api/mobile/v1/applications/skill-app/activity" + scope
		skillPage, err := regenerationMixedDo(client, publicProxy.URL, "GET", skillPath, nil, requests.publicHeaders(""))
		var skillActivity domain.Activity
		if err != nil || skillPage.status != 200 || json.Unmarshal(skillPage.body, &skillActivity) != nil || len(skillActivity.SkillRoles) == 0 || skillActivity.SkillRoles[0].Label != "Illustrator · Print studio" {
			t.Fatal("missing HTTPS skill role")
		}
		skillBody := map[string]any{"kind": "ADD_SKILL", "revision": skillActivity.Revision, "text": "Design", "skill": map[string]any{"index": 0, "name": "Sketch", "role": skillActivity.SkillRoles[0].Handle, "evidence": "Created editorial layouts"}}
		for _, replay := range []string{"", "true"} {
			result, err := regenerationMixedDo(client, publicProxy.URL, "POST", skillPath, skillBody, requests.publicHeaders("skill-evidence-operation"))
			if err != nil || result.status != 204 || result.header.Get("Idempotency-Replayed") != replay {
				t.Fatalf("skill evidence: %d %v", result.status, err)
			}
		}
		if requests.mustCount(`SELECT COUNT(*) FROM "Experience" e JOIN "ExperienceSkill" l ON l."experienceId"=e.id JOIN "Skill" s ON s.id=l."skillId" WHERE e.id='skill-role' AND e.bullets='Created editorial layouts' AND s.name='Sketch' AND s."profileId"=e."profileId"`) != 1 {
			t.Fatal("incorrect skill linkage")
		}
		experienceURL := "/api/mobile/v1/profile/experience" + scope
		readRole := func() domain.ExperienceEdit {
			t.Helper()
			response := fullstackRequest(t, client, publicProxy.URL, requests, "GET", experienceURL, nil, "")
			var page domain.ExperiencePage
			if response.status != 200 || json.Unmarshal(response.body, &page) != nil || page.ProfileID != fixture.ProfileID {
				t.Fatalf("experience read: %d", response.status)
			}
			for _, item := range page.Items {
				if item.ID == "skill-role" {
					return item.ExperienceEdit
				}
			}
			t.Fatal("missing role")
			return domain.ExperienceEdit{}
		}
		role := readRole()
		role.Bullets += "\nReviewed proofs"
		replayFullstackWrite(t, client, publicProxy.URL, requests, experienceURL, role, "https-experience-save")
		if savedRole := readRole(); savedRole.Bullets != role.Bullets || savedRole.Revision.Equal(role.Revision) {
			t.Fatal("missing HTTPS role edit")
		}
		testExperienceHTTPS(t, client, publicProxy.URL, requests, scope)
		testProfileEntriesHTTPS(t, client, publicProxy.URL, requests, scope)
		testResumeEntriesHTTPS(t, client, publicProxy.URL, requests, scope)
		testCustomSectionsHTTPS(t, client, publicProxy.URL, requests, scope)
		testReferencesHTTPS(t, client, publicProxy.URL, requests, scope)
		testEntryOrderHTTPS(t, client, publicProxy.URL, requests, scope)
		targetPath := "/api/mobile/v1/profile/target" + scope
		readTarget := func() domain.ProfileTarget {
			t.Helper()
			r := fullstackRequest(t, client, publicProxy.URL, requests, "GET", targetPath, nil, "")
			fullstackCheckHeaders(t, r)
			var state domain.ProfileTarget
			if r.status != 200 || json.Unmarshal(r.body, &state) != nil || state.ProfileID != fixture.ProfileID {
				t.Fatalf("profile target: %d", r.status)
			}
			return state
		}
		target := readTarget()
		replayFullstackWrite(t, client, publicProxy.URL, requests, targetPath, map[string]string{
			"revision": target.Revision, "action": "SEEN",
		}, "https-target-seen")
		target = readTarget()
		if !target.Seen {
			t.Fatal("unacknowledged workplace reminder")
		}
		target.Workplace.RadiusKM = 25
		replayFullstackWrite(t, client, publicProxy.URL, requests, targetPath, map[string]any{
			"revision": target.Revision, "action": "WORKPLACE", "workplace": target.Workplace,
		}, "https-target-workplace")
		replayFullstackWrite(t, client, publicProxy.URL, requests, targetPath, map[string]any{
			"revision": readTarget().Revision, "action": "LEVELS", "levels": domain.ProfileLevels{From: "lead", To: "mid"},
		}, "https-target-levels")
		if saved := readTarget(); !saved.Seen || saved.Workplace.RadiusKM != 25 || saved.Levels == nil || saved.Levels.From != "mid" || saved.Levels.To != "lead" {
			t.Fatal("missing HTTPS profile preferences")
		}
		for i := 0; i < 5; i++ {
			database.Exec(`INSERT INTO "Application" (id,"profileId","match","createdAt","updatedAt") VALUES (?,?,`+database.JSONPlaceholder()+`,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
				fmt.Sprintf("asked-https-%d", i), fixture.ProfileID, `{"items":[{"requirement":"Proofing","result":"gap","skill":null,"note":null,"experienceIds":[],"addable":"Proofing"}]}`)
		}
		askedPath := "/api/mobile/v1/profile/asked-skills" + scope
		readAsked := func() domain.AskedSkills {
			t.Helper()
			r := fullstackRequest(t, client, publicProxy.URL, requests, "GET", askedPath, nil, "")
			fullstackCheckHeaders(t, r)
			var state domain.AskedSkills
			if r.status != 200 || json.Unmarshal(r.body, &state) != nil || state.ProfileID != fixture.ProfileID || state.Postings < 5 {
				t.Fatalf("asked skills: %d", r.status)
			}
			return state
		}
		for i, action := range []string{"HIDE", "HIDE", "ADD"} {
			body := map[string]any{"revision": readAsked().Revision, "action": action, "key": "proofing"}
			if action == "HIDE" {
				body["on"] = i == 0
			}
			replayFullstackWrite(t, client, publicProxy.URL, requests, askedPath, body, fmt.Sprintf("https-asked-skills-%d", i))
		}
		if saved := readAsked(); len(saved.Items) == 0 || saved.Items[0].Key != "proofing" || !saved.Items[0].Covered {
			t.Fatal("missing added skill")
		}
		database.Exec(`INSERT INTO "Application" (id,"profileId",status,"updatedAt") VALUES ('activity-offer',?,'OFFER',?)`, fixture.ProfileID, offerStamp)
		database.Exec(`INSERT INTO "Interview" (id,"applicationId",round,"at","updatedAt") VALUES ('activity-past','activity-offer',1,?,?)`, offerStamp, offerStamp)
		activityPath := "/api/mobile/v1/applications/activity-offer/activity" + scope
		database.Exec(`UPDATE "Application" SET "match"=? WHERE id='activity-offer'`, `{"items":[{"requirement":"Japanese","result":"gap","skill":null,"experienceIds":[],"note":null}]}`)
		for _, command := range []map[string]any{
			{"kind": "MARK_GAP", "revision": offerStamp, "text": "Japanese"},
			{"kind": "OFFER", "revision": offerStamp, "offer": map[string]string{"salary": "€82,000", "office": "Hybrid", "holidays": "", "decideBy": "2028-02-29", "startDate": ""}},
			{"kind": "NEXT_ROUND", "revision": offerStamp, "id": "activity-past", "itemRevision": offerStamp, "text": "", "details": map[string]any{"place": "", "people": "", "minutes": 0}},
		} {
			for _, replay := range []string{"", "true"} {
				res, err := regenerationMixedDo(client, publicProxy.URL, "POST", activityPath, command, requests.publicHeaders("activity-command-"+command["kind"].(string)))
				if err != nil || res.status != 204 || res.header.Get("Idempotency-Replayed") != replay {
					t.Fatalf("activity command %s: %d (%v)", command["kind"], res.status, err)
				}
			}
		}
		saved, err := regenerationMixedDo(client, publicProxy.URL, "GET", activityPath, nil, requests.publicHeaders(""))
		var updated domain.Activity
		if err != nil || saved.status != 200 || json.Unmarshal(saved.body, &updated) != nil || updated.Offer == nil || updated.Offer.Terms == nil ||
			updated.Offer.Terms.DecideBy == nil || *updated.Offer.Terms.DecideBy != "2028-02-29" || len(updated.Rounds) != 2 || updated.Rounds[0].At != nil || updated.Rounds[0].Minutes != nil {
			t.Fatal("activity did not preserve the offer and undated interview")
		}
		if len(updated.Match) != 1 || updated.Match[0].KnownGapID == "" {
			t.Fatal("missing known gap")
		}
		round := updated.Rounds[0]
		database.Exec(`UPDATE "Interview" SET prep=`+database.JSONPlaceholder()+` WHERE id=?`, `[{"text":"Read brief"}]`, round.ID)
		replayFullstackWrite(t, client, publicProxy.URL, requests, activityPath, map[string]any{
			"kind": "TICK_PREP", "revision": updated.Revision, "id": round.ID, "itemRevision": round.Revision, "index": 0, "done": true,
		}, "https-checklist-save")
		check := fullstackRequest(t, client, publicProxy.URL, requests, "GET", activityPath, nil, "")
		var afterTick domain.Activity
		if check.status != 200 || json.Unmarshal(check.body, &afterTick) != nil || len(afterTick.Rounds) != 2 || len(afterTick.Rounds[0].Prep) != 1 ||
			!afterTick.Rounds[0].Prep[0].Done || afterTick.Rounds[0].Prep[0].DoneAt == nil {
			t.Fatal("missing HTTPS checklist edit")
		}
		undo := map[string]string{"kind": "FORGET_GAP", "revision": offerStamp, "text": "Japanese", "id": updated.Match[0].KnownGapID}
		for _, replay := range []string{"", "true"} {
			res, err := regenerationMixedDo(client, publicProxy.URL, "POST", activityPath, undo, requests.publicHeaders("activity-command-FORGET_GAP"))
			if err != nil || res.status != 204 || res.header.Get("Idempotency-Replayed") != replay {
				t.Fatalf("gap undo: %d (%v)", res.status, err)
			}
		}
		for _, replay := range []string{"", "true"} {
			body := map[string]any{"revision": offerStamp, "changes": map[string]string{"location": "東京", "deadline": "2028-02-29"}}
			res, err := regenerationMixedDo(client, publicProxy.URL, "POST", "/api/mobile/v1/applications/activity-offer/details"+scope, body, requests.publicHeaders("application-details-https"))
			if err != nil || res.status != 204 || res.header.Get("Idempotency-Replayed") != replay {
				t.Fatalf("details save: %d (%v)", res.status, err)
			}
		}
		details, err := database.Store.GetApplication(t.Context(), "activity-offer", fixture.ProfileID)
		if err != nil || details.Location != "東京" || details.Deadline == nil || details.Deadline.Format("2006-01-02") != "2028-02-29" {
			t.Fatal("missing HTTPS details update")
		}
		database.Exec(`INSERT INTO "EmailMessage" (id,"gmailId","threadId",direction,body,"sentAt") VALUES ('mail-demo','demo-gmail','demo-thread','INCOMING','Private example',?)`, offerStamp)
		mailPath := "/api/mobile/v1/inbox/messages" + scope
		for _, action := range []string{"LINK", "HANDLE", "REOPEN", "MOVE", "UNLINK", "DISMISS"} {
			view := "linked"
			if action == "LINK" || action == "DISMISS" {
				view = "unlinked"
			}
			res, err := regenerationMixedDo(client, publicProxy.URL, "GET", mailPath+"&view="+view, nil, requests.publicHeaders(""))
			var page struct {
				Items []domain.InboxMessage `json:"items"`
			}
			if err != nil || res.status != 200 || json.Unmarshal(res.body, &page) != nil {
				t.Fatalf("inbox view %s: %d %v", view, res.status, err)
			}
			var message domain.InboxMessage
			for _, row := range page.Items {
				if row.ID == "mail-demo" {
					message = row
				}
			}
			if message.Body != "Private example" || message.Handled != (action == "REOPEN") {
				t.Fatalf("unexpected state before %s", action)
			}
			cmd := map[string]any{"id": message.ID, "revision": message.Revision, "action": action}
			if action == "LINK" {
				bad := map[string]any{"id": message.ID, "revision": strings.Repeat("0", 64), "action": action, "applicationId": "activity-offer", "applicationRevision": details.UpdatedAt}
				rejected, err := regenerationMixedDo(client, publicProxy.URL, "POST", mailPath, bad, requests.publicHeaders("inbox-operation-LINK"))
				if err != nil || rejected.status != 409 {
					t.Fatalf("stale mail: %d %v", rejected.status, err)
				}
			}
			if action != "DISMISS" {
				cmd["applicationId"] = "activity-offer"
				cmd["applicationRevision"] = details.UpdatedAt
			}
			if action == "MOVE" || action == "UNLINK" {
				destination, err := database.Store.GetApplication(t.Context(), fixture.ApplicationID, fixture.ProfileID)
				if err != nil {
					t.Fatal(err)
				}
				cmd["applicationId"], cmd["applicationRevision"] = fixture.ApplicationID, destination.UpdatedAt
				if action == "MOVE" {
					cmd["sourceId"], cmd["sourceRevision"] = "activity-offer", details.UpdatedAt.Add(-time.Hour)
					rejected, err := regenerationMixedDo(client, publicProxy.URL, "POST", mailPath, cmd, requests.publicHeaders("inbox-operation-MOVE"))
					if err != nil || rejected.status != 409 {
						t.Fatalf("stale source: %d %v", rejected.status, err)
					}
					cmd["sourceRevision"] = details.UpdatedAt
					database.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash") VALUES (?,'blocked-inbox-move')`, auth.HashToken("demo-gmail"))
					rejected, err = regenerationMixedDo(client, publicProxy.URL, "POST", mailPath, cmd, requests.publicHeaders("inbox-operation-MOVE"))
					if err != nil || rejected.status != 409 || requests.mustCount(`SELECT COUNT(*) FROM "EmailMessage" WHERE id='mail-demo' AND "applicationId"='activity-offer'`) != 1 {
						t.Fatalf("pending delivery must block move: %d %v", rejected.status, err)
					}
					database.Exec(`DELETE FROM "GmailReplyDelivery" WHERE "bodyHash"='blocked-inbox-move'`)
				} else if message.ApplicationID != fixture.ApplicationID {
					t.Fatal("mail not moved")
				}
			}
			if action == "LINK" {
				database.Exec(`INSERT INTO "EmailMessage" (id,"gmailId","threadId",direction,"applicationId","sentAt") VALUES ('mixed','mixed-gmail','demo-thread','OUTGOING','activity-offer',?)`, offerStamp)
				rejected, err := regenerationMixedDo(client, publicProxy.URL, "POST", mailPath, cmd, requests.publicHeaders("inbox-operation-LINK"))
				if err != nil || rejected.status != 409 {
					t.Fatalf("mixed thread: %d %v", rejected.status, err)
				}
				database.Exec(`DELETE FROM "EmailMessage" WHERE id='mixed'`)
			}
			if action == "HANDLE" {
				statuses := make(chan int, 2)
				for _, key := range []string{"inbox-operation-HANDLE", "inbox-operation-competing"} {
					headers := requests.publicHeaders(key)
					go func() {
						response, err := regenerationMixedDo(client, publicProxy.URL, "POST", mailPath, cmd, headers)
						if err != nil {
							statuses <- 0
							return
						}
						statuses <- response.status
					}()
				}
				a, b := <-statuses, <-statuses
				if !(a == 204 && b == 409 || a == 409 && b == 204) {
					t.Fatalf("competing handles: %d %d", a, b)
				}
				continue
			}
			for _, replay := range []string{"", "true"} {
				res, err = regenerationMixedDo(client, publicProxy.URL, "POST", mailPath, cmd, requests.publicHeaders("inbox-operation-"+action))
				if err != nil || res.status != 204 || res.header.Get("Idempotency-Replayed") != replay {
					t.Fatalf("%s: %d %v", action, res.status, err)
				}
			}
		}
		if requests.mustCount(`SELECT COUNT(*) FROM "EmailMessage" WHERE id='mail-demo' AND body='' AND "dismissedAt" IS NOT NULL`) != 1 {
			t.Fatal("dismissed mail was retained")
		}
		for i := 0; i < 21; i++ {
			id := fmt.Sprintf("z-mail-%02d", i)
			database.Exec(`INSERT INTO "EmailMessage" (id,"gmailId","threadId",direction,body,"sentAt") VALUES (?,?,?,'INCOMING','Example',?)`, id, "private-"+id, "private-thread", offerStamp)
		}
		cursor := ""
		for _, first := range []string{"z-mail-20", "z-mail-00"} {
			res, err := regenerationMixedDo(client, publicProxy.URL, "GET", mailPath+"&view=unlinked"+cursor, nil, requests.publicHeaders(""))
			var page struct {
				Items      []domain.InboxMessage
				NextCursor string
			}
			if err != nil || res.status != 200 || json.Unmarshal(res.body, &page) != nil || len(page.Items) == 0 || page.Items[0].ID != first || strings.Contains(string(res.body), "private-") {
				t.Fatal("incorrect inbox page or exposed Gmail identifiers")
			}
			if cursor == "" && (len(page.Items) != 20 || page.NextCursor != "z-mail-01") {
				t.Fatal("invalid inbox cursor")
			}
			cursor = "&after=" + page.NextCursor
		}
		for _, op := range []string{"/gmail", "/calendar"} {
			get(op+"?profileId=other", 404)
			if decodeApplicationRead(op[1:], get(op+scope, 200).body) == nil {
				t.Fatalf("invalid projection %s", op)
			}
		}
		for _, route := range []string{"/positions" + scope, "/dashboard" + scope, "/inbox" + scope, "/inbox?profileId=other"} {
			response, err := regenerationMixedDo(client, publicProxy.URL, "GET", "/api/mobile/v1"+route, nil, requests.publicHeaders(""))
			if err != nil || response.status != 200 {
				t.Fatalf("%s: %v status %d", route, err, response.status)
			}
			if strings.HasPrefix(route, "/inbox") {
				body := string(response.body)
				if decodeApplicationRead("inbox", response.body) == nil || strings.Contains(body, `"applicationId":"`+fixture.ApplicationID+`"`) != (route == "/inbox"+scope) {
					t.Fatal("inbox application scope mismatch")
				}
			}
		}
		app, err := database.Store.GetApplication(t.Context(), fixture.ApplicationID, fixture.ProfileID)
		if err != nil {
			t.Fatal(err)
		}
		review := map[string]any{"start": "2031-04-23T11:00:00.000Z", "revision": app.UpdatedAt}
		for query, want := range map[string]int{scope: 403, "?profileId=other": 404} {
			res, err := regenerationMixedDo(client, publicProxy.URL, "POST", base+"/calendar/schedule"+query, review, requests.publicHeaders(""))
			if err != nil || res.status != want {
				t.Fatalf("calendar review: %d want %d (%v)", res.status, want, err)
			}
		}
		review["operation"], review["previous"] = "delete", review["start"]
		for path, want := range map[string]int{"schedule": 400, "change": 409} {
			res, err := regenerationMixedDo(client, publicProxy.URL, "POST", base+"/calendar/"+path+scope, review, requests.publicHeaders(""))
			if err != nil || res.status != want {
				t.Fatalf("calendar %s: %d want %d (%v)", path, res.status, want, err)
			}
		}
		get("/gmail/draft?profileId=other", 404)
		path := "/gmail/draft" + scope
		var opened struct {
			Draft draftUpdate `json:"draft"`
		}
		if json.Unmarshal(get(path, 200).body, &opened) != nil || opened.Draft.EmailID != "reply-1" || opened.Draft.Body == nil || *opened.Draft.Body != "" {
			t.Fatal("expected an empty reply draft")
		}
		text := "Tuesday works. ありがとう"
		opened.Draft.Body = &text
		for _, want := range []int{200, 409} {
			res, err := regenerationMixedDo(client, publicProxy.URL, "POST", base+path, opened.Draft, requests.publicHeaders(""))
			if err != nil || res.status != want {
				t.Fatalf("save draft: %d want %d (%v)", res.status, want, err)
			}
			text = "Stale edit"
		}
		if json.Unmarshal(get(path, 200).body, &opened) != nil || opened.Draft.Body == nil || *opened.Draft.Body != "Tuesday works. ありがとう" ||
			requests.mustCount(`SELECT COUNT(*) FROM "EmailMessage" WHERE "direction"='OUTGOING'`) != 0 {
			t.Fatal("reply draft was overwritten or sent")
		}
		replyInput := map[string]string{"emailId": opened.Draft.EmailID, "revision": opened.Draft.Revision}
		for q, want := range map[string]int{scope: 403, "?profileId=other": 404} {
			for _, kind := range []string{"application", "follow-up"} {
				preview, err := regenerationMixedDo(client, publicProxy.URL, "POST", base+"/gmail/delivery"+q, map[string]string{"kind": kind}, requests.publicHeaders(""))
				if err != nil || preview.status != want {
					t.Fatalf("delivery review: %d want %d (%v)", preview.status, want, err)
				}
			}
			result, err := regenerationMixedDo(client, publicProxy.URL, "POST", base+"/gmail/reply"+q, replyInput, requests.publicHeaders(""))
			if err != nil || result.status != want {
				t.Fatalf("reply review: %d want %d (%v)", result.status, want, err)
			}
		}
		pdf := "/documents/RESUME/pdf" + scope + "&revision="
		database.Exec(`INSERT INTO "Theme" ("id","name","headFont","bodyFont","accent","updatedAt")
			VALUES ('proof-test','Proof test','GEIST','GEIST','#123456',?)`, "2026-01-01T00:00:00.000Z")
		get("/pdf-styles?profileId=other", 404)
		catalog := get("/pdf-styles"+scope, 200)
		if !strings.Contains(string(catalog.body), `"id":"GEIST"`) || !strings.Contains(string(catalog.body), `"id":"proof-test"`) || strings.Contains(string(catalog.body), `"accent"`) {
			t.Fatal("unexpected style catalog")
		}
		current := pdf + url.QueryEscape(requests.mustDocument().UpdatedAt.Format(time.RFC3339Nano))
		get(current+"&bodyFont=INVALID", 400)
		get(current+"&headFont=GEIST&headFont=LORA", 400)
		get(current+"&themeId=missing-theme", 404)
		styled := get(current+"&headFont=LORA&bodyFont=PLEX_MONO&themeId=proof-test", 200)
		comparePDFExport(t, requests, styled)
		if !strings.Contains(string(styled.body), "PlexMono") || !strings.Contains(string(styled.body), "Lora") {
			for _, line := range strings.Split(string(styled.body), "\n") {
				if strings.Contains(line, "/BaseFont") || strings.Contains(line, "/FontName") {
					t.Logf("%.120s", line)
				}
			}
			t.Fatal("styled PDF did not embed the requested fonts")
		}
		get(pdf+"2020-01-01T00:00:00Z", 409)
		res := get(current, 200)
		if strings.Contains(string(res.body), "PlexMono") || requests.mustCount(`SELECT COUNT(*) FROM "Document" WHERE "themeId"='proof-test'`) != 0 {
			t.Fatal("preview style leaked into saved documents")
		}
		if res.header.Get("Content-Type") != "application/pdf" || res.header.Get("Content-Disposition") == "" ||
			!strings.HasPrefix(string(res.body), "%PDF-") || fakeAI.calls.Load() != 0 {
			t.Fatal("unexpected export or provider activity")
		}
		basicsURL := "/api/mobile/v1/profile/basics" + scope
		var basics domain.ProfileBasics
		readBasics := func() regenerationMixedResponse {
			return fullstackRequest(t, client, publicProxy.URL, requests, "GET", basicsURL, nil, "")
		}
		if initial := readBasics(); initial.status != 200 || json.Unmarshal(initial.body, &basics) != nil || basics.ProfileID != fixture.ProfileID {
			t.Fatal("invalid profile basics")
		}
		body := map[string]any{"revision": basics.Revision, "changes": map[string]string{"headline": "Updated via HTTPS"}}
		for _, replay := range []string{"", "true"} {
			save := fullstackRequest(t, client, publicProxy.URL, requests, "POST", basicsURL, body, "https-profile-basics")
			if save.status != 204 || save.header.Get("Idempotency-Replayed") != replay {
				t.Fatalf("profile basics save/replay: HTTP %d", save.status)
			}
		}
		if saved := readBasics(); saved.status != 200 || !strings.Contains(string(saved.body), "Updated via HTTPS") {
			t.Fatal("missing saved headline")
		}
		photoURL := "/api/mobile/v1/profile/photo" + scope
		var photo domain.ProfilePhoto
		readPhoto := func() {
			r := fullstackRequest(t, client, publicProxy.URL, requests, "GET", photoURL, nil, "")
			if r.status != 200 || json.Unmarshal(r.body, &photo) != nil || photo.ProfileID != fixture.ProfileID {
				t.Fatal("invalid photo response")
			}
		}
		readPhoto()
		crop := testCrop(t, 720)
		change := map[string]any{"revision": photo.Revision, "confirmShared": true, "action": "SAVE", "src": crop, "onResumes": false}
		if save := fullstackRequest(t, client, publicProxy.URL, requests, "POST", photoURL, change, "https-shared-photo"); save.status != 204 {
			t.Fatalf("photo save: HTTP %d", save.status)
		}
		readPhoto()
		if photo.Src != crop || photo.OnResumes || fakeAI.calls.Load() != 0 {
			t.Fatal("incorrect photo or unexpected provider activity")
		}
		languagesURL := "/api/mobile/v1/profile/languages" + scope
		var languages domain.ProfileLanguages
		initial := fullstackRequest(t, client, publicProxy.URL, requests, "GET", languagesURL, nil, "")
		if initial.status != 200 || json.Unmarshal(initial.body, &languages) != nil || languages.ProfileID != fixture.ProfileID {
			t.Fatal("invalid language response")
		}
		add := map[string]any{"revision": languages.Revision, "confirmShared": true, "action": "ADD", "name": "Dutch", "level": "C1"}
		for _, replay := range []string{"", "true"} {
			save := fullstackRequest(t, client, publicProxy.URL, requests, "POST", languagesURL, add, "https-shared-language")
			if save.status != 204 || save.header.Get("Idempotency-Replayed") != replay {
				t.Fatalf("language save/replay: HTTP %d", save.status)
			}
		}
		testProfileManagementHTTPS(t, client, publicProxy.URL, requests, fixture.ProfileID)
		for _, area := range []string{"facts", "preferences", "agent", "gap", "postings", "applications", "startups", "jump"} {
			path := "/api/mobile/v1/workspace" + scope + "&area=" + area
			response := fullstackRequest(t, client, publicProxy.URL, requests, "GET", path, nil, "")
			var state map[string]any
			if response.status != 200 || json.Unmarshal(response.body, &state) != nil || state["area"] != area {
				t.Fatalf("workspace %s read: HTTP %d", area, response.status)
			}
			if area == "facts" {
				command := map[string]any{"revision": state["revision"], "action": "ADD", "text": "From the HTTPS fixture", "confirmShared": true}
				for _, replay := range []string{"", "true"} {
					res := fullstackRequest(t, client, publicProxy.URL, requests, "POST", path, command, "workspace-https-facts")
					if res.status != 200 || res.header.Get("Idempotency-Replayed") != replay {
						t.Fatalf("workspace facts write/replay: HTTP %d", res.status)
					}
				}
			}
		}
		return
	}
	if scenario == "ai" || scenario == "ai-restart" {
		defer func() {
			next.stop(t)
			if t.Failed() {
				t.Logf("calls %d; %s", fakeAI.calls.Load(), next.diagnostic(fixture, database.DatabaseURL()))
			}
		}()
		checkDocumentAI(t, client, publicProxy.URL, requests, fakeAI, func(jobID string) {
			select {
			case <-fakeAI.secondStarted:
			case <-time.After(10 * time.Second):
				t.Fatal("whole-document refinement never reached the provider")
			}
			if requests.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId"=? AND "phase"='PROVIDER_STARTED' AND "providerStarted"=TRUE`, jobID) != 1 {
				t.Fatal("provider ran without a committed marker")
			}
			if err := next.kill(); err != nil {
				t.Fatal(err)
			}
			if next.waitExit(10*time.Second) == nil || !next.exited() {
				t.Fatal("expected abrupt Next termination")
			}
			next = startFullstackNext(t, root, database.DatabaseURL(), fixture, goURL, publicProxy.URL, fakeAI, dataDir, nextPort)
		})
		return
	}
	if scenario == "documents" {
		verifyDocumentChanges(t, requests, func(method, path string, body any, key string) regenerationMixedResponse {
			response, err := regenerationMixedDo(client, publicProxy.URL, method, path, body, requests.publicHeaders(key))
			if err != nil {
				t.Fatalf("HTTPS document request failed: %v", err)
			}
			return response
		})
		if fakeAI.calls.Load() != 0 {
			t.Fatal("manual changes called the provider")
		}
		return
	}
	if scenario != "restart" {
		checkProviderOutcome(t, client, publicProxy.URL, requests, fakeAI)
		return
	}

	firstKey := "fullstack-key-0001"
	startedAt := time.Now()
	first, firstResponse := fullstackStart(t, client, publicProxy.URL, requests, fixture, firstKey, fixture.OriginalRevision, http.StatusAccepted, false)
	if first.JobID == "" {
		t.Fatal("full-stack start returned an empty job id")
	}
	if firstResponse.header.Get("X-Request-ID") == "" {
		t.Fatal("full-stack response did not pass through the Go request observer")
	}
	firstLocation := regenerationMixedLocation(fixture, first.JobID)
	firstDone := fullstackWaitStatus(t, client, publicProxy.URL, requests, firstLocation, first.JobID, func(projection regenerationProjection) bool {
		return projection.Status == "DONE"
	})
	if firstDone.Outcome == nil || *firstDone.Outcome != "rewritten" {
		t.Fatalf("full-stack successful outcome = %v, want rewritten", firstDone.Outcome)
	}
	firstReplay, _ := fullstackStart(t, client, publicProxy.URL, requests, fixture, firstKey, fixture.OriginalRevision, http.StatusOK, true)
	if !reflect.DeepEqual(firstReplay, firstDone) || fakeAI.calls.Load() != 1 {
		t.Fatal("successful replay changed the projection or repeated the provider call")
	}
	if elapsed := time.Since(startedAt); elapsed < 300*time.Millisecond {
		t.Fatalf("full-stack job finished before the real delayed provider response: %s", elapsed)
	}
	afterFirstDocument := requests.mustDocument()
	expectedUnits := regenerationMixedWithRewrite(fixture.OriginalUnits, fixture.UnitID, fixture.RewrittenText)
	if !reflect.DeepEqual(afterFirstDocument.Units, expectedUnits) {
		t.Fatal("full-stack provider response did not persist the expected document units")
	}
	afterFirstVersions := requests.mustVersions()
	if len(afterFirstVersions) != 1 {
		t.Fatalf("full-stack successful version count = %d, want 1", len(afterFirstVersions))
	}
	if firstDone.CurrentLatestVersion == nil || firstDone.CurrentLatestVersion.ID != afterFirstVersions[0].ID {
		t.Fatal("full-stack status did not expose the persisted latest version")
	}
	if requests.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId" = ? AND "attemptRevision" = 1 AND "phase" = 'SUCCEEDED'`, first.JobID) != 1 {
		t.Fatal("full-stack first attempt was not recorded as succeeded")
	}

	secondKey := "fullstack-key-0002"
	secondRevision := string(firstDone.DocumentRevision)
	second, _ := fullstackStart(t, client, publicProxy.URL, requests, fixture, secondKey, secondRevision, http.StatusAccepted, false)
	if second.JobID == first.JobID {
		t.Fatal("second full-stack start reused the completed job")
	}
	secondLocation := regenerationMixedLocation(fixture, second.JobID)
	select {
	case <-fakeAI.secondStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("second provider request never arrived")
	}
	if requests.mustJob(second.JobID).status != "RUNNING" || requests.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId" = ? AND "attemptRevision" = 2 AND "phase" = 'PROVIDER_STARTED' AND "providerStarted" = TRUE`, second.JobID) != 1 {
		t.Fatal("missing durable provider marker during the second request")
	}

	if err := next.kill(); err != nil {
		t.Fatalf("kill Next during the provider call: %v", err)
	}
	if err := next.waitExit(10 * time.Second); err == nil {
		t.Fatal("Next exited cleanly instead of being killed")
	}
	if !next.exited() {
		t.Fatal("Next remained after the bounded kill")
	}
	select {
	case <-fakeAI.disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("provider connection did not close after killing Next")
	}
	if status := requests.mustJob(second.JobID).status; status != "RUNNING" {
		t.Fatalf("interrupted job status before restart = %s, want RUNNING", status)
	}

	// With a previous checkout, exercise the old startup recovery and bridge
	// against a committed edit and a provider call interrupted in the new build.
	if rollbackRoot != root {
		nextTarget.Store("")
		seedRollbackReservations(requests)
	}
	restarted := launchNext(rollbackRoot)
	nextTarget.Store(nextURL)
	job := requests.mustJob(second.JobID)
	if job.status != "FAILED" || job.errorText != regenerationMixedOutcomeUnknown {
		t.Fatalf("startup recovery did not quarantine the job (status %s)", job.status)
	}
	if requests.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId" = ? AND "attemptRevision" = 2 AND "phase" = 'QUARANTINED' AND "providerStarted" = TRUE AND "finishedAt" IS NOT NULL`, second.JobID) != 1 {
		t.Fatal("startup recovery did not preserve the provider-started quarantine")
	}
	recovered := fullstackWaitStatus(t, client, publicProxy.URL, requests, secondLocation, second.JobID, func(projection regenerationProjection) bool {
		return projection.Status == "FAILED"
	})
	if recovered.OutcomeUnknown == nil || !*recovered.OutcomeUnknown || recovered.Retryable == nil || *recovered.Retryable ||
		recovered.Outcome != nil || recovered.Error == nil || *recovered.Error != regenerationMixedOutcomeUnknown {
		t.Fatal("startup recovery did not project the fixed fail-closed outcome")
	}
	replay, _ := fullstackStart(t, client, publicProxy.URL, requests, fixture, secondKey, secondRevision, http.StatusOK, true)
	if !reflect.DeepEqual(replay, recovered) {
		t.Fatal("same-key replay changed the startup-recovered projection")
	}

	conflict := fullstackRequest(t, client, publicProxy.URL, requests, http.MethodPost, requests.startTarget(fixture.UnitID), startRegenerationRequest{
		UnitID:                   fixture.UnitID,
		ExpectedDocumentRevision: string(recovered.DocumentRevision),
	}, "fullstack-key-0003")
	if conflict.status != http.StatusConflict {
		t.Fatalf("fresh-key start after recovery status = %d, want 409", conflict.status)
	}
	fullstackCheckHeaders(t, conflict)
	var envelope errorResponse
	if err := json.Unmarshal(conflict.body, &envelope); err != nil || envelope.Error.Code != "conflict" {
		t.Fatal("fresh-key start after recovery did not return the conflict envelope")
	}

	if fakeAI.calls.Load() != 2 {
		t.Fatalf("restart caused a duplicate provider call: %d", fakeAI.calls.Load())
	}
	if rollbackRoot != root {
		checkRollbackReservations(requests)
		list := fullstackRequest(t, client, publicProxy.URL, requests, "GET", "/api/mobile/v1/profiles", nil, "")
		var profiles profileListResponse
		if list.status != 200 || json.Unmarshal(list.body, &profiles) != nil || len(profiles.Items) == 0 || profiles.Items[len(profiles.Items)-1].ID != rollbackCopyID {
			t.Fatal("previous bridge did not list the copied profile")
		}
		nextTarget.Store("")
		restarted.stop(t)
		if !restarted.exited() {
			t.Fatal("rollback writer still running at re-upgrade")
		}
		launchNext(root)
		nextTarget.Store(nextURL)
		res := fullstackRequest(t, client, publicProxy.URL, requests, "POST", managePath, rollbackCopy, "rollback-profile-copy")
		var result map[string]string
		if res.status != 200 || res.header.Get("Idempotency-Replayed") != "true" || json.Unmarshal(res.body, &result) != nil || result["profileId"] != rollbackCopyID || requests.mustCount(`SELECT COUNT(*) FROM "Profile" WHERE name='Rollback copy'`) != 1 {
			t.Fatal("re-upgrade lost the profile copy receipt or created another copy")
		}
		retry := fullstackRequest(t, client, publicProxy.URL, requests, "POST", preferencePath, rollbackPreference, "rollback-preference")
		if retry.status != 200 || retry.header.Get("Idempotency-Replayed") != "true" || requests.mustCount(`SELECT COUNT(*) FROM "Setting" WHERE "key"='quietDays' AND value='19'`) != 1 {
			t.Fatal("re-upgrade lost the workspace preference or its receipt")
		}
		again, _ := fullstackStart(t, client, publicProxy.URL, requests, fixture, secondKey, secondRevision, http.StatusOK, true)
		if !reflect.DeepEqual(again, recovered) || fakeAI.calls.Load() != 2 ||
			!reflect.DeepEqual(requests.mustDocument(), afterFirstDocument) || !reflect.DeepEqual(requests.mustVersions(), afterFirstVersions) {
			t.Fatal("re-upgrade repeated provider work or changed the recovered edit")
		}
		if requests.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId"=? AND phase='SUCCEEDED' AND "supersededAt" IS NOT NULL`, first.JobID) != 1 ||
			requests.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId"=? AND phase='QUARANTINED' AND "providerStarted" AND "supersededAt" IS NULL`, second.JobID) != 1 {
			t.Fatal("re-upgrade changed the superseded or quarantined attempt")
		}
		checkRollbackReservations(requests)
		return
	}
	if requests.mustCount(`SELECT COUNT(*) FROM "Job"`) != 2 || requests.mustCount(`SELECT COUNT(*) FROM "MobileRequest"`) != 2 || requests.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt"`) != 2 {
		t.Fatal("restart, replay, or quarantine created duplicate job or request rows")
	}
	if document := requests.mustDocument(); !reflect.DeepEqual(document, afterFirstDocument) {
		t.Fatal("restart or the interrupted provider changed the committed document")
	}
	if versions := requests.mustVersions(); !reflect.DeepEqual(versions, afterFirstVersions) {
		t.Fatal("restart or the interrupted provider changed document history")
	}
	if requests.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId" = ? AND "phase" = 'SUCCEEDED' AND "supersededAt" IS NOT NULL`, first.JobID) != 1 {
		t.Fatal("the successful attempt did not retain its superseded history")
	}

	// Age both outcomes while Next is offline. Startup launches the real
	// asynchronous sweep, so wait for deletion before testing public replay.
	restarted.stop(t)
	if !restarted.exited() {
		t.Fatal("cannot restart while the previous executor is alive")
	}
	database.Exec(`UPDATE "Job" SET "finishedAt" = ? WHERE id IN (?, ?)`, "2001-01-01T00:00:00.000Z", first.JobID, second.JobID)
	startFullstackNext(t, root, database.DatabaseURL(), fixture, goURL, publicProxy.URL, fakeAI, dataDir, nextPort)
	deadline := time.Now().Add(10 * time.Second)
	for requests.mustCount(`SELECT COUNT(*) FROM "Job"`) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("startup sweep did not remove both expired jobs")
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, check := range []struct {
		key, revision, code string
		status              int
	}{
		{firstKey, fixture.OriginalRevision, "regeneration_expired", http.StatusGone},
		{secondKey, secondRevision, "regeneration_expired", http.StatusGone},
		{firstKey, secondRevision, "conflict", http.StatusConflict},
		{"fullstack-key-0004", secondRevision, "conflict", http.StatusConflict},
	} {
		response := fullstackRequest(t, client, publicProxy.URL, requests, http.MethodPost, requests.startTarget(fixture.UnitID), startRegenerationRequest{
			UnitID: fixture.UnitID, ExpectedDocumentRevision: check.revision,
		}, check.key)
		fullstackCheckHeaders(t, response)
		requests.assertNoProjectionLeaks(response)
		var body errorResponse
		if response.status != check.status || json.Unmarshal(response.body, &body) != nil || body.Error.Code != check.code {
			t.Fatalf("after sweep got HTTP %d, want %d (%s)", response.status, check.status, check.code)
		}
	}
	if fakeAI.calls.Load() != 2 || len(requests.mustJobs()) != 0 || requests.mustCount(`SELECT COUNT(*) FROM "MobileRequest"`) != 2 ||
		requests.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt"`) != 2 ||
		!reflect.DeepEqual(requests.mustDocument(), afterFirstDocument) || !reflect.DeepEqual(requests.mustVersions(), afterFirstVersions) {
		t.Fatal("post-sweep replay changed durable state or repeated provider work")
	}

	snapshot := observations.current()
	if snapshot.requests == 0 || !snapshot.authorizationSeen || snapshot.cookieSeen || snapshot.internalHeaderSeen {
		t.Fatalf("unexpected full-stack bridge credential observation: %+v", snapshot)
	}
	if snapshot.forwardedHost != strings.TrimPrefix(publicProxy.URL, "https://") || snapshot.forwardedProto != "https" {
		t.Fatalf("full-stack bridge forwarded host/proto = %q/%q", snapshot.forwardedHost, snapshot.forwardedProto)
	}
}

func checkDocumentAI(t *testing.T, client *http.Client, origin string, h *regenerationMixedHarness, fake *fullstackFakeAI, restart func(string)) {
	t.Helper()
	do := func(method, path string, body any, key string) regenerationMixedResponse {
		response, err := regenerationMixedDo(client, origin, method, path, body, h.publicHeaders(key))
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	app, err := h.database.Store.GetApplication(t.Context(), h.ready.ApplicationID, h.ready.ProfileID)
	if err != nil {
		t.Fatal(err)
	}
	for i, kind := range []string{"COVER_LETTER", "RESUME", "RESUME"} {
		path := strings.Replace(h.documentTarget(), "/RESUME?", "/"+kind+"/ai?", 1)
		body := map[string]any{"operation": "generate", "expectedApplicationRevision": app.UpdatedAt, "original": nil}
		if i > 0 {
			doc := h.mustDocument()
			body["operation"] = "refine"
			body["request"] = "Shorten the summary"
			body["original"] = map[string]any{"id": doc.ID, "revision": doc.UpdatedAt}
		}
		key := fmt.Sprintf("document-ai-request-%d", i)
		start := do("POST", path, body, key)
		var result documentAIStatus
		if start.status != 202 || json.Unmarshal(start.body, &result) != nil || result.JobID == "" {
			t.Fatalf("start %d: %d %s", i, start.status, start.body)
		}
		statusPath := strings.Replace(path, "/ai?", "/ai/"+result.JobID+"?", 1)
		if i == 2 && fake.scenario == "ai-restart" {
			restart(result.JobID)
		}
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
			response := do("GET", statusPath, nil, "")
			if response.status != 200 || json.Unmarshal(response.body, &result) != nil {
				t.Fatalf("status %d: %d", i, response.status)
			}
			if result.Status != "RUNNING" && result.Status != "QUEUED" {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		want := "DONE"
		if i == 2 {
			want = "UNKNOWN"
		}
		if result.Status != want {
			t.Fatalf("job %d: got %s, want %s", i, result.Status, want)
		}
		lookup, err := h.database.Store.DocumentAIReceipt(t.Context(), domain.DocumentJobScope{
			ProfileID: h.ready.ProfileID, ApplicationID: h.ready.ApplicationID, Kind: domain.DocumentKind(kind), TokenID: h.ready.TokenID,
		}, key, time.Now().UTC())
		if err != nil || lookup.JobID != result.JobID || lookup.Status != want {
			t.Fatalf("standalone recovery of bridge receipt %d: %s, %v", i, lookup.Status, err)
		}
		replay := do("POST", path, body, key)
		var repeated documentAIStatus
		if replay.status != 200 || replay.header.Get("Idempotency-Replayed") != "true" || json.Unmarshal(replay.body, &repeated) != nil || repeated != result {
			t.Fatalf("invalid replay %d: %d", i, replay.status)
		}
		if i == 2 && do("POST", path, body, "document-ai-new-key").status != 409 {
			t.Fatal("quarantined request was repeated")
		}
	}
	unit, ok := regenerationMixedUnit(h.mustDocument().Units, h.ready.UnitID)
	if !ok || unit.Text != "Revised summary." || fake.calls.Load() != 3 ||
		h.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "phase"='SUCCEEDED'`) != 2 ||
		h.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "phase"='QUARANTINED'`) != 1 {
		t.Fatal("unexpected AI effects")
	}
}

func checkProviderOutcome(t *testing.T, client *http.Client, origin string, h *regenerationMixedHarness, fake *fullstackFakeAI) {
	t.Helper()
	f := h.ready
	before := h.mustDocument()
	const key = "provider-outcome-0001"
	start, _ := fullstackStart(t, client, origin, h, f, key, f.OriginalRevision, http.StatusAccepted, false)
	result := fullstackWaitStatus(t, client, origin, h, regenerationMixedLocation(f, start.JobID), start.JobID, func(p regenerationProjection) bool {
		return p.Status == "DONE" || p.Status == "FAILED"
	})
	replay, _ := fullstackStart(t, client, origin, h, f, key, f.OriginalRevision, http.StatusOK, true)
	if !reflect.DeepEqual(result, replay) {
		t.Fatal("provider outcome changed on replay")
	}
	if fake.scenario == "correction" {
		if result.Status != "DONE" || fake.calls.Load() != 2 || !fake.corrected.Load() ||
			len(h.mustVersions()) != 1 || !reflect.DeepEqual(h.mustDocument().Units, regenerationMixedWithRewrite(f.OriginalUnits, f.UnitID, f.RewrittenText)) {
			t.Fatalf("expected one schema correction and one rewrite, got %s after %d calls", result.Status, fake.calls.Load())
		}
	} else {
		if result.Status != "FAILED" || result.OutcomeUnknown == nil || !*result.OutcomeUnknown || result.Retryable == nil || *result.Retryable ||
			result.Error == nil || *result.Error != regenerationMixedOutcomeUnknown || result.Outcome != nil ||
			h.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE "jobId"=? AND "phase"='QUARANTINED' AND "providerStarted"=TRUE`, start.JobID) != 1 {
			t.Fatalf("expected quarantine, got %s after %d calls", result.Status, fake.calls.Load())
		}
		if fake.scenario == "timeout" {
			select {
			case elapsed := <-fake.timeoutElapsed:
				if elapsed < 4*time.Second || elapsed > 8*time.Second {
					t.Fatalf("unexpected disconnect time for 5s timeout: %s", elapsed)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timeout did not close the provider connection")
			}
		}
		conflict := fullstackRequest(t, client, origin, h, http.MethodPost, h.startTarget(f.UnitID), startRegenerationRequest{
			UnitID: f.UnitID, ExpectedDocumentRevision: f.OriginalRevision,
		}, "provider-outcome-0002")
		if conflict.status != http.StatusConflict || fake.calls.Load() != 1 || !reflect.DeepEqual(before, h.mustDocument()) || len(h.mustVersions()) != 0 {
			t.Fatalf("expected one provider call, no writes and fresh-key conflict, got %d calls and HTTP %d", fake.calls.Load(), conflict.status)
		}
	}
	if h.mustCount(`SELECT COUNT(*) FROM "MobileRegenerationAttempt"`) != 1 || len(h.mustJobs()) != 1 || len(h.mustBindings(start.JobID)) != 1 {
		t.Fatal("expected one attempt, job and binding")
	}
}

func testCustomSectionsHTTPS(t *testing.T, client *http.Client, origin string, requests *regenerationMixedHarness, scope string) {
	t.Helper()
	path := "/api/mobile/v1/profile/custom-sections" + scope
	type payload = map[string]any
	create := func(key string, body payload) string {
		t.Helper()
		var id string
		for _, expected := range []string{"", "true"} {
			r := fullstackRequest(t, client, origin, requests, "POST", path, body, "custom-https-"+key)
			var result map[string]string
			if r.status != 200 || json.Unmarshal(r.body, &result) != nil || result["id"] == "" ||
				(id != "" && id != result["id"]) || r.header.Get("Idempotency-Replayed") != expected {
				t.Fatalf("custom %s: HTTP %d", key, r.status)
			}
			id = result["id"]
		}
		return id
	}
	id := create("new", payload{"action": "CREATE", "title": "Mentoring", "format": "ENTRIES", "countsAs": "EXTRA_ACTIVITIES"})
	list := func() bool {
		t.Helper()
		res := fullstackRequest(t, client, origin, requests, "GET", path, nil, "")
		var data struct {
			ProfileID string                 `json:"profileId"`
			Sections  []domain.CustomHeading `json:"sections"`
		}
		if res.status != 200 || json.Unmarshal(res.body, &data) != nil || data.ProfileID != requests.ready.ProfileID {
			t.Fatalf("custom list: HTTP %d", res.status)
		}
		for _, h := range data.Sections {
			if h.ID == id {
				return true
			}
		}
		return false
	}
	read := func(count int) domain.CustomSection {
		t.Helper()
		r := fullstackRequest(t, client, origin, requests, "GET", path+"&sectionId="+id, nil, "")
		var data struct {
			Section domain.CustomSection `json:"section"`
		}
		if r.status != 200 || json.Unmarshal(r.body, &data) != nil || data.Section.ID != id || len(data.Section.Items) != count {
			t.Fatalf("custom detail: HTTP %d, expected %d items", r.status, count)
		}
		return data.Section
	}
	change := func(key string, body payload) {
		t.Helper()
		replayFullstackWrite(t, client, origin, requests, path, body, "custom-https-"+key)
	}
	if !list() {
		t.Fatal("custom section absent")
	}
	change("save", payload{"action": "SAVE", "sectionId": id, "revision": read(0).Revision, "title": "Outreach", "countsAs": "EDUCATION"})
	first := create("first", payload{"action": "CREATE_ITEM", "sectionId": id, "revision": read(0).Revision, "title": "First"})
	second := create("second", payload{"action": "CREATE_ITEM", "sectionId": id, "revision": read(1).Revision, "title": "Second"})
	section := read(2)
	item := section.Items[1]
	item.Details, item.OnResumes = "One\nTwo", false
	change("edit", payload{"action": "SAVE_ITEM", "sectionId": id, "revision": section.Revision, "item": item})
	change("order", payload{"action": "REORDER", "sectionId": id, "revision": read(2).Revision, "ids": []string{second, first}})
	section = read(2)
	if section.Title != "Outreach" || section.CountsAs != "EDUCATION" || !reflect.DeepEqual(section.Items[0], item) {
		t.Fatal("custom metadata or order changed")
	}
	removal := payload{"action": "REMOVE_ITEM", "sectionId": id, "revision": section.Revision, "item": item}
	change("item-delete", removal)
	read(1)
	removal["action"] = "RESTORE_ITEM"
	change("item-delete", removal)
	section = read(2)
	if !reflect.DeepEqual(section.Items[1], item) {
		t.Fatal("item Undo did not append original item")
	}
	change("delete", payload{"action": "REMOVE", "section": section})
	if list() {
		t.Fatal("section still visible after removal")
	}
	change("delete", payload{"action": "RESTORE", "section": section})
	restored := read(2)
	if !reflect.DeepEqual(section.CustomHeading, restored.CustomHeading) || !reflect.DeepEqual(section.Items, restored.Items) {
		t.Fatal("incomplete custom section Undo")
	}
}

func testEntryOrderHTTPS(t *testing.T, client *http.Client, origin string, requests *regenerationMixedHarness, scope string) {
	t.Helper()
	for _, section := range []string{"experience", "projects", "education"} {
		path := "/api/mobile/v1/profile/entry-order" + scope + "&section=" + section
		read := func() domain.EntryOrder {
			t.Helper()
			r := fullstackRequest(t, client, origin, requests, "GET", path, nil, "")
			fullstackCheckHeaders(t, r)
			var state domain.EntryOrder
			if r.status != 200 || json.Unmarshal(r.body, &state) != nil || state.ProfileID != requests.ready.ProfileID || string(state.Section) != section || len(state.Items) == 0 || !draftRevision.MatchString(state.Revision) {
				t.Fatalf("%s order: HTTP %d", section, r.status)
			}
			return state
		}
		before := read()
		ids := make([]string, len(before.Items))
		for i, row := range before.Items {
			ids[len(ids)-i-1] = row.ID
		}
		key := "https-order-" + section
		manual := map[string]any{"order": "manual", "revision": before.Revision, "ids": ids}
		replayFullstackWrite(t, client, origin, requests, path, manual, key)
		saved := read()
		if saved.Order != "manual" || len(saved.Items) != len(ids) || saved.Revision == before.Revision {
			t.Fatal("manual order not saved")
		}
		for i, item := range saved.Items {
			if item.ID != ids[i] {
				t.Fatal("wrong manual order")
			}
		}
		replayFullstackWrite(t, client, origin, requests, path, map[string]string{"order": "date", "revision": saved.Revision}, key+"-date")
		r := fullstackRequest(t, client, origin, requests, "POST", path, manual, key)
		dated := read()
		if r.status != 204 || r.header.Get("Idempotency-Replayed") != "true" || dated.Order != "date" || dated.Revision == saved.Revision {
			t.Fatal("delayed retry changed order")
		}
	}
}

func testReferencesHTTPS(t *testing.T, client *http.Client, origin string, requests *regenerationMixedHarness, scope string) {
	t.Helper()
	path := "/api/mobile/v1/profile/references" + scope
	read := func() []domain.Reference {
		t.Helper()
		r := fullstackRequest(t, client, origin, requests, "GET", path, nil, "")
		fullstackCheckHeaders(t, r)
		var page domain.ReferencePage
		if r.status != 200 || json.Unmarshal(r.body, &page) != nil || page.NextCursor != nil || page.ProfileID != requests.ready.ProfileID {
			t.Fatalf("references: HTTP %d", r.status)
		}
		return page.Items
	}
	before := read()
	var id string
	for _, expected := range []string{"", "true"} {
		r := fullstackRequest(t, client, origin, requests, "POST", path, map[string]string{"action": "CREATE"}, "https-reference-add")
		var result map[string]string
		if r.status != 200 || json.Unmarshal(r.body, &result) != nil || result["id"] == "" || (id != "" && result["id"] != id) || r.header.Get("Idempotency-Replayed") != expected {
			t.Fatalf("reference create: HTTP %d", r.status)
		}
		id = result["id"]
	}
	rows := read()
	if len(rows) != len(before)+1 || rows[len(before)].ID != id {
		t.Fatal("new reference was not appended once")
	}
	ref := rows[len(before)]
	ref.Name, ref.Relation, ref.Company = "Zoë", "Former supervisor", "Print studio"
	ref.Phone, ref.Email = "+1 555 0100 ext. 24", "zoe+work@example.test"
	change := func(action, key string) {
		t.Helper()
		replayFullstackWrite(t, client, origin, requests, path, map[string]any{"action": action, "entry": ref}, "https-reference-"+key)
	}
	verify := func() {
		t.Helper()
		current := read()
		if len(current) != len(rows) || !current[len(before)].Revision.After(ref.Revision) {
			t.Fatal("reference revision did not advance")
		}
		ref.Revision = current[len(before)].Revision
		if ref != current[len(before)] {
			t.Fatal("reference fields changed")
		}
	}
	change("SAVE", "edit")
	verify()
	change("REMOVE", "remove")
	if !reflect.DeepEqual(read(), before) {
		t.Fatal("reference removal changed other contacts")
	}
	change("RESTORE", "remove")
	verify()
}

func testResumeEntriesHTTPS(t *testing.T, client *http.Client, origin string, requests *regenerationMixedHarness, scope string) {
	t.Helper()
	for _, section := range []string{"certifications", "publications"} {
		path := "/api/mobile/v1/profile/" + section + scope
		key := "https-" + section
		read := func() []domain.ResumeEntry {
			t.Helper()
			r := fullstackRequest(t, client, origin, requests, "GET", path, nil, "")
			var page domain.ResumeEntryPage
			if r.status != 200 || json.Unmarshal(r.body, &page) != nil || page.ProfileID != requests.ready.ProfileID || page.NextCursor != nil {
				t.Fatalf("%s page: %d", section, r.status)
			}
			return page.Items
		}
		create := func(suffix string) string {
			t.Helper()
			var id string
			for _, expected := range []string{"", "true"} {
				r := fullstackRequest(t, client, origin, requests, "POST", path, map[string]string{"action": "CREATE"}, key+suffix)
				var result map[string]string
				if r.status != 200 || json.Unmarshal(r.body, &result) != nil || result["id"] == "" ||
					(id != "" && id != result["id"]) || r.header.Get("Idempotency-Replayed") != expected {
					t.Fatalf("%s create: %d", section, r.status)
				}
				id = result["id"]
			}
			return id
		}
		a, b := create("-a"), create("-b")
		items := read()
		if len(items) < 2 || items[0].ID != b || items[1].ID != a || !items[0].OnResumes {
			t.Fatalf("%s create order", section)
		}
		item := items[0]
		item.Link, item.OnResumes = "https://example.org/print", false
		if section == "certifications" {
			year := 2023
			item.Name, item.Issuer, item.CredentialID, item.Year = "Print", "Studio", "A-1", &year
		} else {
			item.Citation = "**Print**\n*Second edition*"
		}
		change := func(action string, entry domain.ResumeEntry, suffix string) {
			t.Helper()
			replayFullstackWrite(t, client, origin, requests, path, map[string]any{"action": action, "entry": entry}, key+suffix)
		}
		change("SAVE", item, "-save")
		ids := make([]string, len(items))
		for i, row := range items {
			ids[i] = row.ID
		}
		order := append([]string{}, ids...)
		order[0], order[1] = a, b
		replayFullstackWrite(t, client, origin, requests, path, map[string]any{"action": "REORDER", "previousIds": ids, "ids": order}, key+"-order")
		moved := read()
		if moved[0].ID != a || !moved[1].Revision.After(item.Revision) {
			t.Fatalf("%s reorder", section)
		}
		item.Revision = moved[1].Revision
		if !reflect.DeepEqual(item, moved[1]) {
			t.Fatalf("%s changed during reorder", section)
		}
		change("REMOVE", item, "-remove")
		if len(read()) != len(items)-1 {
			t.Fatalf("%s removal failed", section)
		}
		change("RESTORE", item, "-remove")
		restored := read()
		last := restored[len(restored)-1]
		if !last.Revision.After(item.Revision) {
			t.Fatal("restore did not advance revision")
		}
		item.Revision = last.Revision
		if len(restored) != len(items) || !reflect.DeepEqual(item, last) {
			t.Fatalf("%s incomplete restore", section)
		}
	}
}

func testProfileEntriesHTTPS(t *testing.T, client *http.Client, origin string, requests *regenerationMixedHarness, scope string) {
	t.Helper()
	for _, section := range []string{"projects", "education"} {
		path := "/api/mobile/v1/profile/" + section + scope
		key := "https-profile-" + section
		var id string
		for _, replay := range []string{"", "true"} {
			r := fullstackRequest(t, client, origin, requests, "POST", path, map[string]string{"action": "CREATE"}, key+"-create")
			var result map[string]string
			if r.status != 200 || json.Unmarshal(r.body, &result) != nil || result["id"] == "" || (id != "" && result["id"] != id) || r.header.Get("Idempotency-Replayed") != replay {
				t.Fatalf("%s create: %d", section, r.status)
			}
			id = result["id"]
		}
		read := func() domain.ProfileEntry {
			t.Helper()
			r := fullstackRequest(t, client, origin, requests, "GET", path, nil, "")
			var page domain.ProfileEntryPage
			if r.status != 200 || json.Unmarshal(r.body, &page) != nil || page.ProfileID != requests.ready.ProfileID {
				t.Fatalf("%s read: %d", section, r.status)
			}
			for _, entry := range page.Items {
				if entry.ID == id {
					return entry
				}
			}
			return domain.ProfileEntry{}
		}
		item := read()
		if item.ID != id {
			t.Fatalf("missing new %s", section)
		}
		year := 2021
		item.StartYear = &year
		if section == "projects" {
			item.Name, item.Link, item.Bullets = "Prints", "https://example.org/prints", "One\nTwo"
		} else {
			item.Degree, item.School, item.Notes = "BA", "Art school", "Fine art\nPrinting"
		}
		replayFullstackWrite(t, client, origin, requests, path, map[string]any{"action": "SAVE", "entry": item}, key+"-save")
		saved := read()
		if saved.Revision.Equal(item.Revision) {
			t.Fatal("entry clock did not advance")
		}
		item.Revision = saved.Revision
		if !reflect.DeepEqual(item, saved) {
			t.Fatalf("changed %s fields", section)
		}
		if section == "projects" {
			replayFullstackWrite(t, client, origin, requests, path, map[string]any{"action": "ATTACH", "entry": item, "name": "Sketch"}, key+"-attach")
			item = read()
			if len(item.SkillIDs) != 1 {
				t.Fatal("missing project evidence")
			}
			skill := item.SkillIDs[0]
			for _, attached := range []bool{false, true} {
				replayFullstackWrite(t, client, origin, requests, path, map[string]any{"action": "LINK", "entry": item, "skillId": skill, "attached": attached}, fmt.Sprintf("%s-link-%t", key, attached))
				item = read()
				if (len(item.SkillIDs) == 1) != attached {
					t.Fatal("incorrect project links")
				}
			}
		}
		body := map[string]any{"action": "REMOVE", "entry": item}
		replayFullstackWrite(t, client, origin, requests, path, body, key+"-remove")
		if read().ID != "" {
			t.Fatalf("%s still present", section)
		}
		body["action"] = "RESTORE"
		replayFullstackWrite(t, client, origin, requests, path, body, key+"-remove")
		restored := read()
		if !restored.Revision.After(item.Revision) {
			t.Fatal("restore did not advance revision")
		}
		item.Revision = restored.Revision
		if !reflect.DeepEqual(item, restored) {
			t.Fatalf("incomplete %s restoration", section)
		}
	}
}

func testExperienceHTTPS(t *testing.T, client *http.Client, origin string, requests *regenerationMixedHarness, scope string) {
	t.Helper()
	target := "/api/mobile/v1/profile/experience/manage" + scope
	var id string
	for _, replay := range []string{"", "true"} {
		res := fullstackRequest(t, client, origin, requests, "POST", target, map[string]any{"action": "CREATE", "volunteering": false}, "https-create-experience")
		var result map[string]string
		if res.status != 200 || json.Unmarshal(res.body, &result) != nil || result["id"] == "" || (id != "" && id != result["id"]) || res.header.Get("Idempotency-Replayed") != replay {
			t.Fatalf("create role or replay: %d", res.status)
		}
		id = result["id"]
	}
	read := func() domain.ExperienceDetails {
		t.Helper()
		res := fullstackRequest(t, client, origin, requests, "GET", target+"&id="+id, nil, "")
		var state domain.ExperienceDetails
		if res.status != 200 || json.Unmarshal(res.body, &state) != nil || state.Entry.ID != id || state.ProfileID != requests.ready.ProfileID {
			t.Fatalf("role details: %d", res.status)
		}
		return state
	}
	state := read()
	replayFullstackWrite(t, client, origin, requests, target, map[string]any{"action": "VOLUNTEER", "id": id, "revision": state.Entry.Revision, "volunteering": true}, "https-volunteer-experience")
	state = read()
	replayFullstackWrite(t, client, origin, requests, target, map[string]any{"action": "ATTACH", "id": id, "revision": state.Entry.Revision, "skillIds": state.SkillIDs, "name": "Sketch"}, "https-attach-experience")
	state = read()
	if !state.Entry.Volunteering || len(state.SkillIDs) != 1 {
		t.Fatal("missing volunteer evidence")
	}
	skill := state.SkillIDs[0]
	for _, attached := range []bool{false, true} {
		replayFullstackWrite(t, client, origin, requests, target, map[string]any{"action": "LINK", "id": id, "revision": state.Entry.Revision, "skillIds": state.SkillIDs, "skillId": skill, "attached": attached}, fmt.Sprintf("https-link-experience-%t", attached))
		state = read()
		if (len(state.SkillIDs) == 1) != attached {
			t.Fatal("wrong skill link state")
		}
	}
	body := map[string]any{"action": "REMOVE", "entry": state.Entry, "skillIds": state.SkillIDs}
	replayFullstackWrite(t, client, origin, requests, target, body, "https-remove-experience")
	if res := fullstackRequest(t, client, origin, requests, "GET", target+"&id="+id, nil, ""); res.status != 404 {
		t.Fatalf("removed role read: %d", res.status)
	}
	body["action"] = "RESTORE"
	replayFullstackWrite(t, client, origin, requests, target, body, "https-remove-experience")
	after := read()
	if !after.Entry.Volunteering || len(after.SkillIDs) != 1 || after.SkillIDs[0] != skill {
		t.Fatal("missing restored evidence")
	}
}

func testProfileManagementHTTPS(t *testing.T, client *http.Client, origin string, requests *regenerationMixedHarness, source string) {
	t.Helper()
	change := func(id, key string, body map[string]any) string {
		t.Helper()
		path := "/api/mobile/v1/profiles/manage?profileId=" + id
		r := fullstackRequest(t, client, origin, requests, "GET", path, nil, "")
		fullstackCheckHeaders(t, r)
		var view domain.ProfileManagement
		if r.status != 200 || json.Unmarshal(r.body, &view) != nil || view.ProfileID != id {
			t.Fatalf("management read %s: %d", key, r.status)
		}
		body["revision"] = view.Revision
		var selected string
		for _, expected := range []string{"", "true"} {
			r := fullstackRequest(t, client, origin, requests, "POST", path, body, "https-profile-"+key)
			var result map[string]string
			if r.status != 200 || r.header.Get("Idempotency-Replayed") != expected || json.Unmarshal(r.body, &result) != nil || result["profileId"] == "" || selected != "" && result["profileId"] != selected {
				t.Fatalf("management %s replay %q: %d", key, expected, r.status)
			}
			selected = result["profileId"]
		}
		return selected
	}
	empty := change(source, "empty", map[string]any{"action": "CREATE", "name": "Empty", "levels": domain.ProfileLevels{From: "mid", To: "lead"}})
	copyID := change(source, "copy", map[string]any{"action": "COPY", "name": "Copy"})
	if empty == source || copyID == source || copyID == empty || change(copyID, "rename", map[string]any{"action": "RENAME", "name": "New copy"}) != copyID {
		t.Fatal("unexpected profile selection")
	}
	for i, id := range []string{empty, copyID} {
		if change(id, fmt.Sprintf("delete-%d", i), map[string]any{"action": "DELETE", "confirm": true}) == id {
			t.Fatal("deleted profile selected")
		}
	}
}

func replayFullstackWrite(t *testing.T, client *http.Client, origin string, requests *regenerationMixedHarness, target string, body any, key string) {
	t.Helper()
	for _, expected := range []string{"", "true"} {
		res := fullstackRequest(t, client, origin, requests, "POST", target, body, key)
		if res.status != 204 || res.header.Get("Idempotency-Replayed") != expected {
			t.Fatalf("%s: expected save with replay=%q, got HTTP %d", key, expected, res.status)
		}
	}
}

func fullstackRequest(
	t *testing.T,
	client *http.Client,
	origin string,
	requests *regenerationMixedHarness,
	method string,
	target string,
	body any,
	key string,
) regenerationMixedResponse {
	t.Helper()
	response, err := regenerationMixedDo(client, origin, method, target, body, requests.publicHeaders(key))
	if err != nil {
		t.Fatalf("full-stack public %s request: %v", method, err)
	}
	return response
}

func fullstackCheckHeaders(t *testing.T, response regenerationMixedResponse) {
	t.Helper()
	if response.header.Get("Cache-Control") != "private, no-store" ||
		response.header.Get("X-Content-Type-Options") != "nosniff" ||
		response.header.Get("X-Frame-Options") != "DENY" {
		t.Fatal("full-stack response omitted the public safety headers")
	}
	for _, name := range []string{
		"Authorization", "Set-Cookie", "X-Dossier-Internal-Timestamp",
		"X-Dossier-Internal-Nonce", "X-Dossier-Internal-Signature",
	} {
		if response.header.Get(name) != "" {
			t.Fatalf("full-stack response leaked %s", name)
		}
	}
}

func fullstackStart(
	t *testing.T,
	client *http.Client,
	origin string,
	requests *regenerationMixedHarness,
	fixture regenerationMixedReady,
	key string,
	revision string,
	wantStatus int,
	wantReplay bool,
) (regenerationProjection, regenerationMixedResponse) {
	t.Helper()
	response := fullstackRequest(t, client, origin, requests, http.MethodPost, requests.startTarget(fixture.UnitID), startRegenerationRequest{
		UnitID:                   fixture.UnitID,
		ExpectedDocumentRevision: revision,
	}, key)
	if response.status != wantStatus {
		t.Fatalf("full-stack start status = %d, want %d", response.status, wantStatus)
	}
	fullstackCheckHeaders(t, response)
	projection := requests.decodeProjection(response)
	if response.header.Get("Location") != regenerationMixedLocation(fixture, projection.JobID) {
		t.Fatal("full-stack start returned an incorrect public Location")
	}
	replayed := response.header.Get("Idempotency-Replayed") == "true"
	if replayed != wantReplay || (!wantReplay && response.header.Get("Idempotency-Replayed") != "") {
		t.Fatalf("full-stack Idempotency-Replayed = %q, want %t", response.header.Get("Idempotency-Replayed"), wantReplay)
	}
	return projection, response
}

func fullstackWaitStatus(
	t *testing.T,
	client *http.Client,
	origin string,
	requests *regenerationMixedHarness,
	location string,
	jobID string,
	terminal func(regenerationProjection) bool,
) regenerationProjection {
	t.Helper()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		response := fullstackRequest(t, client, origin, requests, http.MethodGet, location, nil, "")
		if response.status != http.StatusOK {
			t.Fatalf("full-stack status GET = %d, want 200", response.status)
		}
		fullstackCheckHeaders(t, response)
		projection := requests.decodeProjection(response)
		if projection.JobID != jobID {
			t.Fatal("full-stack status returned a different job")
		}
		if terminal(projection) {
			return projection
		}
		if projection.Status != "QUEUED" && projection.Status != "RUNNING" {
			t.Fatalf("full-stack job reached unexpected status %s while waiting", projection.Status)
		}
		select {
		case <-deadline.C:
			t.Fatal("bounded full-stack terminal-status wait expired")
		case <-ticker.C:
		}
	}
}

type fullstackBridgeSnapshot struct {
	requests           int
	cookieSeen         bool
	internalHeaderSeen bool
	authorizationSeen  bool
	forwardedHost      string
	forwardedProto     string
}

type fullstackBridgeObservations struct {
	mu       sync.Mutex
	snapshot fullstackBridgeSnapshot
}

func (o *fullstackBridgeObservations) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		o.mu.Lock()
		o.snapshot.requests++
		o.snapshot.cookieSeen = o.snapshot.cookieSeen || request.Header.Get("Cookie") != ""
		o.snapshot.authorizationSeen = o.snapshot.authorizationSeen || request.Header.Get("Authorization") != ""
		for _, name := range []string{"X-Dossier-Internal-Timestamp", "X-Dossier-Internal-Nonce", "X-Dossier-Internal-Signature"} {
			o.snapshot.internalHeaderSeen = o.snapshot.internalHeaderSeen || request.Header.Get(name) != ""
		}
		o.snapshot.forwardedHost = request.Header.Get("X-Forwarded-Host")
		o.snapshot.forwardedProto = request.Header.Get("X-Forwarded-Proto")
		o.mu.Unlock()
		next.ServeHTTP(writer, request)
	})
}

func (o *fullstackBridgeObservations) current() fullstackBridgeSnapshot {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.snapshot
}
