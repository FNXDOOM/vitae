package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type ollamaProvider struct {
	config    ProviderConfig
	root      string
	transport *jsonTransport
}

func newOllama(config ProviderConfig) *ollamaProvider {
	root := strings.TrimRight(config.BaseURL, "/")
	return &ollamaProvider{config: config, root: root, transport: newTransport(config.Timeout, config.APIKey != "")}
}

func (provider *ollamaProvider) chat(ctx context.Context, call chatCall) (chatAnswer, error) {
	body := map[string]any{
		"model":    provider.config.Model,
		"messages": append([]ChatMessage{{Role: "system", Content: withSchema(call.Request.System, call.Request.Schema, jsonPrompt)}}, call.Request.Messages...),
		"stream":   false, "think": false,
		"options": map[string]any{"num_predict": call.MaxTokens, "num_ctx": 16384},
	}
	if call.Request.Schema != nil {
		body["format"] = json.RawMessage(call.Request.Schema)
	}
	if temperature := creativityTemperature(call.Request.Creativity); temperature != nil {
		options := body["options"].(map[string]any)
		options["temperature"] = *temperature
	}
	var response struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		DoneReason      string `json:"done_reason"`
		PromptEvalCount *int   `json:"prompt_eval_count"`
		EvalCount       *int   `json:"eval_count"`
	}
	if err := provider.transport.doJSON(ctx, http.MethodPost, provider.root+"/api/chat", provider.headers(), body, &response); err != nil {
		return chatAnswer{}, err
	}
	return chatAnswer{Text: response.Message.Content, CutOff: response.DoneReason == "length", Input: response.PromptEvalCount, Output: response.EvalCount}, nil
}

func (provider *ollamaProvider) headers() http.Header {
	headers := http.Header{}
	if provider.config.APIKey != "" {
		headers.Set("Authorization", "Bearer "+provider.config.APIKey)
	}
	return headers
}
