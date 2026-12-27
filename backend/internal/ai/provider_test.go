package ai

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestProfilePromptKeepsContactsOutAndFiltersContent(t *testing.T) {
	raw := json.RawMessage(`{
		"basics":{"name":"Ada Example","headline":"Engineer","email":"private-contact@fixture.invalid","phone":"not-a-real-number","address":"Private Street","dob":"not-a-date","city":"London","country":"UK","summary":"Works with APIs"},
		"skills":[{"id":"s1","name":"Go"}],
		"languages":[{"name":"English","level":"C2"}],
		"experience":[{"id":"role-1","role":"Engineer","company":"Example Co","location":"London","descriptor":"Public company","volunteering":false,"bullets":"Built **payments** APIs","startYear":2020,"startMonth":1,"current":true,"skillIds":["s1"]}],
		"projects":[{"id":"p1","name":"Portal","link":"https://fixture.invalid/private-project","startYear":null,"startMonth":null,"current":false,"bullets":"Built tools","skillIds":[]}],
		"education":[{"id":"e1","degree":"BSc","school":"Example University","startYear":null,"startMonth":null,"current":false,"notes":"Computing"}],
		"certifications":[{"id":"visible","name":"API Professional","issuer":"Example Board","year":2023,"month":2,"credentialId":"private-cert-id","onResumes":true},{"id":"hidden","name":"Hidden","onResumes":false}],
		"publications":[{"id":"pub","citation":"**A paper** on APIs","link":"https://fixture.invalid/private-citation","onResumes":true}],
		"customSections":[{"id":"visible","title":"Projects","format":"LINES","countsAs":"EXTRA_ACTIVITIES","items":[{"id":"i","title":"**Open source**","details":"","startYear":null,"startMonth":null,"current":false,"onResumes":true},{"id":"off","title":"Secret item","onResumes":false}]}],
		"references":[{"id":"r","name":"Private Reference","relation":"Private relationship","company":"Private Employer","email":"private-contact@fixture.invalid"}],
		"facts":[{"id":"f","text":" Loves clear contracts "}]
	}`)
	profile, err := ParseProfile(raw)
	if err != nil {
		t.Fatal(err)
	}
	prompt := profileForPrompt(profile)
	for _, forbidden := range []string{"private-contact@fixture.invalid", "not-a-real-number", "Private Street", "private-cert-id", "private-project", "private-citation", "Hidden", "Secret item", "Private Reference"} {
		if json.Valid([]byte(prompt)) == false || contains(prompt, forbidden) {
			t.Fatalf("profile prompt leaked or omitted marker %q: %s", forbidden, prompt)
		}
	}
	for _, expected := range []string{"A paper on APIs", "Open source", "Ada Example", "payments", "Loves clear contracts"} {
		if !contains(prompt, expected) {
			t.Fatalf("missing eligible %q", expected)
		}
	}
}

func contains(value, snippet string) bool {
	for i := 0; i+len(snippet) <= len(value); i++ {
		if value[i:i+len(snippet)] == snippet {
			return true
		}
	}
	return false
}

func TestFactGuardMatchesNumbersNamesAndCredentials(t *testing.T) {
	sources := factsForParts([]string{"Example Co engineer worked in 2020 with 4,000 codepoints, certification."})
	if flagged := unverifiedFacts("Example Co engineer worked in 2020 with 4000 codepoints, certified.", sources); len(flagged) != 0 {
		t.Fatalf("backed facts wrongly flagged: %v", flagged)
	}
	flagged := unverifiedFacts("Worked at PrivateCo with 42.5% delivery gain, certified.", sources)
	for _, want := range []string{"PrivateCo", "42.5%"} {
		found := false
		for _, actual := range flagged {
			found = found || actual == want
		}
		if !found {
			t.Fatalf("missing fact flag %q: %v", want, flagged)
		}
	}
	if ownText([]domain.DocumentUnit{{ID: "u", Text: "Backable"}, {ID: "b", Text: "Unverifiable", Unverified: &[]string{"thing"}}}) != "Backable" {
		t.Fatal("ownText treated a flagged part as a source")
	}
	if experienceMonths(&Profile{}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) != 0 {
		t.Fatal("empty profile advertised experience")
	}
}

type testChat struct {
	answers  []chatAnswer
	requests []chatCall
}

func (p *testChat) chat(_ context.Context, call chatCall) (chatAnswer, error) {
	p.requests = append(p.requests, call)
	if len(p.answers) == 0 {
		return chatAnswer{}, &ProviderError{Kind: ErrProvider}
	}
	first := p.answers[0]
	p.answers = p.answers[1:]
	return first, nil
}

func TestStructuredAnswerRejectsMissingTextAndRetriesMalformedJSON(t *testing.T) {
	chat := &testChat{answers: []chatAnswer{{Text: `{"result":42}`}, {Text: "```json\n{\"text\":\"Corrected\"}\n```"}}}
	provider := baseProvider{kind: "LOCAL", model: "fixture", timeout: time.Second, chat: chat}
	answer, err := provider.Complete(t.Context(), CompletionRequest{Task: "regenerate-unit", Schema: json.RawMessage(textUnitSchema), SchemaName: "new_text"})
	if err != nil || answer.Text != "Corrected" {
		t.Fatalf("answer = %+v, error = %v", answer, err)
	}
	if len(chat.requests) != 2 || len(chat.requests[1].Request.Messages) != 2 {
		t.Fatalf("correction requests = %+v", chat.requests)
	}
}

func TestStructuredAnswerRejectsWrongTypeAndNeverRetriesCutoff(t *testing.T) {
	for _, response := range []string{`{}`, `{"text":42}`, `{"text":null}`, `{"text":["one"]}`} {
		chat := &testChat{answers: []chatAnswer{{Text: response}, {Text: response}}}
		provider := baseProvider{kind: "LOCAL", model: "fixture", timeout: time.Second, chat: chat}
		_, err := provider.Complete(t.Context(), CompletionRequest{Schema: json.RawMessage(textUnitSchema)})
		var failure *ProviderError
		if !errors.As(err, &failure) {
			t.Fatalf("invalid output error = %v", err)
		}
	}
	cut := &testChat{answers: []chatAnswer{{Text: `{"text":"half"}`, CutOff: true}}}
	provider := baseProvider{kind: "LOCAL", model: "fixture", timeout: time.Second, chat: cut}
	_, err := provider.Complete(t.Context(), CompletionRequest{Schema: json.RawMessage(textUnitSchema)})
	var failure *ProviderError
	if !errors.As(err, &failure) || failure.Kind != ErrCutOff || len(cut.requests) != 1 {
		t.Fatalf("cutoff error = %v, calls = %d", err, len(cut.requests))
	}
}

func TestStructuredNestedTaskShapes(t *testing.T) {
	roleSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id": map[string]any{"type": "string"},
			"bullets": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"text":   map[string]any{"type": "string"},
						"serves": map[string]any{"anyOf": []any{map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}, map[string]any{"type": "null"}}},
					},
					"required": []string{"text"},
				},
			},
		},
	}
	schemaBytes, _ := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"summary": map[string]any{"type": "string"},
			"roles":   map[string]any{"type": "array", "items": roleSchema},
		},
		"required": []string{"summary", "roles"},
	})
	schema := json.RawMessage(schemaBytes)
	chat := &testChat{answers: []chatAnswer{{Text: `{"summary":"Engineer","roles":[{"id":"role-1","bullets":[{"text":"Built APIs","serves":[1]}]}]}`}}}
	if !json.Valid(schema) {
		t.Fatal("nested schema fixture is not valid JSON")
	}
	provider := baseProvider{kind: "LOCAL", model: "fixture", timeout: time.Second, chat: chat}
	result, err := provider.Complete(t.Context(), CompletionRequest{Schema: schema})
	if err != nil || result.Data["summary"] != "Engineer" {
		t.Fatalf("nested schema = %+v, %v", result, err)
	}
	bad := &testChat{answers: []chatAnswer{{Text: `{"summary":42,"roles":[]}`}, {Text: `{"summary":42,"roles":[]}`}}}
	invalid := baseProvider{kind: "LOCAL", model: "fixture", timeout: time.Second, chat: bad}
	_, err = invalid.Complete(t.Context(), CompletionRequest{Schema: schema})
	var failure *ProviderError
	if !errors.As(err, &failure) || failure.Kind != ErrInvalidOutput {
		t.Fatalf("wrong scalar accepted: %v", err)
	}
}

func TestProviderConfigurationPreservesPrecedenceAndCredentials(t *testing.T) {
	saved := map[string]string{"provider": "LOCAL", "baseUrl": "http://localhost:8080", "model": "model-a", "aiTimeoutSeconds": "5"}
	config, err := ResolveProvider(saved, Environment{Provider: "OPENAI", URL: "http://elsewhere.invalid", Model: "other-model", Key: "must-not-cross-hosts"}, "test-master")
	if err != nil || config.Model != "model-a" || config.BaseURL != "http://localhost:8080" || config.APIKey != "" || config.Timeout != 5*time.Second {
		t.Fatalf("provider precedence = %+v, %v", config, err)
	}
	config, err = ResolveProvider(saved, Environment{Provider: "LOCAL", URL: "http://localhost:8080", Key: "matching-fixture-key"}, "test-master")
	if err != nil || config.APIKey != "matching-fixture-key" {
		t.Fatalf("same-server fixture key = %+v, %v", config, err)
	}
}
