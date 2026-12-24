//go:build integration

package store_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const (
	regenerationTestRevision    = "2026-12-20T10:15:30.123Z"
	regenerationTestPrivateText = "UNIT_TEXT_SECRET"
)

type regenerationTestMobileScope struct {
	ProfileID        string `json:"profileId"`
	TokenID          string `json:"tokenId"`
	DocumentRevision string `json:"documentRevision"`
}

type regenerationTestInput struct {
	ApplicationID string                       `json:"applicationId"`
	Document      domain.DocumentKind          `json:"document"`
	UnitID        string                       `json:"unitId"`
	From          string                       `json:"from"`
	MobileScope   *regenerationTestMobileScope `json:"mobileScope,omitempty"`
}

type regenerationTestSeed struct {
	scope            domain.UnitRegenerationScope
	input            string
	jobType          string
	jobKey           string
	jobApplicationID string
	request          *storetest.MobileRequestFixture
}

func regenerationTestScope(jobID string) domain.UnitRegenerationScope {
	return domain.UnitRegenerationScope{
		JobID:         jobID,
		ProfileID:     "profile-1",
		ApplicationID: "app-sent",
		TokenID:       "token-1",
		UnitID:        "summary",
		Kind:          domain.DocumentKindResume,
	}
}

func regenerationTestInputJSON(
	t *testing.T,
	scope domain.UnitRegenerationScope,
	revision string,
	mobile bool,
) string {
	t.Helper()
	input := regenerationTestInput{
		ApplicationID: scope.ApplicationID,
		Document:      scope.Kind,
		UnitID:        scope.UnitID,
		From:          regenerationTestPrivateText,
	}
	if mobile {
		input.MobileScope = &regenerationTestMobileScope{
			ProfileID:        scope.ProfileID,
			TokenID:          scope.TokenID,
			DocumentRevision: revision,
		}
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func regenerationTestOperation(
	t *testing.T,
	scope domain.UnitRegenerationScope,
	revision string,
) string {
	t.Helper()
	hash, err := domain.MobileOperationHash(domain.MobileOperation{
		ProfileID:                scope.ProfileID,
		ApplicationID:            scope.ApplicationID,
		UnitID:                   scope.UnitID,
		ExpectedDocumentRevision: revision,
		Kind:                     scope.Kind,
	})
	if err != nil {
		t.Fatal(err)
	}
	return domain.UnitRegenerationJobType + ":" + hash
}

func newRegenerationTestSeed(
	t *testing.T,
	scope domain.UnitRegenerationScope,
	revision string,
) regenerationTestSeed {
	t.Helper()
	return regenerationTestSeed{
		scope: scope,
		input: regenerationTestInputJSON(t, scope, revision, true),
		request: &storetest.MobileRequestFixture{
			Key:        "request-" + scope.JobID,
			TokenID:    scope.TokenID,
			Operation:  regenerationTestOperation(t, scope, revision),
			ResourceID: scope.JobID,
		},
	}
}

func seedRegenerationTest(t *testing.T, environment *storetest.Env, seed regenerationTestSeed) {
	t.Helper()
	jobType := seed.jobType
	if jobType == "" {
		jobType = domain.UnitRegenerationJobType
	}
	jobKey := seed.jobKey
	if jobKey == "" {
		jobKey = domain.UnitRegenerationJobKey(seed.scope.ApplicationID)
	}
	jobApplicationID := seed.jobApplicationID
	if jobApplicationID == "" {
		jobApplicationID = seed.scope.ApplicationID
	}
	environment.SeedJob(storetest.JobFixture{
		ID:            seed.scope.JobID,
		Type:          jobType,
		Key:           jobKey,
		ApplicationID: jobApplicationID,
		Input:         seed.input,
	})
	if seed.request != nil {
		environment.SeedMobileRequest(*seed.request)
	}
}

func mutateRegenerationTestInput(
	t *testing.T,
	raw string,
	mutation func(map[string]any),
) string {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	mutation(fields)
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func requireRegenerationNotFound(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("VerifyUnitRegeneration() succeeded, want not found")
	}
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("VerifyUnitRegeneration() error = %v, want ErrNotFound", err)
	}
	if strings.Contains(err.Error(), regenerationTestPrivateText) {
		t.Fatalf("error exposed unit text: %v", err)
	}
}

func TestVerifyUnitRegenerationSuccess(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	environment.SeedDocuments()
	environment.CreateMobileRequestTable()
	scope := regenerationTestScope("job-success")
	seedRegenerationTest(t, environment, newRegenerationTestSeed(t, scope, regenerationTestRevision))
	if err := environment.Store.VerifyUnitRegeneration(t.Context(), scope); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyUnitRegenerationUsesStoredRevisionText(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	environment.SeedDocuments()
	scope := regenerationTestScope("job-revision")
	storedRevision := "2026-12-20T11:15:30.123+01:00"
	normalizedRevision := "2026-12-20T10:15:30.123Z"
	seed := newRegenerationTestSeed(t, scope, storedRevision)
	seed.request.Operation = regenerationTestOperation(t, scope, normalizedRevision)
	seedRegenerationTest(t, environment, seed)
	requireRegenerationNotFound(t, environment.Store.VerifyUnitRegeneration(t.Context(), scope))

	environment.Exec(
		`UPDATE "MobileRequest" SET "operation" = ? WHERE "key" = ?`,
		regenerationTestOperation(t, scope, storedRevision),
		seed.request.Key,
	)
	if err := environment.Store.VerifyUnitRegeneration(t.Context(), scope); err != nil {
		t.Fatalf("stored revision binding was not accepted: %v", err)
	}
}

func TestVerifyUnitRegenerationRejectsScopeMismatches(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	environment.SeedDocuments()
	scope := regenerationTestScope("job-scope")
	seedRegenerationTest(t, environment, newRegenerationTestSeed(t, scope, regenerationTestRevision))
	tests := []struct {
		name   string
		change func(*domain.UnitRegenerationScope)
	}{
		{name: "cross profile", change: func(scope *domain.UnitRegenerationScope) { scope.ProfileID = "profile-2" }},
		{name: "cross application", change: func(scope *domain.UnitRegenerationScope) { scope.ApplicationID = "app-invalid" }},
		{name: "cross kind", change: func(scope *domain.UnitRegenerationScope) { scope.Kind = domain.DocumentKindCoverLetter }},
		{name: "cross unit", change: func(scope *domain.UnitRegenerationScope) { scope.UnitID = "experience:1" }},
		{name: "cross job", change: func(scope *domain.UnitRegenerationScope) { scope.JobID = "job-missing" }},
		{name: "cross token", change: func(scope *domain.UnitRegenerationScope) { scope.TokenID = "token-2" }},
		{name: "missing document", change: func(scope *domain.UnitRegenerationScope) { scope.ApplicationID = "app-empty" }},
		{name: "invalid kind", change: func(scope *domain.UnitRegenerationScope) { scope.Kind = domain.DocumentKind("PDF") }},
		{name: "mobile email", change: func(scope *domain.UnitRegenerationScope) { scope.Kind = domain.DocumentKindEmail }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := scope
			test.change(&candidate)
			requireRegenerationNotFound(t, environment.Store.VerifyUnitRegeneration(t.Context(), candidate))
		})
	}
}

func TestVerifyUnitRegenerationRejectsJobAndInputTampering(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	environment.SeedDocuments()
	tests := []struct {
		name   string
		mutate func(*testing.T, *regenerationTestSeed)
	}{
		{name: "wrong Job.type", mutate: func(_ *testing.T, seed *regenerationTestSeed) { seed.jobType = "another-job" }},
		{name: "wrong Job.key", mutate: func(_ *testing.T, seed *regenerationTestSeed) { seed.jobKey = "units:another" }},
		{name: "job application", mutate: func(_ *testing.T, seed *regenerationTestSeed) { seed.jobApplicationID = "app-invalid" }},
		{name: "stored application", mutate: func(t *testing.T, seed *regenerationTestSeed) {
			seed.input = mutateRegenerationTestInput(t, seed.input, func(fields map[string]any) { fields["applicationId"] = "app-invalid" })
		}},
		{name: "stored kind", mutate: func(t *testing.T, seed *regenerationTestSeed) {
			seed.input = mutateRegenerationTestInput(t, seed.input, func(fields map[string]any) { fields["document"] = "COVER_LETTER" })
		}},
		{name: "stored unit", mutate: func(t *testing.T, seed *regenerationTestSeed) {
			seed.input = mutateRegenerationTestInput(t, seed.input, func(fields map[string]any) { fields["unitId"] = "experience:1" })
		}},
		{name: "stored profile", mutate: func(t *testing.T, seed *regenerationTestSeed) {
			seed.input = mutateRegenerationTestInput(t, seed.input, func(fields map[string]any) {
				fields["mobileScope"].(map[string]any)["profileId"] = "profile-2"
			})
		}},
		{name: "stored token", mutate: func(t *testing.T, seed *regenerationTestSeed) {
			seed.input = mutateRegenerationTestInput(t, seed.input, func(fields map[string]any) {
				fields["mobileScope"].(map[string]any)["tokenId"] = "token-2"
			})
		}},
		{name: "legacy browser job", mutate: func(t *testing.T, seed *regenerationTestSeed) {
			seed.input = regenerationTestInputJSON(t, seed.scope, regenerationTestRevision, false)
		}},
		{name: "missing mobile scope", mutate: func(t *testing.T, seed *regenerationTestSeed) {
			seed.input = mutateRegenerationTestInput(t, seed.input, func(fields map[string]any) { delete(fields, "mobileScope") })
		}},
		{name: "null mobile scope", mutate: func(t *testing.T, seed *regenerationTestSeed) {
			seed.input = mutateRegenerationTestInput(t, seed.input, func(fields map[string]any) { fields["mobileScope"] = nil })
		}},
		{name: "malformed input", mutate: func(_ *testing.T, seed *regenerationTestSeed) { seed.input = `{"applicationId":"app-sent"}` }},
		{name: "wrong input type", mutate: func(t *testing.T, seed *regenerationTestSeed) {
			seed.input = mutateRegenerationTestInput(t, seed.input, func(fields map[string]any) { fields["applicationId"] = 42 })
		}},
		{name: "missing from", mutate: func(t *testing.T, seed *regenerationTestSeed) {
			seed.input = mutateRegenerationTestInput(t, seed.input, func(fields map[string]any) { delete(fields, "from") })
		}},
		{name: "invalid stored revision", mutate: func(t *testing.T, seed *regenerationTestSeed) {
			seed.input = mutateRegenerationTestInput(t, seed.input, func(fields map[string]any) {
				fields["mobileScope"].(map[string]any)["documentRevision"] = "legacy-revision"
			})
			seed.request.Operation = regenerationTestOperation(t, seed.scope, "legacy-revision")
		}},
	}
	for index, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			scope := regenerationTestScope(fmt.Sprintf("job-tamper-%d", index))
			seed := newRegenerationTestSeed(t, scope, regenerationTestRevision)
			test.mutate(t, &seed)
			seedRegenerationTest(t, environment, seed)
			requireRegenerationNotFound(t, environment.Store.VerifyUnitRegeneration(t.Context(), scope))
		})
	}
}

func TestVerifyUnitRegenerationRejectsVisibilityAndBindings(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	environment.SeedDocuments()
	environment.CreateMobileRequestTable()
	for _, test := range []struct {
		name          string
		applicationID string
	}{
		{name: "archived", applicationID: "app-archived"},
		{name: "awaiting review", applicationID: "app-review"},
		{name: "orphaned", applicationID: "app-orphan"},
	} {
		t.Run(test.name, func(t *testing.T) {
			scope := regenerationTestScope("job-visibility-" + test.applicationID)
			scope.ApplicationID = test.applicationID
			seedRegenerationTest(t, environment, newRegenerationTestSeed(t, scope, regenerationTestRevision))
			requireRegenerationNotFound(t, environment.Store.VerifyUnitRegeneration(t.Context(), scope))
		})
	}

	bindingTests := []struct {
		name   string
		mutate func(*regenerationTestSeed)
	}{
		{name: "missing binding", mutate: func(seed *regenerationTestSeed) { seed.request = nil }},
		{name: "wrong operation", mutate: func(seed *regenerationTestSeed) {
			seed.request.Operation = domain.UnitRegenerationJobType + ":" + strings.Repeat("0", 64)
		}},
		{name: "wrong operation name", mutate: func(seed *regenerationTestSeed) {
			seed.request.Operation = "other:" + strings.TrimPrefix(seed.request.Operation, domain.UnitRegenerationJobType+":")
		}},
		{name: "wrong resource", mutate: func(seed *regenerationTestSeed) { seed.request.ResourceID = "job-other" }},
		{name: "wrong token", mutate: func(seed *regenerationTestSeed) { seed.request.TokenID = "token-2" }},
	}
	for index, test := range bindingTests {
		t.Run(test.name, func(t *testing.T) {
			scope := regenerationTestScope(fmt.Sprintf("job-binding-%d", index))
			seed := newRegenerationTestSeed(t, scope, regenerationTestRevision)
			test.mutate(&seed)
			seedRegenerationTest(t, environment, seed)
			requireRegenerationNotFound(t, environment.Store.VerifyUnitRegeneration(t.Context(), scope))
		})
	}
}

func TestVerifyUnitRegenerationCanonicalHTMLHash(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	environment.SeedDocuments()
	scope := regenerationTestScope("job-html")
	scope.UnitID = "unit?<>&"
	seed := newRegenerationTestSeed(t, scope, regenerationTestRevision)
	payload := `{"profile":"profile-1","application":"app-sent","kind":"RESUME","unit":"unit?<>&","expectedDocumentRevision":"2026-12-20T10:15:30.123Z"}`
	digest := sha256.Sum256([]byte(payload))
	seed.request.Operation = domain.UnitRegenerationJobType + ":" + hex.EncodeToString(digest[:])
	seedRegenerationTest(t, environment, seed)
	if err := environment.Store.VerifyUnitRegeneration(t.Context(), scope); err != nil {
		t.Fatalf("canonical HTML binding was rejected: %v", err)
	}
}

func TestVerifyUnitRegenerationCanonicalUnicodeHash(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	environment.SeedDocuments()
	scope := regenerationTestScope("job-unicode")
	scope.UnitID = "unit\u2028\u2029"
	seed := newRegenerationTestSeed(t, scope, regenerationTestRevision)
	payload := `{"profile":"profile-1","application":"app-sent","kind":"RESUME","unit":"unit` + "\u2028\u2029" + `","expectedDocumentRevision":"2026-12-20T10:15:30.123Z"}`
	digest := sha256.Sum256([]byte(payload))
	const want = "1886c03ed10c1168b47ceba6f9f09f00d459cba6a33d4d5b1c813f1152950e26"
	if independent := hex.EncodeToString(digest[:]); independent != want {
		t.Fatalf("independent JavaScript vector = %s, want %s", independent, want)
	}
	seed.request.Operation = domain.UnitRegenerationJobType + ":" + want
	seedRegenerationTest(t, environment, seed)
	if err := environment.Store.VerifyUnitRegeneration(t.Context(), scope); err != nil {
		t.Fatalf("canonical Unicode binding was rejected: %v", err)
	}
}

func TestVerifyUnitRegenerationWrapsDatabaseFailures(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	environment.SeedDocuments()
	scope := regenerationTestScope("job-database-error")
	seedRegenerationTest(t, environment, newRegenerationTestSeed(t, scope, regenerationTestRevision))
	environment.Exec(`DROP TABLE "MobileRequest"`)
	err := environment.Store.VerifyUnitRegeneration(t.Context(), scope)
	if err == nil || errors.Is(err, store.ErrNotFound) {
		t.Fatalf("database error = %v, want wrapped failure", err)
	}
	if errors.Unwrap(err) == nil {
		t.Fatalf("database error was not wrapped: %v", err)
	}
	if strings.Contains(err.Error(), regenerationTestPrivateText) {
		t.Fatalf("database error exposed unit text: %v", err)
	}
}
