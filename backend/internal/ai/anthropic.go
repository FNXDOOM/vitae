package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

type anthropicProvider struct {
	config    ProviderConfig
	transport *jsonTransport
}

func newAnthropic(config ProviderConfig) *anthropicProvider {
	return &anthropicProvider{config: config, transport: newTransport(config.Timeout, config.APIKey != "")}
}

func (provider *anthropicProvider) chat(ctx context.Context, call chatCall) (chatAnswer, error) {
	if provider.config.APIKey == "" {
		return chatAnswer{}, errMissingHostedKey(provider.config.Kind)
	}
	key := provider.config.BaseURL + " " + provider.config.Model + " " + call.Request.SchemaName
	structured := call.Request.Schema != nil && !schemaSentToPrompt(key)
	answer, err := provider.send(ctx, call, structured)
	var refusal *ProviderError
	if structured && errors.As(err, &refusal) && (refusal.status == 400 || refusal.status == 422) && schemaRefused.MatchString(refusal.hint) {
		rememberSchemaPrompt(key)
		return provider.send(ctx, call, false)
	}
	return answer, err
}

func (provider *anthropicProvider) send(ctx context.Context, call chatCall, structured bool) (chatAnswer, error) {
	body := map[string]any{
		"model": provider.config.Model, "max_tokens": call.MaxTokens + 12000,
		"system":   withSchema(call.Request.System, call.Request.Schema, jsonPrompt),
		"messages": call.Request.Messages,
	}
	outputConfig := map[string]any{}
	if structured {
		outputConfig["format"] = map[string]any{
			"type": "json_schema", "schema": localJSONSchema(call.Request.Schema),
		}
	}
	if call.Request.Effort != "" {
		outputConfig["effort"] = call.Request.Effort
	}
	if len(outputConfig) > 0 {
		body["output_config"] = outputConfig
	}
	var response struct {
		Content    json.RawMessage `json:"content"`
		StopReason string          `json:"stop_reason"`
		Usage      struct {
			InputTokens              *int `json:"input_tokens"`
			OutputTokens             *int `json:"output_tokens"`
			CacheCreationInputTokens int  `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int  `json:"cache_read_input_tokens"`
		} `json:"usage"`
	}
	headers := http.Header{}
	headers.Set("X-Api-Key", provider.config.APIKey)
	headers.Set("Anthropic-Version", "2026-10-21")
	if err := provider.transport.doJSON(ctx, http.MethodPost, strings.TrimRight(provider.config.BaseURL, "/")+"/v1/messages", headers, body, &response); err != nil {
		return chatAnswer{}, err
	}
	text, _ := answerText(response.Content)
	var input *int
	if response.Usage.InputTokens != nil {
		value := *response.Usage.InputTokens + response.Usage.CacheCreationInputTokens + response.Usage.CacheReadInputTokens
		input = &value
	}
	answer := chatAnswer{Text: text, CutOff: response.StopReason == "max_tokens" || response.StopReason == "model_context_window_exceeded", Input: input, Output: response.Usage.OutputTokens}
	if response.StopReason == "refusal" {
		if call.note != nil {
			call.note(answer)
		}
		return chatAnswer{}, &ProviderError{Kind: ErrProvider, hint: "refusal"}
	}
	return answer, nil
}

func errMissingHostedKey(kind ProviderKind) error {
	return fmt.Errorf("%w: add the %s API key", ErrConfiguration, strings.ToLower(string(kind)))
}
