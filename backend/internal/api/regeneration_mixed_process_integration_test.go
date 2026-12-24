//go:build integration

package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const regenerationMixedProviderSecret = "mixed-journey-provider-error-secret"

type regenerationMixedReady struct {
	Origin           string                `json:"origin"`
	ControlPath      string                `json:"controlPath"`
	ProfileID        string                `json:"profileId"`
	ApplicationID    string                `json:"applicationId"`
	DocumentID       string                `json:"documentId"`
	Kind             domain.DocumentKind   `json:"kind"`
	UnitID           string                `json:"unitId"`
	OtherUnitID      string                `json:"otherUnitId"`
	UnitLabel        string                `json:"unitLabel"`
	OriginalRevision string                `json:"originalRevision"`
	OriginalUnits    []domain.DocumentUnit `json:"originalUnits"`
	RewrittenText    string                `json:"rewrittenText"`
	PromptVersion    string                `json:"promptVersion"`
	Token            string                `json:"token"`
	TokenID          string                `json:"tokenId"`
}

type regenerationMixedCapture struct {
	Sequence             int    `json:"sequence"`
	Method               string `json:"method"`
	Path                 string `json:"path"`
	RawQuery             string `json:"rawQuery"`
	RawBody              string `json:"rawBody"`
	ContentType          string `json:"contentType"`
	AuthorizationPresent bool   `json:"authorizationPresent"`
	CookiePresent        bool   `json:"cookiePresent"`
	Timestamp            string `json:"timestamp"`
	Nonce                string `json:"nonce"`
	Signature            string `json:"signature"`
}

type regenerationMixedState struct {
	ProviderCalls  int  `json:"providerCalls"`
	AwaitingFinish bool `json:"awaitingFinish"`
	PendingGates   int  `json:"pendingGates"`
	ActiveRequests int  `json:"activeRequests"`
	CaptureCount   int  `json:"captureCount"`
	RouteErrors    int  `json:"routeErrors"`
	Stopping       bool `json:"stopping"`
}

type regenerationMixedCleanup struct {
	ListenerClosed      bool     `json:"listenerClosed"`
	PrismaDisconnected  bool     `json:"prismaDisconnected"`
	EnvironmentRestored bool     `json:"environmentRestored"`
	MocksRestored       bool     `json:"mocksRestored"`
	TimersRestored      bool     `json:"timersRestored"`
	NonceCacheCleared   bool     `json:"nonceCacheCleared"`
	UnfinishedJobs      int      `json:"unfinishedJobs"`
	ActiveRequests      int      `json:"activeRequests"`
	Errors              []string `json:"errors"`
}

type regenerationMixedProcess struct {
	t           *testing.T
	cmd         *exec.Cmd
	done        chan struct{}
	exitErr     error
	stdout      bytes.Buffer
	stderr      bytes.Buffer
	root        string
	tempDir     string
	readyPath   string
	cleanupPath string
	databaseURL string
	ready       regenerationMixedReady
	control     *http.Client
	finishErr   error
	finished    bool
}

func regenerationMixedRandomName(t *testing.T, prefix string) string {
	t.Helper()
	var value [12]byte
	if _, err := rand.Read(value[:]); err != nil {
		t.Fatalf("create mixed helper name: %v", err)
	}
	return prefix + hex.EncodeToString(value[:])
}

func regenerationMixedEnvironment(overrides map[string]string, remove ...string) []string {
	values := make(map[string]string)
	for _, entry := range os.Environ() {
		key, value, found := strings.Cut(entry, "=")
		if found {
			values[key] = value
		}
	}
	for _, key := range remove {
		delete(values, key)
	}
	for key, value := range overrides {
		values[key] = value
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	environment := make([]string, 0, len(keys))
	for _, key := range keys {
		environment = append(environment, key+"="+values[key])
	}
	return environment
}

func startRegenerationMixedProcess(t *testing.T, databaseURL string) *regenerationMixedProcess {
	t.Helper()
	return launchRegenerationExecutor(t, databaseURL, "", false)
}

func launchRegenerationExecutor(t *testing.T, databaseURL, previousReady string, pauseFinish bool) *regenerationMixedProcess {
	t.Helper()
	return launchRegenerationProcess(t, databaseURL, previousReady, pauseFinish, false)
}

func launchRegenerationSeedProcess(t *testing.T, databaseURL string) *regenerationMixedProcess {
	t.Helper()
	return launchRegenerationProcess(t, databaseURL, "", false, true)
}

func launchRegenerationProcess(t *testing.T, databaseURL, previousReady string, pauseFinish, seedOnly bool) *regenerationMixedProcess {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("locate repository root: %v", err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("locate Node for the mixed journey: %v", err)
	}
	temporary := t.TempDir()
	process := &regenerationMixedProcess{
		t:           t,
		done:        make(chan struct{}),
		root:        root,
		tempDir:     temporary,
		readyPath:   filepath.Join(temporary, regenerationMixedRandomName(t, "ready-")+".json"),
		cleanupPath: filepath.Join(temporary, regenerationMixedRandomName(t, "cleanup-")+".json"),
		databaseURL: databaseURL,
	}
	process.cmd = exec.Command(node,
		filepath.Join(root, "node_modules", "vitest", "vitest.mjs"),
		"run",
		"--project", "node",
		"--pool", "threads",
		"--maxWorkers", "1",
		"--no-file-parallelism",
		"--testTimeout", "180000",
		"--hookTimeout", "30000",
		"--silent=passed-only",
		"src/test/regeneration-journey-helper.test.ts",
	)
	process.cmd.Dir = root
	process.cmd.Env = regenerationMixedEnvironment(map[string]string{
		"CI":                                        "1",
		"NODE_ENV":                                  "test",
		"DOSSIER_REGENERATION_JOURNEY_HELPER":       "1",
		"DOSSIER_REGENERATION_JOURNEY_READY":        process.readyPath,
		"DOSSIER_REGENERATION_JOURNEY_CLEANUP":      process.cleanupPath,
		"DOSSIER_REGENERATION_JOURNEY_DATABASE_URL": databaseURL,
		"DOSSIER_REGENERATION_JOURNEY_SECRET":       testSecret,
		"DOSSIER_REGENERATION_JOURNEY_PASSWORD":     testPassword,
		"DOSSIER_REGENERATION_JOURNEY_DATA_DIR":     temporary,
		"DOSSIER_REGENERATION_JOURNEY_RESUME":       previousReady,
		"DOSSIER_REGENERATION_JOURNEY_PAUSE_FINISH": strconv.FormatBool(pauseFinish),
		"DOSSIER_REGENERATION_JOURNEY_SEED_ONLY":    strconv.FormatBool(seedOnly),
	}, "DOSSIER_TEST_POSTGRES_URL", "TEST_DATABASE_URL")
	process.cmd.Stdout = &process.stdout
	process.cmd.Stderr = &process.stderr
	if err := process.cmd.Start(); err != nil {
		t.Fatalf("start mixed Node helper: %v", err)
	}
	go func() {
		process.exitErr = process.cmd.Wait()
		close(process.done)
	}()

	ready, err := process.waitReady(60*time.Second, seedOnly)
	if err != nil {
		_ = process.killAndWait(5 * time.Second)
		t.Fatalf("mixed Node helper did not become ready: %v; %s", err, process.diagnostic())
	}
	process.ready = ready
	if seedOnly {
		return process
	}
	process.control = &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return process
}

func (p *regenerationMixedProcess) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *regenerationMixedProcess) waitReady(timeout time.Duration, seedOnly bool) (regenerationMixedReady, error) {
	var ready regenerationMixedReady
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-p.done:
			if p.exitErr != nil {
				return ready, fmt.Errorf("helper exited before ready: %w", p.exitErr)
			}
			// A seed-only helper can finish before the first ready-file tick.
			if !seedOnly {
				return ready, errors.New("executor exited before becoming ready")
			}
		case <-deadline.C:
			return ready, errors.New("bounded ready-file wait expired")
		case <-ticker.C:
		}
		file, err := os.Open(p.readyPath)
		// Windows can briefly deny a shared open just after the atomic rename.
		if runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(32)) && !p.exited() {
			continue
		}
		if errors.Is(err, os.ErrNotExist) {
			if p.exited() {
				return ready, errors.New("helper exited without a ready file")
			}
			continue
		}
		if err != nil {
			return ready, fmt.Errorf("open ready file: %w", err)
		}
		decoder := json.NewDecoder(io.LimitReader(file, 64*1024))
		decoder.DisallowUnknownFields()
		decodeErr := decoder.Decode(&ready)
		closeErr := file.Close()
		if decodeErr != nil {
			return ready, fmt.Errorf("decode ready file: %w", decodeErr)
		}
		if closeErr != nil {
			return ready, fmt.Errorf("close ready file: %w", closeErr)
		}
		if err := validateRegenerationMixedReady(ready); err != nil {
			return ready, err
		}
		return ready, nil
	}
}

func validateRegenerationMixedReady(ready regenerationMixedReady) error {
	normalized, err := config.NormalizeNextInternalURL(ready.Origin)
	if err != nil || normalized != ready.Origin {
		return errors.New("helper returned an invalid loopback origin")
	}
	parsed, err := url.Parse(ready.Origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("helper origin has an invalid scheme")
	}
	hostname := strings.ToLower(parsed.Hostname())
	if hostname != "127.0.0.1" && hostname != "::1" && hostname != "localhost" {
		return errors.New("helper listener is not loopback")
	}
	if !strings.HasPrefix(ready.ControlPath, "/__mixed-regeneration-") || !strings.HasSuffix(ready.ControlPath, "/") || strings.Contains(ready.ControlPath, "..") {
		return errors.New("helper returned an invalid control path")
	}
	if !auth.ValidTokenPrefix(ready.Token) || ready.TokenID == "" {
		return errors.New("helper returned invalid token metadata")
	}
	if ready.ProfileID == "" || ready.ApplicationID == "" || ready.DocumentID == "" || ready.UnitID == "" || ready.OtherUnitID == "" || ready.UnitLabel == "" || ready.PromptVersion == "" {
		return errors.New("helper returned incomplete fixture metadata")
	}
	if ready.Kind != domain.DocumentKindResume || len(ready.OriginalUnits) != 2 || ready.RewrittenText == "" {
		return errors.New("helper returned an invalid document fixture")
	}
	if _, err := domain.ParseDocumentRevision(ready.OriginalRevision); err != nil {
		return errors.New("helper returned an invalid original revision")
	}
	return nil
}

func (p *regenerationMixedProcess) callControl(method, action string, input, output any) error {
	if p.control == nil {
		return errors.New("helper control client is not ready")
	}
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return fmt.Errorf("encode helper control %s: %w", action, err)
		}
		body = bytes.NewReader(encoded)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	endpoint := strings.TrimSuffix(p.ready.Origin, "/") + p.ready.ControlPath + action
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		// url.Error can contain the random control credential; never return it.
		return fmt.Errorf("create helper control %s request", action)
	}
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := p.control.Do(request)
	if err != nil {
		return fmt.Errorf("helper control %s request failed", action)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 4*1024*1024))
	if err != nil {
		return fmt.Errorf("read helper control %s: %w", action, err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("helper control %s returned status %d", action, response.StatusCode)
	}
	if output != nil {
		decoder := json.NewDecoder(bytes.NewReader(payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(output); err != nil {
			return fmt.Errorf("decode helper control %s: %w", action, err)
		}
	}
	return nil
}

func (p *regenerationMixedProcess) state() (regenerationMixedState, error) {
	var state regenerationMixedState
	err := p.callControl(http.MethodGet, "state", nil, &state)
	return state, err
}

func (p *regenerationMixedProcess) captures() ([]regenerationMixedCapture, error) {
	var result struct {
		Captures []regenerationMixedCapture `json:"captures"`
	}
	if err := p.callControl(http.MethodGet, "captures", nil, &result); err != nil {
		return nil, err
	}
	return result.Captures, nil
}

func (p *regenerationMixedProcess) release(call int, mode string) error {
	return p.callControl(http.MethodPost, "release", map[string]any{"call": call, "mode": mode}, nil)
}

func (p *regenerationMixedProcess) releaseAll() error {
	return p.callControl(http.MethodPost, "release", map[string]any{"all": true, "mode": "failure"}, nil)
}

func (p *regenerationMixedProcess) shutdown() error {
	return p.callControl(http.MethodPost, "shutdown", nil, nil)
}

func (p *regenerationMixedProcess) waitExit(timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-p.done:
		return p.exitErr
	case <-timer.C:
		return errors.New("bounded helper exit wait expired")
	}
}

func (p *regenerationMixedProcess) killAndWait(timeout time.Duration) error {
	if p.exited() {
		return p.exitErr
	}
	var err error
	if runtime.GOOS == "windows" {
		// Vitest uses a worker thread here; /T also covers any child process a
		// failed runner may have created before the bounded cleanup gives up.
		err = exec.Command("taskkill", "/PID", strconv.Itoa(p.cmd.Process.Pid), "/T", "/F").Run()
	} else {
		err = p.cmd.Process.Kill()
	}
	if err != nil && !p.exited() {
		return fmt.Errorf("stop helper process tree: %w", err)
	}
	select {
	case <-p.done:
		return p.exitErr
	case <-time.After(timeout):
		return errors.New("helper process tree did not exit after being stopped")
	}
}

var (
	regenerationMixedBearerPattern = regexp.MustCompile(`(?i)Bearer\s+[^\s,;]+`)
	regenerationMixedTokenPattern  = regexp.MustCompile(`dossier_pat_[A-Za-z0-9_-]+`)
	regenerationMixedDBPattern     = regexp.MustCompile(`(?i)(?:postgres(?:ql)?|file):[^\s"']+`)
	regenerationMixedSigPattern    = regexp.MustCompile(`[A-Za-z0-9_-]{43}`)
	regenerationMixedNoncePattern  = regexp.MustCompile(`[A-Za-z0-9_-]{24}`)
)

func (p *regenerationMixedProcess) sanitized(value string) string {
	replacements := []string{
		p.databaseURL,
		p.ready.Token,
		p.ready.TokenID,
		p.ready.ControlPath,
		testSecret,
		testPassword,
		regenerationMixedProviderSecret,
		p.ready.RewrittenText,
	}
	for _, unit := range p.ready.OriginalUnits {
		replacements = append(replacements, unit.Text, unit.Label)
	}
	for _, replacement := range replacements {
		if replacement != "" {
			value = strings.ReplaceAll(value, replacement, "<redacted>")
		}
	}
	for _, pattern := range []*regexp.Regexp{
		regenerationMixedBearerPattern,
		regenerationMixedTokenPattern,
		regenerationMixedDBPattern,
		regenerationMixedSigPattern,
		regenerationMixedNoncePattern,
	} {
		value = pattern.ReplaceAllString(value, "<redacted>")
	}
	return value
}

func (p *regenerationMixedProcess) diagnostic() string {
	if !p.exited() {
		return "helper is still running; output withheld until exit"
	}
	value := p.sanitized(strings.TrimSpace(p.stdout.String() + "\n" + p.stderr.String()))
	if len(value) > 4000 {
		value = value[:4000] + "…"
	}
	if value == "" {
		return "helper produced no diagnostic output"
	}
	return value
}

func (p *regenerationMixedProcess) finish() error {
	if p.finished {
		return p.finishErr
	}
	p.finished = true
	var errs []error
	if !p.exited() && p.control != nil {
		shutdownErr := p.shutdown()
		if shutdownErr != nil {
			errs = append(errs, shutdownErr)
		}
	}
	if !p.exited() {
		_ = p.waitExit(15 * time.Second)
	}
	if !p.exited() {
		if killErr := p.killAndWait(5 * time.Second); killErr != nil && !p.exited() {
			errs = append(errs, killErr)
		}
	}
	if !p.exited() {
		errs = append(errs, errors.New("helper process remained after bounded cleanup"))
	} else if p.exitErr != nil {
		errs = append(errs, fmt.Errorf("helper exit: %w", p.exitErr))
	}
	if p.control != nil {
		p.control.CloseIdleConnections()
	}

	markerBytes, readErr := os.ReadFile(p.cleanupPath)
	if readErr != nil {
		errs = append(errs, fmt.Errorf("read helper cleanup marker: %w", readErr))
	} else {
		var marker regenerationMixedCleanup
		decoder := json.NewDecoder(bytes.NewReader(markerBytes))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&marker); err != nil {
			errs = append(errs, fmt.Errorf("decode helper cleanup marker: %w", err))
		} else {
			if !marker.ListenerClosed || !marker.PrismaDisconnected || !marker.EnvironmentRestored || !marker.MocksRestored || !marker.TimersRestored || !marker.NonceCacheCleared || marker.UnfinishedJobs != 0 || marker.ActiveRequests != 0 || len(marker.Errors) != 0 {
				errs = append(errs, fmt.Errorf("helper cleanup marker was not clean (stages: %s)", strings.Join(marker.Errors, ",")))
			}
		}
	}
	for _, path := range []string{p.readyPath, p.cleanupPath} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove helper temporary file: %w", err))
		}
	}
	if err := os.RemoveAll(p.tempDir); err != nil {
		errs = append(errs, fmt.Errorf("remove helper temporary directory: %w", err))
	}
	if len(errs) > 0 {
		errs = append(errs, errors.New(p.diagnostic()))
	}
	p.finishErr = errors.Join(errs...)
	return p.finishErr
}

func (c regenerationMixedCapture) body() ([]byte, error) {
	body, err := base64.StdEncoding.DecodeString(c.RawBody)
	if err != nil {
		return nil, fmt.Errorf("decode captured request body: %w", err)
	}
	return body, nil
}
