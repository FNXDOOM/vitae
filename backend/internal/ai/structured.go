package ai

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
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
	note      func(chatAnswer)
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
	note := func(answer chatAnswer) { provider.note(request.Task, answer) }
	response, err := provider.chat.chat(ctx, chatCall{Request: request, MaxTokens: request.MaxTokens, note: note})
	if err != nil {
		return CompletionResponse{}, normalizeProviderContext(parent, ctx, err)
	}
	provider.note(request.Task, response)
	if request.Schema == nil {
		return CompletionResponse{Text: withoutNUL(response.Text)}, nil
	}
	if response.CutOff {
		return CompletionResponse{}, &ProviderError{Kind: ErrCutOff}
	}
	data, err := structuredValue(response.Text, request.Schema)
	if err == nil {
		return typedCompletionResponse(request.SchemaName, data), nil
	}
	// One correction request is allowed for malformed provider-structured data,
	// never for an ambiguous transport failure.
	retry := request
	retry.Messages = append(append([]ChatMessage{}, request.Messages...),
		ChatMessage{Role: "assistant", Content: withoutNUL(response.Text)},
		ChatMessage{Role: "user", Content: "That answer didn't match the required JSON format. Reply again with only the corrected JSON, matching this schema:\n" + string(request.Schema)})
	second, err := provider.chat.chat(ctx, chatCall{Request: retry, MaxTokens: request.MaxTokens, note: note})
	if err != nil {
		return CompletionResponse{}, normalizeProviderContext(parent, ctx, err)
	}
	provider.note(request.Task, second)
	if second.CutOff {
		return CompletionResponse{}, &ProviderError{Kind: ErrCutOff}
	}
	data, err = structuredValue(second.Text, request.Schema)
	if err != nil {
		return CompletionResponse{}, &ProviderError{Kind: ErrInvalidOutput}
	}
	return typedCompletionResponse(request.SchemaName, data), nil
}

func typedCompletionResponse(name string, data map[string]any) CompletionResponse {
	result := CompletionResponse{Data: data}
	if name == "new_text" {
		text, ok := data["text"].(string)
		if ok {
			result.Text = text
		}
	}
	return result
}

func (provider *baseProvider) note(task string, answer chatAnswer) {
	if provider.usage != nil {
		provider.usage(task, provider.kind, provider.model, answer.Input, answer.Output)
	}
}

func normalizeProviderContext(parent, bounded context.Context, err error) error {
	var providerErr *ProviderError
	if err == nil || !errors.As(err, &providerErr) {
		if parent.Err() != nil {
			return &ProviderError{Kind: ErrCancelled}
		}
		if bounded.Err() == context.DeadlineExceeded {
			return &ProviderError{Kind: ErrTimeout}
		}
	}
	return err
}

func withoutNUL(value string) string { return strings.ReplaceAll(value, "\x00", "") }

var fencedJSONPattern = regexp.MustCompile("(?is)```(?:json)?([\\s\\S]*?)```")

func structuredValue(response string, schema json.RawMessage) (map[string]any, error) {
	var decoded any
	value := withoutNUL(strings.TrimSpace(response))
	if err := json.Unmarshal([]byte(value), &decoded); err != nil {
		if match := fencedJSONPattern.FindStringSubmatch(value); len(match) > 1 {
			_ = json.Unmarshal([]byte(match[1]), &decoded)
		}
		if decoded == nil {
			start := strings.IndexAny(value, "{[")
			if start >= 0 {
				if end := matchingBracket(value, start); end >= start {
					_ = json.Unmarshal([]byte(value[start:end+1]), &decoded)
				}
			}
		}
	}
	object, ok := decoded.(map[string]any)
	if !ok {
		return nil, &ProviderError{Kind: ErrInvalidOutput}
	}
	if !validStructuredResponse(schema, object) {
		return nil, &ProviderError{Kind: ErrInvalidOutput}
	}
	return object, nil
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

func validStructuredResponse(raw json.RawMessage, value any) bool {
	var schema map[string]any
	if json.Unmarshal(raw, &schema) != nil || len(schema) == 0 {
		return false
	}
	return validSchema(schema, value)
}

func validSchema(schema map[string]any, value any) bool {
	if value == nil {
		return schema["nullable"] == true || schemaAllows(schema, "null") || anyValidSchema(schema, value, "anyOf")
	}
	if variants, exists := schema["anyOf"].([]any); exists {
		for _, candidate := range variants {
			object, ok := candidate.(map[string]any)
			if ok && validSchema(object, value) {
				return true
			}
		}
		return false
	}
	if alternatives, exists := schema["oneOf"].([]any); exists {
		found := 0
		for _, candidate := range alternatives {
			object, ok := candidate.(map[string]any)
			if ok && validSchema(object, value) {
				found++
			}
		}
		return found == 1
	}
	typeName := ""
	for _, candidate := range schemaTypes(schema) {
		if schemaMatches(candidate, value) {
			typeName = candidate
			break
		}
	}
	if typeName == "" {
		return false
	}
	if allowed, exists := schema["enum"].([]any); exists {
		matched := false
		for _, candidate := range allowed {
			if reflect.DeepEqual(candidate, value) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	switch typeName {
	case "object":
		object, ok := value.(map[string]any)
		if !ok {
			return false
		}
		properties, _ := schema["properties"].(map[string]any)
		if requirements, exists := schema["required"].([]any); exists {
			for _, candidate := range requirements {
				name, ok := candidate.(string)
				if !ok {
					return false
				}
				if _, present := object[name]; !present {
					return false
				}
			}
		}
		for name, raw := range properties {
			child, present := object[name]
			if !present {
				continue
			}
			property, ok := raw.(map[string]any)
			if !ok || !validSchema(property, child) {
				return false
			}
		}
		return true
	case "array":
		array, ok := value.([]any)
		if !ok {
			return false
		}
		if minimum, ok := numericSchemaValue(schema["minItems"]); ok && len(array) < int(minimum) {
			return false
		}
		if maximum, ok := numericSchemaValue(schema["maxItems"]); ok && len(array) > int(maximum) {
			return false
		}
		item, hasItems := schema["items"].(map[string]any)
		if !hasItems {
			return true
		}
		for _, value := range array {
			if !validSchema(item, value) {
				return false
			}
		}
		return true
	case "integer":
		return numericInstance(value, true)
	case "number":
		return numericInstance(value, false)
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "null":
		return value == nil
	default:
		return false
	}
}

func schemaTypes(schema map[string]any) []string {
	value, exists := schema["type"]
	if !exists {
		return nil
	}
	switch typeName := value.(type) {
	case string:
		return []string{typeName}
	case []any:
		result := make([]string, 0, len(typeName))
		for _, part := range typeName {
			if value, ok := part.(string); ok {
				result = append(result, value)
			}
		}
		return result
	default:
		return nil
	}
}

func schemaAllows(schema map[string]any, wanted string) bool {
	for _, candidate := range schemaTypes(schema) {
		if candidate == wanted {
			return true
		}
	}
	return false
}

func anyValidSchema(schema map[string]any, value any, key string) bool {
	variants, ok := schema[key].([]any)
	if !ok {
		return false
	}
	for _, candidate := range variants {
		object, ok := candidate.(map[string]any)
		if ok && validSchema(object, value) {
			return true
		}
	}
	return false
}

func schemaMatches(name string, value any) bool {
	switch name {
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "number", "integer":
		return numericInstance(value, name == "integer")
	case "null":
		return value == nil
	default:
		return false
	}
}

func numericInstance(value any, integer bool) bool {
	number, ok := value.(float64)
	return ok && !math.IsInf(number, 0) && !math.IsNaN(number) && (!integer || math.Trunc(number) == number)
}

func numericSchemaValue(value any) (float64, bool) {
	number, ok := value.(float64)
	return number, ok && !math.IsNaN(number) && !math.IsInf(number, 0)
}
