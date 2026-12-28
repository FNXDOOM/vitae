package ai

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
)

type jsonMode string

const (
	jsonSchema jsonMode = "schema"
	jsonObject jsonMode = "object"
	jsonPrompt jsonMode = "prompt"
)

type modelQuirks struct {
	noTemperature, maxCompletionTokens          bool
	noEffort, noTemplateKwargs, noThinkingParam bool
	thinks                                      bool
	json                                        jsonMode
}

var learnedQuirks = struct {
	sync.Mutex
	values        map[string]modelQuirks
	promptSchemas map[string]bool
}{values: map[string]modelQuirks{}, promptSchemas: map[string]bool{}}

func rememberedQuirks(key string) modelQuirks {
	learnedQuirks.Lock()
	defer learnedQuirks.Unlock()
	return learnedQuirks.values[key]
}
func rememberQuirks(key string, quirks modelQuirks) {
	learnedQuirks.Lock()
	defer learnedQuirks.Unlock()
	if len(learnedQuirks.values) >= 256 && learnedQuirks.values[key] == (modelQuirks{}) {
		// The list is bounded; protocol mistakes remain retriable when a host changes.
		learnedQuirks.values = map[string]modelQuirks{}
	}
	learnedQuirks.values[key] = quirks
}
func schemaSentToPrompt(key string) bool {
	learnedQuirks.Lock()
	defer learnedQuirks.Unlock()
	return learnedQuirks.promptSchemas[key]
}
func rememberSchemaPrompt(key string) {
	learnedQuirks.Lock()
	defer learnedQuirks.Unlock()
	if len(learnedQuirks.promptSchemas) > 256 {
		learnedQuirks.promptSchemas = map[string]bool{}
	}
	learnedQuirks.promptSchemas[key] = true
}

type openAIProvider struct {
	config    ProviderConfig
	root      string
	transport *jsonTransport
	version   string
}

func newOpenAI(config ProviderConfig, version string) *openAIProvider {
	return &openAIProvider{config: config, root: apiAddress(config.BaseURL), transport: newTransport(config.Timeout, config.APIKey != ""), version: version}
}

func (provider *openAIProvider) chat(ctx context.Context, call chatCall) (chatAnswer, error) {
	if provider.config.Kind.requiresKey() && provider.config.APIKey == "" {
		return chatAnswer{}, fmt.Errorf("%w: this provider requires an API key", ErrConfiguration)
	}
	if provider.config.APIKeyUnreadable && provider.config.Kind.requiresKey() {
		return chatAnswer{}, fmt.Errorf("%w: saved provider credentials are unreadable", ErrConfiguration)
	}
	key := provider.root + " " + provider.config.Model
	schemaKey := key + " " + call.Request.SchemaName
	known := rememberedQuirks(key)
	if known.json == "" {
		known.json = jsonSchema
		if schemaInPrompt(provider.root, provider.config.Model) {
			known.json = jsonPrompt
		}
	}
	var guessed jsonMode
	plain := false
	for attempt := 0; attempt < 8; attempt++ {
		mode := known.json
		if schemaSentToPrompt(schemaKey) {
			mode = jsonPrompt
		} else if guessed != "" {
			mode = guessed
		}
		current := known
		if plain {
			current.noEffort, current.noTemplateKwargs, current.noThinkingParam = true, true, true
		}
		answer, err := provider.send(ctx, call, current, mode)
		if err == nil {
			if plain {
				known.noEffort, known.noTemplateKwargs, known.noThinkingParam = true, true, true
				rememberQuirks(key, known)
			}
			if !answer.CutOff || !answer.Thought || known.thinks || provider.thinkingRoom() == 0 {
				return answer, nil
			}
			known.thinks = true
			if call.note != nil {
				call.note(answer)
			}
			rememberQuirks(key, known)
			continue
		}
		hint := strings.ToLower(errorHint(err))
		status := 0
		var providerErr *ProviderError
		if errors.As(err, &providerErr) {
			status = providerErr.status
		}
		if provider.config.Kind == Mistral && status == 429 {
			var typed *ProviderError
			if errors.As(err, &typed) && typed.headers.Get("x-ratelimit-limit-req-minute") == "0" {
				return chatAnswer{}, fmt.Errorf("%w: this Mistral workspace has no request allowance", ErrConfiguration)
			}
		}
		if provider.config.Kind == Mistral && status == 403 {
			if strings.Contains(hint, "subscription") || strings.Contains(hint, "tier") {
				return chatAnswer{}, &ProviderError{Kind: ErrModel, model: provider.config.Model}
			}
		}
		if status != 400 && status != 422 {
			return chatAnswer{}, err
		}
		if call.Request.Schema != nil && schemaRefused.MatchString(hint) && !schemaSentToPrompt(schemaKey) {
			rememberSchemaPrompt(schemaKey)
			continue
		}
		if strings.Contains(hint, "could not finish the message because max_tokens") {
			if known.thinks || provider.thinkingRoom() == 0 {
				return chatAnswer{}, &ProviderError{Kind: ErrCutOff}
			}
			known.thinks = true
			rememberQuirks(key, known)
			continue
		}
		adapted := known
		if call.Request.Creativity != "" && strings.Contains(hint, "temperature") {
			adapted.noTemperature = true
		}
		if strings.Contains(hint, "max_tokens") {
			adapted.maxCompletionTokens = true
		}
		if provider.effort(call.Request) != "" && strings.Contains(hint, "reasoning_effort") {
			adapted.noEffort = true
		}
		if provider.config.Thinking == "off" && (strings.Contains(hint, "chat_template_kwargs") || strings.Contains(hint, "enable_thinking")) {
			adapted.noTemplateKwargs = true
		}
		if provider.config.Thinking == "off" && strings.Contains(hint, "thinking") && !strings.Contains(hint, "reasoning_effort") &&
			!strings.Contains(hint, "chat_template_kwargs") && !strings.Contains(hint, "enable_thinking") {
			adapted.noThinkingParam = true
		}
		if call.Request.Schema != nil && jsonRefusalPattern.MatchString(hint) {
			adapted.json = nextJSONMode(mode, known.json)
		}
		if adapted == known {
			instructed := !known.noEffort || !known.noTemplateKwargs || !known.noThinkingParam
			if provider.config.Thinking == "off" && !plain && instructed && (status == 400 || status == 422) && !tooLongPattern.MatchString(hint) {
				plain = true
				continue
			}
			if call.Request.Schema != nil && (status == 400 || status == 422) && mode != jsonPrompt && !tooLongPattern.MatchString(hint) {
				guessed = nextJSONMode(mode, "")
				continue
			}
			return chatAnswer{}, err
		}
		guessed = ""
		known = adapted
		rememberQuirks(key, known)
	}
	return chatAnswer{}, &ProviderError{Kind: ErrProvider}
}

func (provider *openAIProvider) effort(request CompletionRequest) string {
	switch provider.config.Kind {
	case Mistral, LMStudio:
		if request.Effort == "low" {
			return "none"
		}
	default:
		if provider.config.Thinking == "off" {
			return "none"
		}
	}
	return ""
}

func (provider *openAIProvider) thinkingRoom() int {
	if provider.config.Kind == LMStudio {
		return 0
	}
	return 12000
}

func (provider *openAIProvider) send(ctx context.Context, call chatCall, quirks modelQuirks, mode jsonMode) (chatAnswer, error) {
	maxTokens := call.MaxTokens
	if quirks.thinks {
		maxTokens += provider.thinkingRoom()
	}
	body := map[string]any{
		"model":    provider.config.Model,
		"messages": append([]ChatMessage{{Role: "system", Content: withSchema(call.Request.System, call.Request.Schema, mode)}}, call.Request.Messages...),
	}
	if !quirks.noTemperature {
		if temperature := creativityTemperature(call.Request.Creativity); temperature != nil {
			body["temperature"] = *temperature
		}
	}
	if quirks.maxCompletionTokens {
		body["max_completion_tokens"] = maxTokens
	} else {
		body["max_tokens"] = maxTokens
	}
	if effort := provider.effort(call.Request); effort != "" && !quirks.noEffort {
		body["reasoning_effort"] = effort
	}
	if provider.config.Thinking == "off" {
		if !quirks.noTemplateKwargs {
			body["chat_template_kwargs"] = map[string]bool{"enable_thinking": false}
		}
		if !quirks.noThinkingParam {
			body["thinking"] = map[string]string{"type": "disabled"}
		}
	}
	for key, value := range provider.chatOptions() {
		body[key] = value
	}
	if call.Request.Schema != nil && mode != jsonPrompt {
		if mode == jsonSchema {
			body["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{
				"name": schemaLabel(call.Request.SchemaName), "strict": true, "schema": json.RawMessage(call.Request.Schema),
			}}
		} else {
			body["response_format"] = map[string]string{"type": "json_object"}
		}
	}
	headers := provider.headers()
	var result struct {
		Choices []struct {
			Message struct {
				Content          json.RawMessage `json:"content"`
				Reasoning        string          `json:"reasoning"`
				ReasoningContent string          `json:"reasoning_content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens            *int `json:"prompt_tokens"`
			CompletionTokens        *int `json:"completion_tokens"`
			CompletionTokensDetails struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"completion_tokens_details"`
		} `json:"usage"`
	}
	if err := provider.transport.doJSON(ctx, http.MethodPost, provider.root+"/chat/completions", headers, body, &result); err != nil {
		return chatAnswer{}, err
	}
	if len(result.Choices) == 0 {
		if call.note != nil && (result.Usage.PromptTokens != nil || result.Usage.CompletionTokens != nil) {
			call.note(chatAnswer{Input: result.Usage.PromptTokens, Output: result.Usage.CompletionTokens})
		}
		return chatAnswer{}, &ProviderError{Kind: ErrProvider, hint: "missing answer"}
	}
	choice := result.Choices[0]
	thought := result.Usage.CompletionTokensDetails.ReasoningTokens > 0 || result.Choices[0].Message.Reasoning != "" || result.Choices[0].Message.ReasoningContent != ""
	text, includesThought := answerText(choice.Message.Content)
	thought = thought || includesThought
	return chatAnswer{Text: text, CutOff: choice.FinishReason == "length" || choice.FinishReason == "model_length", Thought: thought,
		Input: result.Usage.PromptTokens, Output: result.Usage.CompletionTokens}, nil
}

func withSchema(system string, schema json.RawMessage, mode jsonMode) string {
	if schema == nil || mode == jsonSchema {
		return system
	}
	return system + "\n\nReply with only JSON, no other text, matching this JSON schema:\n" + string(schema)
}

func schemaLabel(value string) string {
	if value == "" {
		return "result"
	}
	return value
}

func creativityTemperature(value string) *float64 {
	if value == "" {
		return nil
	}
	temperature := map[string]float64{"FAITHFUL": .2, "BALANCED": .6, "EXPRESSIVE": .9}[value]
	return &temperature
}

func nextJSONMode(current, fallback jsonMode) jsonMode {
	if current == jsonSchema {
		return jsonObject
	}
	if current == jsonObject {
		return jsonPrompt
	}
	return fallback
}

var (
	schemaRefused      = regexp.MustCompile(`(?i)grammar is too large|parameters with union types|optional parameters|schema is too complex`)
	jsonRefusalPattern = regexp.MustCompile(`(?i)response_format|json_schema|json_object|structured|invalid schema|support the provided parameters`)
	tooLongPattern     = regexp.MustCompile(`(?i)context|too long|too many tokens|maximum.*tokens|token limit|exceeds`)
	openCodePath       = regexp.MustCompile(`/openai(/v1)?$`)
)

func apiAddress(raw string) string {
	parsed, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil {
		return strings.TrimRight(raw, "/")
	}
	host := strings.ToLower(parsed.Hostname())
	switch {
	case strings.HasSuffix(host, "openrouter.ai") && (parsed.Path == "" || parsed.Path == "/" || parsed.Path == "/api" || parsed.Path == "/v1" || parsed.Path == "/api/"):
		parsed.Path = "/api/v1"
	case strings.HasSuffix(host, "opencode.ai"):
		parsed.Path = openCodePath.ReplaceAllString(parsed.Path, "/v1")
	}
	result := parsed.String()
	return strings.TrimRight(result, "/")
}

func schemaInPrompt(host, model string) bool {
	parsed, _ := url.Parse(host)
	domain := ""
	if parsed != nil {
		domain = strings.ToLower(parsed.Hostname())
	}
	return domain == "ollama.com" || strings.HasSuffix(domain, ".ollama.com") || strings.HasSuffix(model, "-cloud")
}

func (provider *openAIProvider) headers() http.Header {
	headers := http.Header{}
	if provider.config.APIKey != "" {
		headers.Set("Authorization", "Bearer "+provider.config.APIKey)
	}
	parsed, _ := url.Parse(provider.root)
	if parsed != nil {
		host := strings.ToLower(parsed.Hostname())
		if strings.HasSuffix(host, "opencode.ai") {
			headers.Set("User-Agent", "Vitae/"+provider.version+" (+https://github.com/FNXDOOM/vitae)")
			if id, err := newSessionID(); err == nil {
				headers.Set("x-opencode-session", "ses_"+id)
			}
		}
	}
	return headers
}

func (provider *openAIProvider) chatOptions() map[string]any {
	parsed, _ := url.Parse(provider.root)
	if parsed == nil {
		return nil
	}
	host := strings.ToLower(parsed.Hostname())
	switch {
	case strings.HasSuffix(host, "deepseek.com"):
		return map[string]any{"thinking": map[string]string{"type": "disabled"}}
	case strings.HasSuffix(host, "openrouter.ai"):
		return map[string]any{"provider": map[string]string{"data_collection": "deny"}}
	default:
		return nil
	}
}

func newSessionID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:]), nil
}

func answerText(raw json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, false
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return "", false
	}
	var builder strings.Builder
	thought := false
	for _, part := range parts {
		if part.Type == "thinking" || part.Type == "reasoning" {
			thought = true
		}
		if part.Type == "text" {
			builder.WriteString(part.Text)
		}
	}
	return builder.String(), thought
}
