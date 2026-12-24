//go:build integration

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fullstackProcess struct {
	name    string
	cmd     *exec.Cmd
	done    chan struct{}
	exitErr error
	stdout  bytes.Buffer
	stderr  bytes.Buffer
}

func startFullstackProcess(t *testing.T, name, root string, environment []string, arguments ...string) *fullstackProcess {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("locate Node for %s: %v", name, err)
	}
	process := &fullstackProcess{name: name, done: make(chan struct{})}
	process.cmd = exec.Command(node, arguments...)
	process.cmd.Dir = root
	process.cmd.Env = environment
	process.cmd.Stdout = &process.stdout
	process.cmd.Stderr = &process.stderr
	if err := process.cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", name, err)
	}
	go func() {
		process.exitErr = process.cmd.Wait()
		close(process.done)
	}()
	t.Cleanup(func() { process.stop(t) })
	return process
}

func (p *fullstackProcess) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *fullstackProcess) kill() error {
	if p.exited() {
		return p.exitErr
	}
	if runtime.GOOS == "windows" {
		return exec.Command("taskkill", "/PID", strconv.Itoa(p.cmd.Process.Pid), "/T", "/F").Run()
	}
	return p.cmd.Process.Kill()
}

func (p *fullstackProcess) waitExit(timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-p.done:
		return p.exitErr
	case <-timer.C:
		return fmt.Errorf("bounded %s exit wait expired", p.name)
	}
}

func (p *fullstackProcess) stop(t *testing.T) {
	t.Helper()
	if p.exited() {
		return
	}
	if err := p.kill(); err != nil && !p.exited() {
		t.Errorf("stop %s: %v", p.name, err)
		return
	}
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		t.Errorf("%s remained after bounded cleanup", p.name)
	}
}

func (p *fullstackProcess) diagnostic(fixture regenerationMixedReady, databaseURL string) string {
	// Reuse the mixed journey's credential and document-text redaction.
	sanitizer := regenerationMixedProcess{databaseURL: databaseURL, ready: fixture}
	value := sanitizer.sanitized(strings.TrimSpace(p.stdout.String() + "\n" + p.stderr.String()))
	if len(value) > 4000 {
		value = value[:4000] + "…"
	}
	return value
}

func startFullstackNext(
	t *testing.T,
	root string,
	databaseURL string,
	fixture regenerationMixedReady,
	goURL string,
	publicOrigin string,
	fake *fullstackFakeAI,
	dataDir string,
	port int,
) *fullstackProcess {
	t.Helper()
	aiURL := fake.server.URL
	timeout := "60"
	if fake.scenario == "timeout" {
		timeout = "5"
	}
	environment := regenerationMixedEnvironment(map[string]string{
		"CI":                             "1",
		"NODE_ENV":                       "production",
		"DATABASE_URL":                   databaseURL,
		"DOSSIER_SECRET":                 testSecret,
		"DOSSIER_PASSWORD":               testPassword,
		"DOSSIER_DATA_DIR":               dataDir,
		"DOSSIER_AI_PROVIDER":            "openai",
		"DOSSIER_AI_URL":                 aiURL + "/v1",
		"DOSSIER_AI_MODEL":               "fake-model",
		"DOSSIER_AI_KEY":                 "fullstack-fake-key",
		"DOSSIER_AI_TIMEOUT_SECONDS":     timeout,
		"DOSSIER_MOBILE_INTERNAL":        "true",
		"DOSSIER_MOBILE_DOCUMENT_WRITES": "true",
		"DOSSIER_MOBILE_AGENT_REVIEW":    "true",
		"DOSSIER_MOBILE_AGENT_PREPARE":   "true",
		"DOSSIER_MOBILE_DOCUMENT_AI":     "true",
		"DOSSIER_MOBILE_PDF_READ":        "true",
		"DOSSIER_MOBILE_GMAIL_READ":      "true",
		"DOSSIER_MOBILE_INBOX_MANAGE":    "true",
		"DOSSIER_MOBILE_POSITION_SEARCH": "true",
		"DOSSIER_MOBILE_GMAIL_DELIVERY":  "true",
		"DOSSIER_MOBILE_POSITION_SCORE":  "true",
		"DOSSIER_MOBILE_GMAIL_DRAFTS":    "true",
		"DOSSIER_MOBILE_GMAIL_REPLY":     "true",
		"DOSSIER_MOBILE_CALENDAR_READ":   "true",
		"DOSSIER_MOBILE_CALENDAR_CREATE": "true",
		"DOSSIER_MOBILE_CALENDAR_CHANGE": "true",
		"DOSSIER_GO_URL":                 goURL,
		"DOSSIER_MOBILE_ORIGIN":          publicOrigin,
		"DOSSIER_TELEMETRY":              "off",
		"DOSSIER_JOBS_SOURCE":            "off",
		"DOSSIER_JOBS_TEST_BASE_URL":     aiURL,
		"DOSSIER_GOOGLE_TEST_BASE_URL":   aiURL,
		"DOSSIER_UPDATES_TEST_BASE_URL":  aiURL,
		"DOSSIER_USAGE_PING_TEST_URL":    aiURL,
		"DOSSIER_TYPESAFE_TEST_BASE_URL": aiURL,
		"DOSSIER_API_URL":                aiURL,
		"HOSTNAME":                       "127.0.0.1",
		"PORT":                           strconv.Itoa(port),
	}, "DOSSIER_TEST_POSTGRES_URL", "TEST_DATABASE_URL", "E2E_DATABASE_URL")
	process := startFullstackProcess(
		t,
		"Next standalone server",
		root,
		environment,
		filepath.Join(root, ".next", "standalone", "server.js"),
	)
	waitFullstackReady(t, process, fmt.Sprintf("http://127.0.0.1:%d/api/health", port), fixture, databaseURL)
	return process
}

func waitFullstackReady(
	t *testing.T,
	process *fullstackProcess,
	healthURL string,
	fixture regenerationMixedReady,
	databaseURL string,
) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	deadline := time.NewTimer(90 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if process.exited() {
			t.Fatalf("%s exited before becoming ready: %v; %s", process.name, process.exitErr, process.diagnostic(fixture, databaseURL))
		}
		response, err := client.Get(healthURL)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return
			}
		}
		select {
		case <-deadline.C:
			t.Fatalf("bounded %s readiness wait expired", process.name)
		case <-ticker.C:
		}
	}
}

func fullstackReservePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve loopback port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("release loopback port: %v", err)
	}
	return port
}

func seedFullstackFixture(t *testing.T, databaseURL string) *regenerationMixedProcess {
	t.Helper()
	process := launchRegenerationSeedProcess(t, databaseURL)
	if err := process.waitExit(30 * time.Second); err != nil {
		_ = process.killAndWait(5 * time.Second)
		_ = process.finish()
		t.Fatalf("full-stack seed helper did not exit cleanly: %v", err)
	}
	if err := process.finish(); err != nil {
		t.Fatalf("full-stack seed helper cleanup: %s", process.sanitized(err.Error()))
	}
	return process
}

type fullstackFakeAI struct {
	scenario       string
	corrected      atomic.Bool
	timeoutElapsed chan time.Duration
	server         *httptest.Server
	answer         string
	calls          atomic.Int64
	secondStarted  chan struct{}
	disconnected   chan struct{}
}

func newFullstackFakeAI(t *testing.T, answer, scenario string) *fullstackFakeAI {
	t.Helper()
	fake := &fullstackFakeAI{answer: answer, scenario: scenario, timeoutElapsed: make(chan time.Duration, 1), secondStarted: make(chan struct{}), disconnected: make(chan struct{})}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serveHTTP))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fullstackFakeAI) serveHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method == http.MethodGet && request.URL.Path == "/health" {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]bool{"ok": true})
		return
	}
	if request.Method == http.MethodGet && request.URL.Path == "/v1/models" {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"object": "list",
			"data":   []any{map[string]any{"id": "fake-model", "object": "model", "created": 0, "owned_by": "fullstack-test"}},
		})
		return
	}
	if request.Method != http.MethodPost || request.URL.Path != "/v1/chat/completions" {
		http.Error(writer, "not found", http.StatusNotFound)
		return
	}
	call := f.calls.Add(1)
	var input struct {
		Messages       []struct{ Role, Content string } `json:"messages"`
		Model          string                           `json:"model"`
		ResponseFormat struct {
			JSONSchema struct {
				Name string `json:"name"`
			} `json:"json_schema"`
		} `json:"response_format"`
	}
	if err := json.NewDecoder(io.LimitReader(request.Body, 4<<20)).Decode(&input); err != nil ||
		input.Model != "fake-model" || (input.ResponseFormat.JSONSchema.Name != "new_text" && f.scenario != "ai" && f.scenario != "ai-restart") ||
		request.Header.Get("Authorization") != "Bearer fullstack-fake-key" || request.Header.Get("Cookie") != "" {
		http.Error(writer, "unsupported fake request", http.StatusBadRequest)
		return
	}
	switch f.scenario {
	case "ai":
		if call == 3 {
			panic(http.ErrAbortHandler)
		}
	case "disconnect":
		// Lose the acknowledgement after receiving the complete request.
		if call == 1 {
			panic(http.ErrAbortHandler)
		}
	case "timeout":
		if call == 1 {
			start := time.Now()
			select {
			case <-request.Context().Done():
				f.timeoutElapsed <- time.Since(start)
			case <-time.After(12 * time.Second):
				http.Error(writer, "missing timeout", http.StatusBadRequest)
			}
			return
		}
	case "unavailable":
		if call == 1 {
			http.Error(writer, "upstream unavailable", http.StatusServiceUnavailable)
			return
		}
	case "correction":
		if n := len(input.Messages); call == 2 && n >= 2 {
			last, prior := input.Messages[n-1], input.Messages[n-2]
			f.corrected.Store(prior.Role == "assistant" && prior.Content == "{}" && last.Role == "user" && strings.Contains(last.Content, "corrected JSON"))
		}
	}
	if f.scenario == "restart" && call == 2 || f.scenario == "ai-restart" && call == 3 {
		close(f.secondStarted)
		select {
		case <-request.Context().Done():
			close(f.disconnected)
		case <-time.After(30 * time.Second):
			http.Error(writer, "interruption deadline expired", http.StatusBadRequest)
		}
		return
	}
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-request.Context().Done():
		return
	}
	content, err := json.Marshal(map[string]string{"text": f.answer})
	if f.scenario == "ai" || f.scenario == "ai-restart" {
		switch input.ResponseFormat.JSONSchema.Name {
		case "cover_letter":
			content = []byte(`{"recipient":"Team","greeting":"Hello,","paragraphs":[{"label":"Opening","text":"Interested in this role."}],"signOff":"Regards,"}`)
		case "refinement":
			content = []byte(`{"reply":"Done.","edits":[{"document":"RESUME","unitId":"summary","text":"Revised summary."}],"tone":null,"declined":false}`)
		}
	}
	if f.scenario == "correction" && call == 1 {
		content = []byte("{}")
	}
	if err != nil {
		http.Error(writer, "encode fake answer", http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(map[string]any{
		"id":      "fullstack-fake",
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   "fake-model",
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]string{"role": "assistant", "content": string(content)},
			"finish_reason": "stop",
		}},
		"usage": map[string]int{"prompt_tokens": 1200, "completion_tokens": 300, "total_tokens": 1500},
	})
}
