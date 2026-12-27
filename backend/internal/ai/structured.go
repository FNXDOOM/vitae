package ai

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

type chatAnswer struct {
	Text          string
	CutOff        bool
	Thought       bool
	Input, Output *int
}

type chatCall struct {
	Request   CompletionRequest
	MaxTokens int
}

type chatProvider interface {
	chat(context.Context, chatCall) (chatAnswer, error)
}

type baseProvider struct {
	kind, model string
	timeout     time.Duration
	chat        chatProvider
	usage       func(task, kind, model string, input, output *int)
}

func (provider *baseProvider) Kind() string  { return provider.kind }
func (provider *baseProvider) Model() string { return provider.model }
func (provider *baseProvider) Complete(parent context.Context, request CompletionRequest) (CompletionResponse, error) {
	ctx, cancel := context.WithTimeout(parent, provider.timeout)
	defer cancel()
	if request.MaxTokens <= 0 {
		request.MaxTokens = 4096
	}
	response, err := provider.chat.chat(ctx, chatCall{Request: request, MaxTokens: request.MaxTokens})
	if err != nil {
		return CompletionResponse{}, normalizeProviderContext(parent, ctx, err)
	}
	provider.note(request.Task, response)
	if request.Schema == nil {
		return CompletionResponse{Text: strings.ReplaceAll(response.Text, "\x00", "")}, nil
	}
	if response.CutOff {
		return CompletionResponse{}, &ProviderError{Kind: ErrCutOff}
	}
	if text, err := textJSON(response.Text); err == nil {
		return CompletionResponse{Text: text}, nil
	}
	// A malformed structural answer gets one explicit correction request.
	// Transport errors are not retried by the mobile execution path.
	retry := request
	retry.Messages = append(append([]ChatMessage{}, request.Messages...),
		ChatMessage{Role: "assistant", Content: response.Text},
		ChatMessage{Role: "user", Content: "That answer didn't match the required JSON format:\nThe text field is required and must be a string.\nReply again with only the corrected JSON, nothing else, matching this JSON schema:\n" + string(request.Schema)})
	second, err := provider.chat.chat(ctx, chatCall{Request: retry, MaxTokens: request.MaxTokens})
	if err != nil {
		return CompletionResponse{}, normalizeProviderContext(parent, ctx, err)
	}
	provider.note(request.Task, second)
	if second.CutOff {
		return CompletionResponse{}, &ProviderError{Kind: ErrCutOff}
	}
	text, err := textJSON(second.Text)
	if err != nil {
		return CompletionResponse{}, &ProviderError{Kind: ErrInvalidOutput}
	}
	return CompletionResponse{Text: text}, nil
}

func (provider *baseProvider) note(task string, answer chatAnswer) {
	if provider.usage != nil {
		provider.usage(task, provider.kind, provider.model, answer.Input, answer.Output)
	}
}

func normalizeProviderContext(parent, bounded context.Context, err error) error {
	var providerErr *ProviderError
	if err == nil || err != nil && !errors.As(err, &providerErr) {
		if parent.Err() != nil {
			return &ProviderError{Kind: ErrCancelled}
		}
		if bounded.Err() == context.DeadlineExceeded {
			return &ProviderError{Kind: ErrTimeout}
		}
	}
	return err
}

var fencedJSONPattern = regexp.MustCompile("(?is)```(?:json)?([\\s\\S]*?)```")

func textJSON(response string) (string, error) {
	value := strings.ReplaceAll(response, "\x00", "")
	var decoded any
	text := strings.TrimSpace(value)
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		decoded = nil
		if match := fencedJSONPattern.FindStringSubmatch(text); len(match) > 1 {
			_ = json.Unmarshal([]byte(match[1]), &decoded)
		}
		if decoded == nil {
			start := strings.IndexAny(text, "{[")
			if start >= 0 {
				if end := matchingBracket(text, start); end >= start {
					_ = json.Unmarshal([]byte(text[start:end+1]), &decoded)
				}
			}
		}
	}
	object, ok := decoded.(map[string]any)
	if !ok {
		return "", &ProviderError{Kind: ErrInvalidOutput}
	}
	rawText, present := object["text"]
	textValue, ok := rawText.(string)
	if !present || !ok {
		return "", &ProviderError{Kind: ErrInvalidOutput}
	}
	return textValue, nil
}

func matchingBracket(text string, start int) int {
	stack := []rune{}
	quoted, escaped := false, false
	for index, r := range text[start:] {
		if escaped {
			escaped = false
			continue
		}
		if quoted {
			if r == '\\' {
				escaped = true
			} else if r == '"' {
				quoted = false
			}
			continue
		}
		if r == '"' {
			quoted = true
			continue
		}
		switch r {
		case '{':
			stack = append(stack, '}')
		case '[':
			stack = append(stack, ']')
		case '}', ']':
			if len(stack) == 0 || stack[len(stack)-1] != r {
				return -1
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return start + index
			}
		}
	}
	return -1
}
