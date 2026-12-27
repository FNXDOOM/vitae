package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

const translateProfileVersion = "translate-profile@2"

// TranslateProfile uses only the copied profile fields declared eligible for
// translation. Contact fields, reference details, dates and links are absent.
func (factory *UnitFactory) TranslateProfile(ctx context.Context, execution store.TranslationExecution, before jobs.BeforeProvider) (store.TranslatableProfile, error) {
	if execution.ID == "" || execution.CopyID == "" || before == nil {
		return store.TranslatableProfile{}, fmt.Errorf("%s: translation ownership and provider marker required", ErrConfig)
	}
	if strings.Contains(execution.Language, "\x00") || strings.TrimSpace(execution.Language) == "" {
		return store.TranslatableProfile{}, fmt.Errorf("%s: language is invalid", ErrInvalidOutput)
	}
	values, err := factory.Store.UnitSettings(ctx)
	if err != nil {
		return store.TranslatableProfile{}, err
	}
	config, err := ResolveProvider(values, factory.environment(), factory.Secret)
	if err != nil {
		return store.TranslatableProfile{}, err
	}
	if err := config.Ready(); err != nil {
		return store.TranslatableProfile{}, err
	}
	source, _, sourceErr := store.DecodeProfileTranslationSource(execution.Source)
	if sourceErr != nil {
		return store.TranslatableProfile{}, fmt.Errorf("%s: stale translation source", ErrInvalidOutput)
	}
	if err := before(ctx); err != nil {
		return store.TranslatableProfile{}, err
	}
	provider := factory.createProvider(config)
	instructions := joinPrompt(`You translate a candidate's resume profile into another language, as JSON with exactly the shape, ids and number of items you're given.

- Translate every text field faithfully: same meaning, same facts, same numbers, nothing added or left out. Keep line breaks: each line of "bullets" or "details" stays one line.
- Write as a native speaker writes a resume in that language, with its usual job titles and wording, not word for word.
- Keep as they are: product, tool, programming-language and framework names (Figma, Python, React), company and brand names, acronyms, URLs, and **bold** or *italic* marks.
- Keep technical terms in their original language too, the way engineers actually say them in the target language: build flavors, offline-first, backend, frontend, cache, outbox, commits, crates, staging, deploy, pull requests, webhooks, daemon, tokens, hashes, rate limiting and the like. Translate a technical term only when that language's engineers really use the translation.
- An empty field stays empty. Never change an id.`, "Use only what's in the profile you're given.")
	sourceJSON, err := json.MarshalIndent(source, "", "  ")
	if err != nil {
		return store.TranslatableProfile{}, err
	}
	response, err := provider.Complete(ctx, CompletionRequest{
		Task: "translate-profile", System: instructions, SchemaName: "translated_profile",
		Messages: []ChatMessage{{Role: "user", Content: "Translate this into " + execution.Language + ":\n" + string(sourceJSON)}},
		Schema:   translatedProfileSchema(), Creativity: "FAITHFUL", Effort: "low", MaxTokens: 16000,
	})
	if err != nil {
		return store.TranslatableProfile{}, err
	}
	var translated store.TranslatableProfile
	if response.Data == nil {
		return translated, fmt.Errorf("%s: translated profile is missing", ErrInvalidOutput)
	}
	body, err := json.Marshal(response.Data)
	if err != nil || json.Unmarshal(body, &translated) != nil {
		return store.TranslatableProfile{}, fmt.Errorf("%s: translated profile shape", ErrInvalidOutput)
	}
	return translated, nil
}

func translatedProfileSchema() json.RawMessage {
	text := map[string]any{"type": "string"}
	object := func(required []string) map[string]any {
		properties := map[string]any{}
		for _, key := range required {
			properties[key] = text
		}
		return map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": properties}
	}
	list := func(fields []string) map[string]any {
		return map[string]any{"type": "array", "items": object(fields)}
	}
	section := object([]string{"id", "title", "items"})
	section["type"] = "object"
	section["properties"].(map[string]any)["items"] = list([]string{"id", "title", "subtitle", "details"})
	return mustJSON(map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"headline", "summary", "skills", "experience", "projects", "education", "customSections"},
		"properties": map[string]any{
			"headline": text, "summary": text,
			"skills":         list([]string{"id", "name", "group"}),
			"experience":     list([]string{"id", "role", "location", "descriptor", "bullets"}),
			"projects":       list([]string{"id", "bullets"}),
			"education":      list([]string{"id", "degree", "notes"}),
			"customSections": map[string]any{"type": "array", "items": section},
		},
	})
}
