package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type documentFixtureChat struct{ response any }

func (f documentFixtureChat) chat(_ context.Context, call chatCall) (chatAnswer, error) {
	encoded, err := json.Marshal(f.response)
	if err != nil {
		return chatAnswer{}, err
	}
	return chatAnswer{Text: string(encoded)}, nil
}

func testDocumentProvider(response any) Provider {
	return &baseProvider{kind: "LOCAL", model: "fixture-model", timeout: 5 * time.Second, chat: documentFixtureChat{response}}
}

func TestResumeFallbackAndSkillFilter(t *testing.T) {
	profile := &Profile{
		Experience: []Experience{{ID: "one", Role: "Engineer", Company: "Northwind", Bullets: "Built reliable APIs"}},
		Projects:   []Project{{ID: "one", Name: "Portal", Bullets: "Built the portal"}},
		Skills:     []Skill{{ID: "go", Name: "Go"}},
	}
	provider := testDocumentProvider(map[string]any{
		"summary": "Go engineer", "summaryServes": nil,
		"roles": []any{}, "projects": []any{}, "education": []any{},
		"skills": []any{"go", "Invented"},
	})
	answer, err := tailoredAnswerComplete(t.Context(), provider, profile, DocumentExecution{Tone: "DIRECT"}, documentJob{}, TaskOptions{}, ResumePreferences{})
	if err != nil {
		t.Fatal(err)
	}
	units := map[string]domain.DocumentUnit{}
	for _, unit := range answer.Units {
		units[unit.ID] = unit
	}
	for id, expected := range map[string]string{"summary": "Go engineer", "experience:one": "Built reliable APIs", "project:one": "Built the portal", "skills": "Go"} {
		if units[id].Text != expected {
			t.Errorf("%s = %q, want %q", id, units[id].Text, expected)
		}
	}
}

func TestDocumentOutputMustMatchNestedSchema(t *testing.T) {
	provider := testDocumentProvider(map[string]any{"summary": "wrong missing fields"})
	_, err := tailoredAnswerComplete(t.Context(), provider, &Profile{}, DocumentExecution{}, documentJob{}, TaskOptions{}, ResumePreferences{})
	if err == nil {
		t.Fatal("incomplete model answer accepted")
	}
}

func TestFrameAndRecipientOnlyFromTrustedSources(t *testing.T) {
	job := documentJob{Details: extractedJobRaw{Company: "Northwind", Location: "Amsterdam"}}
	recipient := recipientFromJob("Northwind · Hiring team\nCandidate Hometown", job)
	if strings.Contains(recipient, "Candidate Hometown") || !strings.Contains(recipient, "Amsterdam") {
		t.Fatalf("recipient = %q", recipient)
	}
	units := WithLetterFrame(
		[]domain.DocumentUnit{{ID: "paragraph:1", Label: "Why this role", Text: "Relevant experience"}},
		map[string]string{"sender": "Candidate\nprivate@fixture.invalid", "signature": "Candidate"},
	)
	if units[0].ID != "sender" || units[1].ID != "paragraph:1" || units[len(units)-1].ID != "signature" {
		t.Fatalf("frame order = %+v", units)
	}
	answers := []struct {
		Label, Text string
		Serves      *[]int
	}{{Text: "Dear team,\nRelevant experience.\nWarm regards,\nCandidate"}}
	paragraphs := removeLetterFrame(answers, "Warm regards,")
	if strings.Contains(paragraphs[0].Text, "Dear team") || strings.Contains(paragraphs[0].Text, "Warm regards") {
		t.Fatalf("model-added private frame was retained: %q", paragraphs[0].Text)
	}
}

func TestCapsAndLessRelevantRestoreOrdering(t *testing.T) {
	profile := &Profile{Projects: []Project{{ID: "go", Name: "Go service", Bullets: "Go backend"}, {ID: "ui", Name: "Layout", Bullets: "UI layout"}}}
	chosen, trimmed := ChooseResume(profile, documentJob{Details: extractedJobRaw{Role: "Go engineer"}}, ResumePreferences{ProjectsLimit: 1})
	if len(chosen.Projects) != 1 || chosen.Projects[0].ID != "go" || len(trimmed) != 1 {
		t.Fatalf("selection projects=%d trimmed=%d", len(chosen.Projects), len(trimmed))
	}
	if trimmed[0].Unit == nil || trimmed[0].Unit.ID != "project:ui" || trimmed[0].LessRelevant == nil || !*trimmed[0].LessRelevant {
		t.Fatalf("restore marker = %+v", trimmed)
	}
	after, again := ChooseResume(profile, documentJob{Details: extractedJobRaw{Role: "Go engineer"}}, ResumePreferences{ProjectsLimit: 1})
	if len(after.Projects) != 1 || after.Projects[0].ID != "go" || len(again) != 1 || again[0].Index != nil && *again[0].Index != *trimmed[0].Index {
		t.Fatal("profile cap selection is not deterministic")
	}
}
